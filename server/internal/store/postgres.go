package store

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"statesync/internal/engine"
)

//go:embed schema.sql
var schemaSQL string

type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(ctx context.Context, url string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	// Retry while the database container starts up.
	for i := 0; ; i++ {
		if err = pool.Ping(ctx); err == nil {
			break
		}
		if i == 20 {
			pool.Close()
			return nil, fmt.Errorf("postgres not reachable: %w", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if _, err := pool.Exec(ctx, schemaSQL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) Close() { p.pool.Close() }

func (p *Postgres) AppendEvents(ctx context.Context, userID string, evs []Event) error {
	batch := &pgx.Batch{}
	for _, e := range evs {
		opJSON, _ := json.Marshal(e.Op)
		resJSON, _ := json.Marshal(e.Result)
		batch.Queue(`INSERT INTO events (user_id, seq, id, device_id, hlc_ts, tier, kind, path, op, status, result, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			userID, e.Seq, e.Op.ID, e.Op.DeviceID, e.Op.HLC, string(e.Op.Tier), e.Op.Kind, e.Op.Path, opJSON, string(e.Result.Status), resJSON, e.At)
	}
	return p.pool.SendBatch(ctx, batch).Close()
}

func scanEvents(rows pgx.Rows) ([]Event, error) {
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var opJSON, resJSON []byte
		if err := rows.Scan(&e.Seq, &opJSON, &resJSON, &e.At); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(opJSON, &e.Op); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(resJSON, &e.Result); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *Postgres) EventsSince(ctx context.Context, userID string, afterSeq int64, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 1 << 30
	}
	rows, err := p.pool.Query(ctx, `SELECT seq, op, result, created_at FROM events
		WHERE user_id=$1 AND seq>$2 ORDER BY seq LIMIT $3`, userID, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

func (p *Postgres) EventByOpID(ctx context.Context, userID, opID string) (*Event, error) {
	rows, err := p.pool.Query(ctx, `SELECT seq, op, result, created_at FROM events WHERE user_id=$1 AND id=$2`, userID, opID)
	if err != nil {
		return nil, err
	}
	evs, err := scanEvents(rows)
	if err != nil {
		return nil, err
	}
	if len(evs) == 0 {
		return nil, ErrNotFound
	}
	return &evs[0], nil
}

func (p *Postgres) LatestSnapshot(ctx context.Context, userID string) (*Snapshot, error) {
	var s Snapshot
	err := p.pool.QueryRow(ctx, `SELECT version, state FROM snapshots WHERE user_id=$1 ORDER BY version DESC LIMIT 1`, userID).
		Scan(&s.Seq, &s.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &s, err
}

func (p *Postgres) SaveSnapshot(ctx context.Context, userID string, s Snapshot) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO snapshots (user_id, version, state) VALUES ($1,$2,$3)
		ON CONFLICT (user_id, version) DO NOTHING`, userID, s.Seq, []byte(s.State))
	return err
}

func (p *Postgres) GetRole(ctx context.Context, userID string) (engine.Role, error) {
	var r string
	err := p.pool.QueryRow(ctx, `SELECT role FROM acl WHERE user_id=$1`, userID).Scan(&r)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultRole, nil
	}
	return engine.Role(r), err
}

func (p *Postgres) SetRole(ctx context.Context, userID string, role engine.Role) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO acl (user_id, role) VALUES ($1,$2)
		ON CONFLICT (user_id) DO UPDATE SET role=EXCLUDED.role`, userID, string(role))
	return err
}

func (p *Postgres) UpsertDevice(ctx context.Context, d Device) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO devices (id, user_id, label, last_seen_seq, online, last_seen_at)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (id) DO UPDATE SET user_id=EXCLUDED.user_id,
		  label=CASE WHEN EXCLUDED.label='' THEN devices.label ELSE EXCLUDED.label END,
		  last_seen_seq=EXCLUDED.last_seen_seq, online=EXCLUDED.online, last_seen_at=EXCLUDED.last_seen_at`,
		d.ID, d.UserID, d.Label, d.LastSeenSeq, d.Online, d.LastSeenAt)
	return err
}

func (p *Postgres) ListDevices(ctx context.Context, userID string) ([]Device, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, user_id, label, last_seen_seq, online, COALESCE(last_seen_at, now())
		FROM devices WHERE user_id=$1 ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.UserID, &d.Label, &d.LastSeenSeq, &d.Online, &d.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

const actionCols = `idempotency_key, user_id, device_id, action, trip_id, status, result, error, attempts, updated_at`

func scanAction(row pgx.Row) (Action, error) {
	var a Action
	var result []byte
	err := row.Scan(&a.Key, &a.UserID, &a.DeviceID, &a.Action, &a.TripID, &a.Status, &result, &a.Error, &a.Attempts, &a.UpdatedAt)
	if len(result) > 0 {
		a.Result = result
	}
	return a, err
}

func (p *Postgres) CreateAction(ctx context.Context, a Action) (Action, bool, error) {
	// The primary key makes this atomic: only one request can create a key.
	rec, err := scanAction(p.pool.QueryRow(ctx, `INSERT INTO action_ledger
		(idempotency_key, user_id, device_id, action, trip_id, status, attempts)
		VALUES ($1,$2,$3,$4,$5,$6,1) ON CONFLICT (idempotency_key) DO NOTHING RETURNING `+actionCols,
		a.Key, a.UserID, a.DeviceID, a.Action, a.TripID, a.Status))
	if err == nil {
		return rec, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Action{}, false, err
	}
	existing, err := p.GetAction(ctx, a.Key)
	if err != nil {
		return Action{}, false, err
	}
	return *existing, false, nil
}

func (p *Postgres) GetAction(ctx context.Context, key string) (*Action, error) {
	a, err := scanAction(p.pool.QueryRow(ctx, `SELECT `+actionCols+` FROM action_ledger WHERE idempotency_key=$1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (p *Postgres) UpdateAction(ctx context.Context, a Action) error {
	var result []byte
	if len(a.Result) > 0 {
		result = a.Result
	}
	_, err := p.pool.Exec(ctx, `UPDATE action_ledger SET status=$2, result=$3, error=$4, updated_at=now()
		WHERE idempotency_key=$1`, a.Key, a.Status, result, a.Error)
	return err
}

func (p *Postgres) BumpAttempts(ctx context.Context, key string) (Action, error) {
	a, err := scanAction(p.pool.QueryRow(ctx, `UPDATE action_ledger SET attempts=attempts+1
		WHERE idempotency_key=$1 RETURNING `+actionCols, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Action{}, ErrNotFound
	}
	return a, err
}

func (p *Postgres) ListActions(ctx context.Context, userID string) ([]Action, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+actionCols+` FROM action_ledger WHERE user_id=$1 ORDER BY updated_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Action{}
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
