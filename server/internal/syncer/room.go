// Package syncer holds the server side of synchronization: one Room per user
// gives every op a place in a single total order, validates it with the
// shared engine, persists it and fans it out to the user's other devices.
package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"statesync/internal/engine"
	"statesync/internal/hlc"
	"statesync/internal/store"
)

// Subscriber is a connected device. Send must not block.
type Subscriber interface {
	Send(msg any) bool
	DeviceID() string
}

const (
	snapshotEvery = 200  // events between snapshots
	maxCatchUp    = 1000 // beyond this a reconnecting device gets a snapshot
)

type Room struct {
	UserID string

	mu       sync.Mutex
	st       store.Store
	state    *engine.State
	seq      int64
	snapSeq  int64
	baseSeq  int64 // seq of the snapshot the room was loaded from
	seen     map[string]engine.Result
	subs     map[Subscriber]struct{}
	clock    *hlc.Clock
	onChange func() // test/metrics hook
}

// Welcome is what a device receives when it (re)connects: either the events
// it missed, or a full snapshot when it is too far behind.
type Welcome struct {
	Seq      int64           `json:"seq"`
	Snapshot *store.Snapshot `json:"snapshot,omitempty"`
	Events   []store.Event   `json:"events"`
	Ledger   []store.Action  `json:"ledger"`
	Devices  []store.Device  `json:"devices"`
	Role     engine.Role     `json:"role"`
	// RulesVersion is the server's engine.RulesVersion.
	RulesVersion int `json:"rulesVersion"`
}

func LoadRoom(ctx context.Context, st store.Store, userID string) (*Room, error) {
	r := &Room{UserID: userID, st: st, subs: map[Subscriber]struct{}{}, clock: hlc.New("server")}
	if err := r.load(ctx); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Room) load(ctx context.Context) error {
	state := engine.NewState()
	var seq int64
	snap, err := r.st.LatestSnapshot(ctx, r.UserID)
	switch {
	case err == nil:
		if state, err = engine.DecodeState(snap.State); err != nil {
			return fmt.Errorf("decode snapshot: %w", err)
		}
		seq = snap.Seq
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	evs, err := r.st.EventsSince(ctx, r.UserID, seq, 0)
	if err != nil {
		return err
	}
	seen := map[string]engine.Result{}
	for _, ev := range evs {
		Replay(state, ev)
		seen[ev.Op.ID] = ev.Result
		seq = ev.Seq
		r.clock.UpdateString(ev.Op.HLC)
	}
	r.state, r.seq, r.seen = state, seq, seen
	r.baseSeq, r.snapSeq = seq-int64(len(evs)), seq-int64(len(evs))
	return nil
}

// Replay applies a logged event to a state. The log records the decision
// that was made at the time, so rejected ops are skipped and accepted ones
// are re-applied without re-checking permissions (a role revoked later must
// not rewrite history). Clients replay with exactly the same rule.
func Replay(s *engine.State, ev store.Event) { engine.Replay(s, ev.Op, ev.Result.Status) }

// Submit validates, orders, persists and broadcasts a batch of ops from one
// device. It returns one result per op; ops seen before return their
// original result and are not applied twice.
func (r *Room) Submit(ctx context.Context, deviceID string, ops []engine.Op, role engine.Role) ([]engine.Result, error) {
	return r.submit(ctx, deviceID, ops, engine.Ctx{Role: role})
}

// SubmitSystem applies server-generated effects (dispatch, ledger results).
func (r *Room) SubmitSystem(ctx context.Context, ops []engine.Op) ([]engine.Result, error) {
	return r.submit(ctx, "server", ops, engine.Ctx{System: true})
}

func (r *Room) submit(ctx context.Context, deviceID string, ops []engine.Op, ectx engine.Ctx) ([]engine.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	results := make([]engine.Result, len(ops))
	var evs []store.Event
	now := time.Now().UTC()
	for i, op := range ops {
		if prev, ok := r.lookupLocked(ctx, op.ID); ok {
			results[i] = prev // duplicate delivery: same answer, no second apply
			continue
		}
		op.UserID = r.UserID
		if op.DeviceID != deviceID {
			results[i] = engine.Result{OpID: op.ID, Status: engine.StatusRejected, Code: "invalid", Reason: "op device does not match connection"}
			continue
		}
		op.Tier = engine.TierOf(op)
		r.clock.UpdateString(op.HLC)
		res := engine.Apply(r.state, op, ectx)
		r.seq++
		evs = append(evs, store.Event{Seq: r.seq, Op: op, Result: res, At: now})
		r.seen[op.ID] = res
		results[i] = res
	}
	if len(evs) == 0 {
		return results, nil
	}
	if err := r.st.AppendEvents(ctx, r.UserID, evs); err != nil {
		// The in-memory state already moved; rebuild it from what is durable.
		slog.Error("append events failed; reloading room", "user", r.UserID, "err", err)
		if lerr := r.load(ctx); lerr != nil {
			slog.Error("room reload failed", "user", r.UserID, "err", lerr)
		}
		return nil, err
	}
	r.broadcastLocked(Msg{Type: "events", Events: evs})
	if r.seq-r.snapSeq >= snapshotEvery {
		r.snapshotLocked(ctx)
	}
	if r.onChange != nil {
		r.onChange()
	}
	return results, nil
}

func (r *Room) lookupLocked(ctx context.Context, opID string) (engine.Result, bool) {
	if res, ok := r.seen[opID]; ok {
		return res, true
	}
	if r.baseSeq == 0 {
		return engine.Result{}, false // every event since the start is in r.seen
	}
	ev, err := r.st.EventByOpID(ctx, r.UserID, opID)
	if err != nil {
		return engine.Result{}, false
	}
	return ev.Result, true
}

func (r *Room) snapshotLocked(ctx context.Context) {
	b, err := json.Marshal(r.state)
	if err != nil {
		return
	}
	if err := r.st.SaveSnapshot(ctx, r.UserID, store.Snapshot{Seq: r.seq, State: b}); err != nil {
		slog.Warn("snapshot failed", "user", r.UserID, "err", err)
		return
	}
	r.snapSeq = r.seq
}

// Join registers a device and returns what it needs to catch up. Joining
// and computing the catch-up happen under one lock, so the device sees
// every event exactly once: in the welcome or in a later broadcast.
func (r *Room) Join(ctx context.Context, sub Subscriber, lastSeq int64) (Welcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	w := Welcome{Seq: r.seq, Events: []store.Event{}, RulesVersion: engine.RulesVersion}
	switch {
	case lastSeq == r.seq:
	case lastSeq > 0 && lastSeq < r.seq && r.seq-lastSeq <= maxCatchUp:
		evs, err := r.st.EventsSince(ctx, r.UserID, lastSeq, 0)
		if err != nil {
			return w, err
		}
		w.Events = evs
	default:
		// New device, too far behind, or a server whose log was reset.
		b, _ := json.Marshal(r.state)
		w.Snapshot = &store.Snapshot{Seq: r.seq, State: b}
	}
	r.subs[sub] = struct{}{}
	return w, nil
}

func (r *Room) Leave(sub Subscriber) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.subs, sub)
}

func (r *Room) Broadcast(msg any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.broadcastLocked(msg)
}

func (r *Room) broadcastLocked(msg any) {
	for s := range r.subs {
		s.Send(msg)
	}
}

// Read runs fn with the current state under the room lock. fn must not
// keep references to the state.
func (r *Room) Read(fn func(s *engine.State, seq int64)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(r.state, r.seq)
}

// SetClock replaces the server clock (the simulator uses virtual time).
func (r *Room) SetClock(c *hlc.Clock) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clock = c
}

// Seq returns the room's latest sequence number.
func (r *Room) Seq() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seq
}

// Now returns a server HLC timestamp for system ops.
func (r *Room) Now() string { return r.clock.Now().String() }

func (r *Room) OnlineDevices() map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]bool{}
	for s := range r.subs {
		out[s.DeviceID()] = true
	}
	return out
}
