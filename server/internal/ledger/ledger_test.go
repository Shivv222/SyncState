package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"statesync/internal/engine"
	"statesync/internal/store"
	"statesync/internal/syncer"
)

// readyTrip builds trip T1 up to the dispatch step.
func readyTrip(t *testing.T, hub *syncer.Hub) *syncer.Room {
	t.Helper()
	ctx := context.Background()
	room, err := hub.Room(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	op := func(kind, path string, v any, base string) engine.Op {
		n++
		b, _ := json.Marshal(v)
		return engine.Op{ID: fmt.Sprintf("o%d", n), DeviceID: "laptop", HLC: fmt.Sprintf("%013d:0000:laptop", n), Kind: kind, Path: path, Value: b, Base: base}
	}
	step := func(from, to string) engine.Op {
		return op(engine.KindStepSet, "trips/T1/step", map[string]string{"from": from, "to": to}, "")
	}
	ops := []engine.Op{
		op(engine.KindTripCreate, "trips/T1", map[string]string{"name": "x", "depot": "Sohar Terminal"}, ""),
		op(engine.KindFieldSet, "trips/T1/tanker", "OM-4471", ""),
		step("tanker", "driver"),
		op(engine.KindFieldSet, "trips/T1/driver", "R. Al-Harthy", ""),
		step("driver", "route"),
		op(engine.KindStopAdd, "trips/T1/stops", map[string]any{"id": "a", "name": "Sohar", "order": 1}, ""),
		op(engine.KindStopAdd, "trips/T1/stops", map[string]any{"id": "b", "name": "Nizwa", "order": 2}, ""),
		op(engine.KindFieldSet, "trips/T1/fuelQty", 28500, ""),
		step("route", "review"),
		step("review", "dispatch"),
	}
	res, err := room.Submit(ctx, "laptop", ops, engine.RoleDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range res {
		if r.Status != engine.StatusApplied {
			t.Fatalf("setup op %d: %s %s", i, r.Status, r.Reason)
		}
	}
	return room
}

func TestRetriesWithSameKeyExecuteOnce(t *testing.T) {
	hub := syncer.NewHub(store.NewMemory())
	room := readyTrip(t, hub)
	var execs atomic.Int32
	svc := &Service{Hub: hub, Latency: 30 * time.Millisecond, Executions: func(string) { execs.Add(1) }}

	// The laptop's request, its retry after a timeout, and the tablet's
	// "retry safely" button all race with the same key.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.Execute(context.Background(), "u1", Request{Key: "k-dispatch-1", Action: "dispatch", TripID: "T1", DeviceID: fmt.Sprint("dev", i)})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if n := execs.Load(); n != 1 {
		t.Fatalf("executed %d times, want 1", n)
	}
	a, _ := hub.Store().GetAction(context.Background(), "k-dispatch-1")
	if a.Status != "confirmed" || a.Attempts != 8 {
		t.Fatalf("want confirmed after 8 attempts, got %s after %d", a.Status, a.Attempts)
	}
	room.Read(func(s *engine.State, _ int64) {
		if s.Trips["T1"].Status != "dispatched" || s.Ledger["k-dispatch-1"].Status != "confirmed" {
			t.Fatalf("state not updated: trip=%s ledger=%+v", s.Trips["T1"].Status, s.Ledger["k-dispatch-1"])
		}
	})
}

func TestTwoDevicesDispatchSameTripWithDifferentKeys(t *testing.T) {
	hub := syncer.NewHub(store.NewMemory())
	room := readyTrip(t, hub)
	svc := &Service{Hub: hub}
	ctx := context.Background()

	a, err := svc.Execute(ctx, "u1", Request{Key: "k-laptop", Action: "dispatch", TripID: "T1", DeviceID: "laptop"})
	if err != nil || a.Status != "confirmed" {
		t.Fatalf("first dispatch: %v %+v", err, a)
	}
	b, err := svc.Execute(ctx, "u1", Request{Key: "k-tablet", Action: "dispatch", TripID: "T1", DeviceID: "tablet"})
	if err != nil || b.Status != "confirmed" {
		t.Fatalf("second dispatch: %v %+v", err, b)
	}
	var res struct {
		AlreadyDispatched bool   `json:"alreadyDispatched"`
		DispatchKey       string `json:"dispatchKey"`
	}
	_ = json.Unmarshal(b.Result, &res)
	if !res.AlreadyDispatched || res.DispatchKey != "k-laptop" {
		t.Fatalf("second device should see 'already dispatched by k-laptop', got %s", b.Result)
	}
	evs, _ := hub.Store().EventsSince(ctx, "u1", 0, 0)
	n := 0
	for _, e := range evs {
		if e.Op.Kind == engine.KindTripDispatch && e.Result.Status == engine.StatusApplied {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("trip dispatched %d times", n)
	}
	_ = room
}

func TestRoleIsCheckedAtExecutionTime(t *testing.T) {
	hub := syncer.NewHub(store.NewMemory())
	readyTrip(t, hub)
	_ = hub.Store().SetRole(context.Background(), "u1", engine.RolePlanner)
	svc := &Service{Hub: hub}
	rec, err := svc.Execute(context.Background(), "u1", Request{Key: "k", Action: "dispatch", TripID: "T1"})
	if err != nil || rec.Status != "failed" || !strings.Contains(rec.Error, "role") {
		t.Fatalf("want a failed record mentioning the role, got %+v (err %v)", rec, err)
	}
}
