package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"statesync/internal/engine"
	"statesync/internal/ledger"
	"statesync/internal/store"
	"statesync/internal/syncer"
)

func newTestServer(t *testing.T) *httptest.Server {
	hub := syncer.NewHub(store.NewMemory())
	s := &Server{Hub: hub, Ledger: &ledger.Service{Hub: hub}}
	ts := httptest.NewServer(s.Routes())
	t.Cleanup(ts.Close)
	return ts
}

type tdev struct {
	t  *testing.T
	ws *websocket.Conn
	id string
}

func connect(t *testing.T, ts *httptest.Server, id string, lastSeq int64) (*tdev, *syncer.Welcome) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws?user=u1"
	ws, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	_ = wsjson.Write(ctx, ws, syncer.Msg{Type: "hello", DeviceID: id, LastSeq: lastSeq})
	d := &tdev{t: t, ws: ws, id: id}
	m := d.next("welcome")
	return d, m.Welcome
}

// next reads until a message of the given type arrives.
func (d *tdev) next(typ string) syncer.Msg {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		var m syncer.Msg
		if err := wsjson.Read(ctx, d.ws, &m); err != nil {
			d.t.Fatalf("%s waiting for %s: %v", d.id, typ, err)
		}
		if m.Type == typ {
			return m
		}
	}
}

func (d *tdev) send(ops ...engine.Op) {
	_ = wsjson.Write(context.Background(), d.ws, syncer.Msg{Type: "ops", Ops: ops})
}

func op(dev string, n int, kind, path string, v any) engine.Op {
	b, _ := json.Marshal(v)
	return engine.Op{ID: fmt.Sprintf("%s-%d", dev, n), DeviceID: dev, HLC: fmt.Sprintf("%013d:0000:%s", 1000+n, dev), Kind: kind, Path: path, Value: b}
}

func TestSyncAcrossDevices(t *testing.T) {
	ts := newTestServer(t)
	laptop, w := connect(t, ts, "laptop", 0)
	if w.Seq != 0 || len(w.Events) != 0 {
		t.Fatalf("an empty room has nothing to send, got %+v", w)
	}
	tablet, _ := connect(t, ts, "tablet", 0)

	create := op("laptop", 1, engine.KindTripCreate, "trips/T1", map[string]string{"name": "x"})
	laptop.send(create)
	if ev := tablet.next("events"); ev.Events[0].Op.ID != create.ID || ev.Events[0].Seq != 1 {
		t.Fatalf("tablet did not receive the laptop's op: %+v", ev.Events)
	}
	if ack := laptop.next("ack"); ack.Results[0].Status != engine.StatusApplied {
		t.Fatalf("ack: %+v", ack.Results)
	}

	// A resend after a lost ack is answered from the log, not applied again.
	laptop.send(create)
	if ack := laptop.next("ack"); ack.Results[0].Status != engine.StatusApplied {
		t.Fatalf("dup ack: %+v", ack.Results)
	}

	// The tablet drops off, the laptop keeps working, the tablet catches up
	// from its last seq with exactly the events it missed.
	tablet.ws.CloseNow()
	laptop.send(op("laptop", 2, engine.KindFieldSet, "trips/T1/tanker", "OM-4471"),
		op("laptop", 3, engine.KindFieldSet, "trips/T1/notes", "gate 4"))
	laptop.next("ack")
	_, w2 := connect(t, ts, "tablet", 1)
	if w2.Snapshot != nil || len(w2.Events) != 2 || w2.Events[0].Seq != 2 {
		t.Fatalf("catch-up should be events 2..3, got snapshot=%v events=%d", w2.Snapshot != nil, len(w2.Events))
	}
}

func TestOpsForAnotherDeviceAreRefused(t *testing.T) {
	ts := newTestServer(t)
	laptop, _ := connect(t, ts, "laptop", 0)
	laptop.send(op("tablet", 1, engine.KindTripCreate, "trips/T1", map[string]string{}))
	if ack := laptop.next("ack"); ack.Results[0].Status != engine.StatusRejected {
		t.Fatalf("an op claiming another device id must be refused, got %+v", ack.Results)
	}
}
