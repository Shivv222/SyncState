// Command bench measures the numbers in the README against a running server:
//
//   - cross-device sync latency: device A sends an op, device B receives it
//   - restore time: a fresh device connects and receives the full state
//   - offline replay: one device reconnects with a large outbox
//
// Usage: go run ./cmd/bench -url ws://localhost:8080/ws -n 500 -offline 5000
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"statesync/internal/engine"
	"statesync/internal/hlc"
	"statesync/internal/syncer"
)

type dev struct {
	id    string
	ws    *websocket.Conn
	clock *hlc.Clock
	n     int
}

func dial(ctx context.Context, url, user, id string, lastSeq int64) (*dev, *syncer.Welcome, time.Duration) {
	start := time.Now()
	ws, _, err := websocket.Dial(ctx, fmt.Sprintf("%s?user=%s", url, user), nil)
	if err != nil {
		log.Fatal(err)
	}
	ws.SetReadLimit(64 << 20)
	_ = wsjson.Write(ctx, ws, syncer.Msg{Type: "hello", DeviceID: id, Label: id, LastSeq: lastSeq})
	for {
		var m syncer.Msg
		if err := wsjson.Read(ctx, ws, &m); err != nil {
			log.Fatal(err)
		}
		if m.Type == "welcome" {
			return &dev{id: id, ws: ws, clock: hlc.New(id)}, m.Welcome, time.Since(start)
		}
	}
}

func (d *dev) op(kind, path string, v any) engine.Op {
	d.n++
	b, _ := json.Marshal(v)
	return engine.Op{ID: fmt.Sprintf("%s_%d_%d", d.id, time.Now().UnixNano(), d.n), DeviceID: d.id, HLC: d.clock.Now().String(), Kind: kind, Path: path, Value: b}
}

// waitFor reads until an events message containing opID arrives.
func (d *dev) waitFor(ctx context.Context, opID string) {
	for {
		var m syncer.Msg
		if err := wsjson.Read(ctx, d.ws, &m); err != nil {
			log.Fatal(err)
		}
		for _, e := range m.Events {
			if e.Op.ID == opID {
				return
			}
		}
	}
}

// drainAcks reads until n results have been acknowledged.
func (d *dev) drainAcks(ctx context.Context, n int) (applied int) {
	for got := 0; got < n; {
		var m syncer.Msg
		if err := wsjson.Read(ctx, d.ws, &m); err != nil {
			log.Fatal(err)
		}
		if m.Type == "ack" {
			got += len(m.Results)
			for _, r := range m.Results {
				if r.Status != engine.StatusRejected {
					applied++
				}
			}
		}
	}
	return applied
}

func pct(xs []time.Duration, p float64) time.Duration {
	s := slices.Clone(xs)
	slices.Sort(s)
	return s[int(float64(len(s)-1)*p)]
}

func main() {
	url := flag.String("url", "ws://localhost:8080/ws", "sync endpoint")
	n := flag.Int("n", 500, "ops for the latency test")
	offline := flag.Int("offline", 5000, "ops queued by the offline device")
	flag.Parse()
	ctx := context.Background()
	user := fmt.Sprintf("u_bench_%d", time.Now().Unix())

	a, _, _ := dial(ctx, *url, user, "bench-a", 0)
	b, _, _ := dial(ctx, *url, user, "bench-b", 0)
	create := a.op(engine.KindTripCreate, "trips/TRP-1", map[string]string{"name": "bench"})
	_ = wsjson.Write(ctx, a.ws, syncer.Msg{Type: "ops", Ops: []engine.Op{create}})
	b.waitFor(ctx, create.ID)

	// 1. Cross-device sync latency: A's edit visible on B.
	lat := make([]time.Duration, 0, *n)
	go func() { // A must keep reading so its socket never backs up
		for {
			var m syncer.Msg
			if wsjson.Read(ctx, a.ws, &m) != nil {
				return
			}
		}
	}()
	for i := 0; i < *n; i++ {
		op := a.op(engine.KindFieldSet, "trips/TRP-1/notes", fmt.Sprintf("note %d", i))
		t0 := time.Now()
		_ = wsjson.Write(ctx, a.ws, syncer.Msg{Type: "ops", Ops: []engine.Op{op}})
		b.waitFor(ctx, op.ID)
		lat = append(lat, time.Since(t0))
	}
	fmt.Printf("sync latency A→B over %d ops: p50=%v p95=%v p99=%v\n", *n, pct(lat, .5).Round(10*time.Microsecond), pct(lat, .95).Round(10*time.Microsecond), pct(lat, .99).Round(10*time.Microsecond))

	// 2. Offline replay: a device comes back with a large outbox.
	c, _, _ := dial(ctx, *url, user, "bench-c", 0)
	ops := make([]engine.Op, *offline)
	for i := range ops {
		if i%2 == 0 {
			ops[i] = c.op(engine.KindStopAdd, "trips/TRP-1/stops", map[string]any{"id": fmt.Sprintf("s%d", i%50), "name": "Ibri", "order": i})
		} else {
			ops[i] = c.op(engine.KindFieldSet, "trips/TRP-1/notes", fmt.Sprintf("offline %d", i))
		}
	}
	t0 := time.Now()
	for i := 0; i < len(ops); i += 200 {
		_ = wsjson.Write(ctx, c.ws, syncer.Msg{Type: "ops", Ops: ops[i:min(i+200, len(ops))]})
	}
	applied := c.drainAcks(ctx, len(ops))
	fmt.Printf("offline replay: %d/%d ops applied in %v\n", applied, len(ops), time.Since(t0).Round(time.Millisecond))

	// 3. Restore on a new device: full state over the wire.
	var restores []time.Duration
	for i := 0; i < 20; i++ {
		d, w, took := dial(ctx, *url, user, fmt.Sprintf("bench-new-%d", i), 0)
		if w.Snapshot == nil {
			log.Fatal("expected a snapshot for a new device")
		}
		restores = append(restores, took)
		d.ws.CloseNow()
	}
	fmt.Printf("restore on a new device (state after %d events): p50=%v p95=%v\n", *n+*offline+1, pct(restores, .5).Round(10*time.Microsecond), pct(restores, .95).Round(10*time.Microsecond))
}
