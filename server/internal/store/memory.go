package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"statesync/internal/engine"
)

type Memory struct {
	mu        sync.Mutex
	events    map[string][]Event
	byOp      map[string]map[string]int // user -> opID -> index into events
	snapshots map[string]Snapshot
	roles     map[string]engine.Role
	devices   map[string]Device
	actions   map[string]Action
}

func NewMemory() *Memory {
	return &Memory{
		events: map[string][]Event{}, byOp: map[string]map[string]int{},
		snapshots: map[string]Snapshot{}, roles: map[string]engine.Role{},
		devices: map[string]Device{}, actions: map[string]Action{},
	}
}

func (m *Memory) AppendEvents(_ context.Context, userID string, evs []Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := m.byOp[userID]
	if idx == nil {
		idx = map[string]int{}
		m.byOp[userID] = idx
	}
	for _, e := range evs {
		idx[e.Op.ID] = len(m.events[userID])
		m.events[userID] = append(m.events[userID], e)
	}
	return nil
}

func (m *Memory) EventsSince(_ context.Context, userID string, afterSeq int64, limit int) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := m.events[userID]
	i := sort.Search(len(all), func(i int) bool { return all[i].Seq > afterSeq })
	out := all[i:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return append([]Event(nil), out...), nil
}

func (m *Memory) EventByOpID(_ context.Context, userID, opID string) (*Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i, ok := m.byOp[userID][opID]; ok {
		e := m.events[userID][i]
		return &e, nil
	}
	return nil, ErrNotFound
}

func (m *Memory) LatestSnapshot(_ context.Context, userID string) (*Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.snapshots[userID]; ok {
		return &s, nil
	}
	return nil, ErrNotFound
}

func (m *Memory) SaveSnapshot(_ context.Context, userID string, s Snapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snapshots[userID] = s
	return nil
}

func (m *Memory) GetRole(_ context.Context, userID string) (engine.Role, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.roles[userID]; ok {
		return r, nil
	}
	return DefaultRole, nil
}

func (m *Memory) SetRole(_ context.Context, userID string, role engine.Role) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.roles[userID] = role
	return nil
}

func (m *Memory) UpsertDevice(_ context.Context, d Device) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.devices[d.ID]; ok && d.Label == "" {
		d.Label = old.Label
	}
	m.devices[d.ID] = d
	return nil
}

func (m *Memory) ListDevices(_ context.Context, userID string) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Device{}
	for _, d := range m.devices {
		if d.UserID == userID {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *Memory) CreateAction(_ context.Context, a Action) (Action, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.actions[a.Key]; ok {
		return existing, false, nil
	}
	a.UpdatedAt, a.Attempts = time.Now(), 1
	m.actions[a.Key] = a
	return a, true, nil
}

func (m *Memory) GetAction(_ context.Context, key string) (*Action, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a, ok := m.actions[key]; ok {
		return &a, nil
	}
	return nil, ErrNotFound
}

func (m *Memory) UpdateAction(_ context.Context, a Action) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.actions[a.Key]
	if !ok {
		return ErrNotFound
	}
	cur.Status, cur.Result, cur.Error, cur.UpdatedAt = a.Status, a.Result, a.Error, time.Now()
	m.actions[a.Key] = cur
	return nil
}

func (m *Memory) BumpAttempts(_ context.Context, key string) (Action, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.actions[key]
	if !ok {
		return Action{}, ErrNotFound
	}
	cur.Attempts++
	m.actions[key] = cur
	return cur, nil
}

func (m *Memory) ListActions(_ context.Context, userID string) ([]Action, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Action{}
	for _, a := range m.actions {
		if a.UserID == userID {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.Before(out[j].UpdatedAt) })
	return out, nil
}

func (m *Memory) Close() {}
