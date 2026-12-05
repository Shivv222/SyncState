// Package api exposes the sync WebSocket and the REST endpoints.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"statesync/internal/auth"
	"statesync/internal/engine"
	"statesync/internal/ledger"
	"statesync/internal/metrics"
	"statesync/internal/store"
	"statesync/internal/syncer"
)

type Server struct {
	Hub            *syncer.Hub
	Ledger         *ledger.Service
	AllowedOrigins []string
	// Auth decides who is calling. Nil means demo mode (?user=).
	Auth auth.Authenticator
	// LANDiscovery enables /api/lan (local runs only: it lists private IPs).
	LANDiscovery bool
	Metrics      Metrics

	samples   *metrics.Window
	initOnce  sync.Once
	pubMu     sync.Mutex
	published counters
}

type counters struct{ applied, rejected, conflict, actions int64 }

func (s *Server) init() {
	s.initOnce.Do(func() {
		s.samples = metrics.NewWindow()
		if s.Auth == nil {
			s.Auth = auth.Demo{}
		}
	})
}

type Metrics struct {
	Connections   atomic.Int64
	OpsApplied    atomic.Int64
	OpsRejected   atomic.Int64
	OpsConflict   atomic.Int64
	OpsDuplicate  atomic.Int64
	ActionsServed atomic.Int64
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// user identifies the caller, writing 400/401 when it can't.
func (s *Server) user(w http.ResponseWriter, r *http.Request) (string, bool) {
	u, err := s.Auth.FromRequest(r)
	switch {
	case err == nil:
		return u, true
	case errors.Is(err, auth.ErrBadUser):
		httpErr(w, http.StatusBadRequest, err.Error())
	default:
		httpErr(w, http.StatusUnauthorized, err.Error())
	}
	return "", false
}

func (s *Server) Routes() *http.ServeMux {
	s.init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /ws", s.handleWS)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("POST /api/actions", s.handleAction)
	mux.HandleFunc("GET /api/actions/{key}", s.handleGetAction)
	mux.HandleFunc("GET /api/role", s.handleGetRole)
	mux.HandleFunc("GET /api/metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		writeJSON(w, http.StatusOK, s.Auth.PublicConfig())
	})
	if s.LANDiscovery {
		mux.HandleFunc("GET /api/lan", handleLAN)
	}
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// ---- WebSocket -------------------------------------------------------------

type conn struct {
	device string
	send   chan any
	done   chan struct{}
	once   sync.Once
}

func (c *conn) DeviceID() string { return c.device }

func (c *conn) Send(msg any) bool {
	select {
	case <-c.done:
		return false
	case c.send <- msg:
		return true
	default:
		c.close() // too slow to keep up; it will reconnect and catch up
		return false
	}
}

func (c *conn) close() { c.once.Do(func() { close(c.done) }) }

// Close code sent when the hello carries no valid sign-in: the client
// refreshes its token (or signs in again) before reconnecting.
const closeUnauthorized websocket.StatusCode = 4401

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.AllowedOrigins})
	if err != nil {
		return
	}
	ws.SetReadLimit(4 << 20)
	defer ws.CloseNow()
	ctx := r.Context()

	// First message must be hello.
	var hello syncer.Msg
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = wsjson.Read(hctx, ws, &hello)
	cancel()
	if err != nil || hello.Type != "hello" || !idRe.MatchString(hello.DeviceID) {
		ws.Close(websocket.StatusPolicyViolation, "expected hello")
		return
	}
	// Browsers can't set headers on a WebSocket, so the token rides in the hello.
	user, err := s.Auth.FromToken(ctx, r, hello.Token)
	if err != nil {
		ws.Close(closeUnauthorized, err.Error())
		return
	}
	joinStart := time.Now()

	room, err := s.Hub.Room(ctx, user)
	if err != nil {
		slog.Error("load room", "user", user, "err", err)
		ws.Close(websocket.StatusInternalError, "room unavailable")
		return
	}
	c := &conn{device: hello.DeviceID, send: make(chan any, 1024), done: make(chan struct{})}
	welcome, err := room.Join(ctx, c, hello.LastSeq)
	if err != nil {
		ws.Close(websocket.StatusInternalError, "join failed")
		return
	}
	s.samples.Observe("ServerRestoreMs", ms(time.Since(joinStart)))
	s.Metrics.Connections.Add(1)
	defer s.Metrics.Connections.Add(-1)
	defer func() {
		room.Leave(c)
		c.close()
		s.Hub.SetPresence(context.WithoutCancel(ctx), room, c.device, "", false)
	}()

	st := s.Hub.Store()
	welcome.Role, _ = st.GetRole(ctx, user)
	welcome.Ledger, _ = st.ListActions(ctx, user)
	welcome.Devices = s.Hub.Devices(ctx, room)

	// Writer: the welcome goes first, then whatever the room broadcasts.
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer ws.CloseNow()
		write := func(m any) bool {
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			return wsjson.Write(wctx, ws, m) == nil
		}
		if !write(syncer.Msg{Type: "welcome", Welcome: &welcome}) {
			return
		}
		for {
			select {
			case <-c.done:
				return
			case m := <-c.send:
				if !write(m) {
					return
				}
			}
		}
	}()
	s.Hub.SetPresence(ctx, room, c.device, hello.Label, true)

	for {
		var m syncer.Msg
		// Clients ping every few seconds; silence means the link is dead.
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := wsjson.Read(rctx, ws, &m)
		cancel()
		if err != nil {
			break
		}
		switch m.Type {
		case "ping":
			c.Send(syncer.Msg{Type: "pong", T: m.T, Seq: room.Seq()})
		case "ops":
			role, err := st.GetRole(ctx, user)
			if err != nil {
				c.Send(syncer.Msg{Type: "error", Error: "role lookup failed"})
				continue
			}
			t0 := time.Now()
			results, err := room.Submit(ctx, c.device, m.Ops, role)
			s.samples.Observe("ServerApplyMs", ms(time.Since(t0)))
			if err != nil {
				c.Send(syncer.Msg{Type: "error", Error: "could not persist ops; please retry"})
				continue
			}
			s.count(results)
			c.Send(syncer.Msg{Type: "ack", Results: results})
		case "stats":
			// Timings measured by the browser: op sent -> echoed back, and page start -> usable.
			if m.SyncMs > 0 && m.SyncMs < 60_000 {
				s.samples.Observe("SyncLatencyMs", m.SyncMs)
			}
			if m.RestoreMs > 0 && m.RestoreMs < 120_000 {
				s.samples.Observe("RestoreMs", m.RestoreMs)
			}
		}
	}
	c.close()
	<-writerDone
}

func (s *Server) count(results []engine.Result) {
	for _, r := range results {
		switch r.Status {
		case engine.StatusApplied:
			s.Metrics.OpsApplied.Add(1)
		case engine.StatusRejected:
			s.Metrics.OpsRejected.Add(1)
		case engine.StatusConflict:
			s.Metrics.OpsConflict.Add(1)
		}
	}
}

// ---- REST ------------------------------------------------------------------

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 5000 {
		limit = 5000
	}
	evs, err := s.Hub.Store().EventsSince(r.Context(), user, after, limit)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": evs})
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	room, err := s.Hub.Room(r.Context(), user)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var body []byte
	var seq int64
	room.Read(func(st *engine.State, sq int64) { body, _ = json.Marshal(st); seq = sq })
	writeJSON(w, http.StatusOK, map[string]any{"seq": seq, "state": json.RawMessage(body)})
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	var req ledger.Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		httpErr(w, http.StatusBadRequest, "bad json")
		return
	}
	if k := r.Header.Get("Idempotency-Key"); k != "" {
		req.Key = k
	}
	if !idRe.MatchString(req.Key) {
		httpErr(w, http.StatusBadRequest, "bad idempotency key")
		return
	}
	s.Metrics.ActionsServed.Add(1)
	rec, err := s.Ledger.Execute(r.Context(), user, req)
	switch {
	case errors.Is(err, ledger.ErrForbidden):
		httpErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, ledger.ErrBadInput):
		httpErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ledger.ErrKeyOwner):
		httpErr(w, http.StatusConflict, err.Error())
	case err != nil:
		httpErr(w, http.StatusInternalServerError, err.Error())
	default:
		code := http.StatusOK
		if rec.Status == "pending" {
			code = http.StatusAccepted
		}
		writeJSON(w, code, rec)
	}
}

func (s *Server) handleGetAction(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	a, err := s.Hub.Store().GetAction(r.Context(), r.PathValue("key"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.UserID != user) {
		// The server never received it: retrying with the same key is safe.
		httpErr(w, http.StatusNotFound, "unknown key")
		return
	}
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleGetRole(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	role, err := s.Hub.Store().GetRole(r.Context(), user)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"role": role})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]int64{
		"connections":    s.Metrics.Connections.Load(),
		"ops_applied":    s.Metrics.OpsApplied.Load(),
		"ops_rejected":   s.Metrics.OpsRejected.Load(),
		"ops_conflict":   s.Metrics.OpsConflict.Load(),
		"actions_served": s.Metrics.ActionsServed.Load(),
	})
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// PublishMetrics writes one CloudWatch EMF record covering the time since
// the previous call: p50/p95 timings, op counts, conflict rate, connections.
func (s *Server) PublishMetrics(w io.Writer, namespace string, dims map[string]string, at time.Time) error {
	s.init()
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	var data []metrics.Datum
	for name, xs := range s.samples.Drain() {
		data = append(data,
			metrics.Datum{Name: name + "P50", Value: metrics.Percentile(xs, 50), Unit: "Milliseconds"},
			metrics.Datum{Name: name + "P95", Value: metrics.Percentile(xs, 95), Unit: "Milliseconds"},
		)
	}
	now := counters{s.Metrics.OpsApplied.Load(), s.Metrics.OpsRejected.Load(), s.Metrics.OpsConflict.Load(), s.Metrics.ActionsServed.Load()}
	d := counters{now.applied - s.published.applied, now.rejected - s.published.rejected, now.conflict - s.published.conflict, now.actions - s.published.actions}
	s.published = now
	rate := 0.0
	if total := d.applied + d.rejected + d.conflict; total > 0 {
		rate = 100 * float64(d.conflict) / float64(total)
	}
	data = append(data,
		metrics.Datum{Name: "OpsApplied", Value: float64(d.applied), Unit: "Count"},
		metrics.Datum{Name: "OpsRejected", Value: float64(d.rejected), Unit: "Count"},
		metrics.Datum{Name: "OpsConflict", Value: float64(d.conflict), Unit: "Count"},
		metrics.Datum{Name: "ConflictRate", Value: rate, Unit: "Percent"},
		metrics.Datum{Name: "ActionsServed", Value: float64(d.actions), Unit: "Count"},
		metrics.Datum{Name: "Connections", Value: float64(s.Metrics.Connections.Load()), Unit: "Count"},
	)
	return metrics.WriteEMF(w, namespace, dims, data, at)
}

// handleLAN lists this machine's private IPv4 addresses, so a page opened as
// localhost can show a QR code that a phone on the same Wi-Fi can reach.
func handleLAN(w http.ResponseWriter, _ *http.Request) {
	ips := []string{}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip := n.IP.To4(); ip != nil && ip.IsPrivate() {
					ips = append(ips, ip.String())
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ips": ips})
}
