package syncer

import (
	"context"
	"sync"
	"time"

	"statesync/internal/engine"
	"statesync/internal/store"
)

// Msg is the single WebSocket envelope in both directions.
//
//	client → server: hello {deviceId,label,lastSeq} · ops {ops} · ping {t}
//	server → client: welcome · events · ack {results} · pong {t} · presence · role · error
type Msg struct {
	Type     string          `json:"type"`
	DeviceID string          `json:"deviceId,omitempty"`
	Label    string          `json:"label,omitempty"`
	LastSeq  int64           `json:"lastSeq,omitempty"`
	Ops      []engine.Op     `json:"ops,omitempty"`
	T        int64           `json:"t,omitempty"`
	Seq      int64           `json:"seq,omitempty"` // pong: server's latest seq, so a device can tell it is behind
	Events   []store.Event   `json:"events,omitempty"`
	Results  []engine.Result `json:"results,omitempty"`
	Welcome  *Welcome        `json:"welcome,omitempty"`
	Devices  []store.Device  `json:"devices,omitempty"`
	Role     engine.Role     `json:"role,omitempty"`
	Error    string          `json:"error,omitempty"`
	// hello: the Cognito ID token (cognito mode only).
	Token string `json:"token,omitempty"`
	// stats: timings the browser measured, for CloudWatch.
	SyncMs    float64 `json:"syncMs,omitempty"`
	RestoreMs float64 `json:"restoreMs,omitempty"`
}

// Hub owns one Room per user. In a multi-task deployment, rooms on
// different tasks would be kept in step through Postgres LISTEN/NOTIFY;
// a single task (or sticky routing by user) needs nothing more.
type Hub struct {
	st    store.Store
	mu    sync.Mutex
	rooms map[string]*Room
}

func NewHub(st store.Store) *Hub { return &Hub{st: st, rooms: map[string]*Room{}} }

func (h *Hub) Store() store.Store { return h.st }

func (h *Hub) Room(ctx context.Context, userID string) (*Room, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r, ok := h.rooms[userID]; ok {
		return r, nil
	}
	r, err := LoadRoom(ctx, h.st, userID)
	if err != nil {
		return nil, err
	}
	h.rooms[userID] = r
	return r, nil
}

// SetPresence records a device as online/offline and tells the room.
func (h *Hub) SetPresence(ctx context.Context, r *Room, deviceID, label string, online bool) {
	var lastSeq int64
	r.Read(func(_ *engine.State, seq int64) { lastSeq = seq })
	_ = h.st.UpsertDevice(ctx, store.Device{
		ID: deviceID, UserID: r.UserID, Label: label, LastSeenSeq: lastSeq,
		Online: online, LastSeenAt: time.Now().UTC(),
	})
	h.BroadcastPresence(ctx, r)
}

func (h *Hub) Devices(ctx context.Context, r *Room) []store.Device {
	devs, _ := h.st.ListDevices(ctx, r.UserID)
	online := r.OnlineDevices()
	for i := range devs {
		devs[i].Online = online[devs[i].ID]
	}
	return devs
}

func (h *Hub) BroadcastPresence(ctx context.Context, r *Room) {
	r.Broadcast(Msg{Type: "presence", Devices: h.Devices(ctx, r)})
}
