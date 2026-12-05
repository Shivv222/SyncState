package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"statesync/internal/auth"
	"statesync/internal/ledger"
	"statesync/internal/store"
	"statesync/internal/syncer"
)

// fakeAuth accepts exactly one token.
type fakeAuth struct{}

func (fakeAuth) check(tok string) (string, error) {
	switch tok {
	case "good":
		return "user-from-token", nil
	case "":
		return "", auth.ErrNoToken
	}
	return "", auth.ErrBadToken
}

func (f fakeAuth) FromRequest(r *http.Request) (string, error) {
	return f.check(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}
func (f fakeAuth) FromToken(_ context.Context, _ *http.Request, tok string) (string, error) {
	return f.check(tok)
}
func (fakeAuth) PublicConfig() map[string]any { return map[string]any{"auth": "cognito"} }

func TestSignInRequired(t *testing.T) {
	hub := syncer.NewHub(store.NewMemory())
	s := &Server{Hub: hub, Ledger: &ledger.Service{Hub: hub}, Auth: fakeAuth{}}
	ts := httptest.NewServer(s.Routes())
	defer ts.Close()

	// REST: no token → 401, ?user= is not a way in.
	res, err := http.Get(ts.URL + "/api/state?user=user-from-token")
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %v %v", res.StatusCode, err)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/api/state", nil)
	req.Header.Set("Authorization", "Bearer good")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("good token: %v %v", res.StatusCode, err)
	}

	// The browser learns how to sign in from /api/config.
	res, _ = http.Get(ts.URL + "/api/config")
	var cfg map[string]any
	_ = json.NewDecoder(res.Body).Decode(&cfg)
	if cfg["auth"] != "cognito" {
		t.Fatalf("config: %v", cfg)
	}
	// /api/lan is off unless asked for.
	if res, _ := http.Get(ts.URL + "/api/lan"); res.StatusCode == http.StatusOK {
		t.Fatal("/api/lan should be disabled")
	}

	// WebSocket: a bad token in the hello closes with 4401.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = wsjson.Write(ctx, ws, syncer.Msg{Type: "hello", DeviceID: "d1", Token: "forged"})
	var m syncer.Msg
	err = wsjson.Read(ctx, ws, &m)
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != closeUnauthorized {
		t.Fatalf("bad token: got %v", err)
	}

	// A good token joins the token's user.
	ws, _, err = websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	_ = wsjson.Write(ctx, ws, syncer.Msg{Type: "hello", DeviceID: "d1", Token: "good"})
	if err := wsjson.Read(ctx, ws, &m); err != nil || m.Type != "welcome" {
		t.Fatalf("good token: %v %v", m.Type, err)
	}
}

func TestPublishMetrics(t *testing.T) {
	hub := syncer.NewHub(store.NewMemory())
	s := &Server{Hub: hub, Ledger: &ledger.Service{Hub: hub}}
	s.Routes()
	s.samples.Observe("SyncLatencyMs", 4)
	s.Metrics.OpsApplied.Add(3)
	s.Metrics.OpsConflict.Add(1)
	var buf strings.Builder
	if err := s.PublishMetrics(&buf, "StateSync", map[string]string{"Service": "t"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(buf.String()), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["SyncLatencyMsP95"] != 4.0 || rec["OpsApplied"] != 3.0 || rec["ConflictRate"] != 25.0 {
		t.Fatalf("record: %v", rec)
	}
	// Counters are published as per-minute deltas.
	buf.Reset()
	_ = s.PublishMetrics(&buf, "StateSync", map[string]string{"Service": "t"}, time.Now())
	_ = json.Unmarshal([]byte(buf.String()), &rec)
	if rec["OpsApplied"] != 0.0 {
		t.Fatalf("second window: %v", rec["OpsApplied"])
	}
}
