// Package store persists the event log, snapshots, devices, roles and the
// server-side action ledger. Memory and Postgres implementations share one
// interface so the simulator and local dev need no database.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"statesync/internal/engine"
)

var ErrNotFound = errors.New("not found")

// Event is one op in a user's log, in server order.
type Event struct {
	Seq    int64         `json:"seq"`
	Op     engine.Op     `json:"op"`
	Result engine.Result `json:"result"`
	At     time.Time     `json:"at"`
}

type Snapshot struct {
	Seq   int64           `json:"seq"`
	State json.RawMessage `json:"state"`
}

type Device struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId"`
	Label       string    `json:"label"`
	LastSeenSeq int64     `json:"lastSeenSeq"`
	Online      bool      `json:"online"`
	LastSeenAt  time.Time `json:"lastSeenAt"`
}

// Action is the server's authoritative idempotency record. The key is
// unique: a second request with the same key never runs the action again.
type Action struct {
	Key       string          `json:"key"`
	UserID    string          `json:"userId"`
	DeviceID  string          `json:"deviceId"`
	Action    string          `json:"action"`
	TripID    string          `json:"tripId"`
	Status    string          `json:"status"` // pending | confirmed | failed
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	Attempts  int             `json:"attempts"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

type Store interface {
	AppendEvents(ctx context.Context, userID string, evs []Event) error
	EventsSince(ctx context.Context, userID string, afterSeq int64, limit int) ([]Event, error)
	EventByOpID(ctx context.Context, userID, opID string) (*Event, error)
	LatestSnapshot(ctx context.Context, userID string) (*Snapshot, error)
	SaveSnapshot(ctx context.Context, userID string, s Snapshot) error

	GetRole(ctx context.Context, userID string) (engine.Role, error)
	SetRole(ctx context.Context, userID string, role engine.Role) error

	UpsertDevice(ctx context.Context, d Device) error
	ListDevices(ctx context.Context, userID string) ([]Device, error)

	// CreateAction inserts a only if its key is new. If the key exists, it
	// returns the existing record and created=false.
	CreateAction(ctx context.Context, a Action) (rec Action, created bool, err error)
	GetAction(ctx context.Context, key string) (*Action, error)
	// UpdateAction stores the outcome (status, result, error); it never
	// touches Attempts, which only BumpAttempts changes atomically.
	UpdateAction(ctx context.Context, a Action) error
	BumpAttempts(ctx context.Context, key string) (Action, error)
	ListActions(ctx context.Context, userID string) ([]Action, error)

	Close()
}

const DefaultRole = engine.RoleDispatcher
