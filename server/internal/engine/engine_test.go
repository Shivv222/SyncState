package engine

import (
	"encoding/json"
	"fmt"
	"testing"
)

var planner = Ctx{Role: RolePlanner}

type opb struct {
	n   int
	dev string
}

func (b *opb) op(dev, kind, path string, value any, base ...string) Op {
	b.n++
	v, _ := json.Marshal(value)
	o := Op{ID: fmt.Sprintf("op%03d", b.n), DeviceID: dev, HLC: fmt.Sprintf("%013d:0000:%s", 1000+b.n, dev), Kind: kind, Path: path, Value: v}
	if len(base) > 0 {
		o.Base = base[0]
	}
	return o
}

func mustApply(t *testing.T, s *State, op Op, ctx Ctx, want Status) Result {
	t.Helper()
	r := Apply(s, op, ctx)
	if r.Status != want {
		t.Fatalf("op %s (%s %s): got %s (%s), want %s", op.ID, op.Kind, op.Path, r.Status, r.Reason, want)
	}
	return r
}

func newTrip(t *testing.T, b *opb, s *State) {
	mustApply(t, s, b.op("a", KindTripCreate, "trips/T1", map[string]string{"name": "Sohar run", "depot": "Sohar Terminal"}), planner, StatusApplied)
}

func TestWorkflowGuards(t *testing.T) {
	b, s := &opb{}, NewState()
	newTrip(t, b, s)
	// Can't leave the tanker step without a tanker.
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "tanker", "to": "driver"}), planner, StatusRejected)
	mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/tanker", "OM-4471"), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "tanker", "to": "driver"}), planner, StatusApplied)
	// Skipping is not allowed.
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "driver", "to": "review"}), planner, StatusRejected)
	// Stale "from" is rejected.
	r := mustApply(t, s, b.op("b", KindStepSet, "trips/T1/step", map[string]string{"from": "tanker", "to": "driver"}), planner, StatusRejected)
	if r.Code != "stale" {
		t.Fatalf("want stale, got %s", r.Code)
	}
	// Past the driver step, the tanker can no longer be cleared.
	mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/driver", "R. Al-Harthy", ""), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "driver", "to": "route"}), planner, StatusApplied)
	mustApply(t, s, b.op("b", KindFieldSet, "trips/T1/tanker", ""), planner, StatusRejected)
}

func TestRouteNeedsStopsAndRemoveAfterReviewIsRejected(t *testing.T) {
	b, s := &opb{}, NewState()
	newTrip(t, b, s)
	mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/tanker", "OM-4471"), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "tanker", "to": "driver"}), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/driver", "R. Al-Harthy"), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "driver", "to": "route"}), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/fuelQty", 28500), planner, StatusApplied)
	// The depot is the fixed start; the route still needs a delivery.
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "route", "to": "review"}), planner, StatusRejected)
	mustApply(t, s, b.op("a", KindStopAdd, "trips/T1/stops", map[string]any{"id": "s1", "name": "Nizwa", "order": 1}), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "route", "to": "review"}), planner, StatusApplied)
	// An offline device removing the only delivery, or clearing the depot,
	// would now leave the trip invalid.
	mustApply(t, s, b.op("b", KindStopRemove, "trips/T1/stops", map[string]string{"id": "s1"}), planner, StatusRejected)
	mustApply(t, s, b.op("b", KindFieldSet, "trips/T1/depot", ""), planner, StatusRejected)
	if !s.Trips["T1"].Stops["s1"].Active() || s.Trips["T1"].Str("depot") != "Sohar Terminal" {
		t.Fatal("rejected op must not mutate state")
	}
}

func TestConflictAtDispatchStepBlocksDispatch(t *testing.T) {
	b, s := &opb{}, NewState()
	newTrip(t, b, s)
	for _, o := range []struct {
		kind, path string
		v          any
	}{
		{KindFieldSet, "trips/T1/tanker", "OM-4471"},
		{KindStepSet, "trips/T1/step", map[string]string{"from": "tanker", "to": "driver"}},
		{KindFieldSet, "trips/T1/driver", "K. Al-Amri"},
		{KindStepSet, "trips/T1/step", map[string]string{"from": "driver", "to": "route"}},
		{KindStopAdd, "trips/T1/stops", map[string]any{"id": "s1", "name": "Ibri", "order": 1}},
	} {
		mustApply(t, s, b.op("a", o.kind, o.path, o.v), planner, StatusApplied)
	}
	fuel := b.op("a", KindFieldSet, "trips/T1/fuelQty", 28000)
	mustApply(t, s, fuel, planner, StatusApplied)
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "route", "to": "review"}), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindStepSet, "trips/T1/step", map[string]string{"from": "review", "to": "dispatch"}), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/fuelQty", 30000, fuel.HLC), planner, StatusApplied)

	// Device b was offline and edited the fuel it last saw (the first value).
	late := b.op("b", KindFieldSet, "trips/T1/fuelQty", 29000, fuel.HLC)
	mustApply(t, s, late, planner, StatusConflict)
	if len(s.Trips["T1"].Conflicts) != 1 {
		t.Fatal("the late edit must open a conflict, not be dropped")
	}
	sys := Ctx{Role: RoleDispatcher, System: true}
	if r := Apply(s, b.op("server", KindTripDispatch, "trips/T1", map[string]string{"key": "k1"}), sys); r.Status != StatusRejected || r.Code != "conflict" {
		t.Fatalf("dispatch with an open conflict: got %s %s", r.Status, r.Reason)
	}
	mustApply(t, s, b.op("a", KindConflictResolve, "trips/T1/conflicts", map[string]any{"field": "fuelQty", "value": 29000}), planner, StatusApplied)
	if r := Apply(s, b.op("server", KindTripDispatch, "trips/T1", map[string]string{"key": "k1"}), sys); r.Status != StatusApplied {
		t.Fatalf("dispatch after resolving: got %s %s", r.Status, r.Reason)
	}
	if s.Trips["T1"].Int("fuelQty") != 29000 {
		t.Fatal("the chosen value must be the one dispatched")
	}
}

func TestRouteNeedsDepot(t *testing.T) {
	b, s := &opb{}, NewState()
	mustApply(t, s, b.op("a", KindTripCreate, "trips/T2", map[string]string{"name": "no depot"}), planner, StatusApplied)
	for _, o := range []struct {
		kind, path string
		v          any
	}{
		{KindFieldSet, "trips/T2/tanker", "OM-4471"},
		{KindStepSet, "trips/T2/step", map[string]string{"from": "tanker", "to": "driver"}},
		{KindFieldSet, "trips/T2/driver", "K. Al-Amri"},
		{KindStepSet, "trips/T2/step", map[string]string{"from": "driver", "to": "route"}},
		{KindStopAdd, "trips/T2/stops", map[string]any{"id": "s1", "name": "Ibri", "order": 1}},
		{KindFieldSet, "trips/T2/fuelQty", 20000},
	} {
		mustApply(t, s, b.op("a", o.kind, o.path, o.v), planner, StatusApplied)
	}
	mustApply(t, s, b.op("a", KindStepSet, "trips/T2/step", map[string]string{"from": "route", "to": "review"}), planner, StatusRejected)
	mustApply(t, s, b.op("a", KindFieldSet, "trips/T2/depot", "Mina Al Fahal"), planner, StatusApplied)
	mustApply(t, s, b.op("a", KindStepSet, "trips/T2/step", map[string]string{"from": "route", "to": "review"}), planner, StatusApplied)
}

func TestCriticalConflictAndResolve(t *testing.T) {
	b, s := &opb{}, NewState()
	newTrip(t, b, s)
	set := mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/fuelQty", 25000, ""), planner, StatusApplied)
	_ = set
	base := s.Trips["T1"].Fields["fuelQty"].HLC
	// Tablet edits from the latest version: fine.
	mustApply(t, s, b.op("tablet", KindFieldSet, "trips/T1/fuelQty", 30000, base), planner, StatusApplied)
	// Laptop was offline and edited from the old version: conflict.
	if r := mustApply(t, s, b.op("laptop", KindFieldSet, "trips/T1/fuelQty", 28500, base), planner, StatusConflict); r.ConflictID == "" {
		t.Fatal("conflict result must carry a conflict id")
	}
	tr := s.Trips["T1"]
	if tr.Int("fuelQty") != 30000 || len(tr.Conflicts) != 1 || len(tr.Conflicts[0].Candidates) != 2 {
		t.Fatalf("unexpected state after conflict: %+v", tr.Conflicts)
	}
	// A further edit by the same device replaces its candidate.
	mustApply(t, s, b.op("laptop", KindFieldSet, "trips/T1/fuelQty", 29000, base), planner, StatusConflict)
	if n := len(s.Trips["T1"].Conflicts[0].Candidates); n != 2 {
		t.Fatalf("want 2 candidates, got %d", n)
	}
	mustApply(t, s, b.op("tablet", KindConflictResolve, "trips/T1/conflicts", map[string]any{"field": "fuelQty", "value": 28500}), planner, StatusApplied)
	if got := s.Trips["T1"].Int("fuelQty"); got != 28500 || len(s.Trips["T1"].Conflicts) != 0 {
		t.Fatalf("resolve failed: fuel=%d conflicts=%d", got, len(s.Trips["T1"].Conflicts))
	}
	// Resolving twice is stale.
	mustApply(t, s, b.op("laptop", KindConflictResolve, "trips/T1/conflicts", map[string]any{"field": "fuelQty", "value": 1}), planner, StatusRejected)
}

func TestDocumentLWWIgnoresOlderWrites(t *testing.T) {
	b, s := &opb{}, NewState()
	newTrip(t, b, s)
	newer := b.op("a", KindFieldSet, "trips/T1/notes", "new")
	older := b.op("b", KindFieldSet, "trips/T1/notes", "old")
	older.HLC, newer.HLC = "0000000000500:0000:b", "0000000000900:0000:a"
	mustApply(t, s, newer, planner, StatusApplied)
	mustApply(t, s, older, planner, StatusApplied)
	if s.Trips["T1"].Str("notes") != "new" {
		t.Fatal("older write must not win")
	}
}

func TestPermissions(t *testing.T) {
	b, s := &opb{}, NewState()
	newTrip(t, b, s)
	viewer := Ctx{Role: RoleViewer}
	r := mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/notes", "x"), viewer, StatusRejected)
	if r.Code != "permission" {
		t.Fatalf("want permission code, got %q", r.Code)
	}
	mustApply(t, s, b.op("a", KindUISet, "devices/a/ui", map[string]any{"view": "trip"}), viewer, StatusApplied)
	mustApply(t, s, b.op("a", KindUISet, "devices/b/ui", map[string]any{}), viewer, StatusRejected)
	mustApply(t, s, b.op("a", KindTripDispatch, "trips/T1", map[string]any{}), Ctx{Role: RoleDispatcher}, StatusRejected)
	mustApply(t, s, b.op("a", KindLedgerMark, "ledger/k1", map[string]any{"action": "dispatch", "tripId": "T1", "status": "intended"}), planner, StatusRejected)
}

func TestLedgerIsMonotonic(t *testing.T) {
	b, s := &opb{}, NewState()
	disp := Ctx{Role: RoleDispatcher}
	mustApply(t, s, b.op("a", KindLedgerMark, "ledger/k1", map[string]any{"action": "dispatch", "tripId": "T1", "status": "sent"}), disp, StatusApplied)
	mustApply(t, s, b.op("srv", KindLedgerMark, "ledger/k1", map[string]any{"status": "confirmed", "result": map[string]any{"ok": true}}), Ctx{System: true}, StatusApplied)
	mustApply(t, s, b.op("a", KindLedgerMark, "ledger/k1", map[string]any{"action": "dispatch", "tripId": "T1", "status": "intended"}), disp, StatusApplied)
	if s.Ledger["k1"].Status != "confirmed" {
		t.Fatalf("ledger went backwards: %s", s.Ledger["k1"].Status)
	}
	mustApply(t, s, b.op("a", KindLedgerMark, "ledger/k2", map[string]any{"action": "dispatch", "status": "confirmed"}), disp, StatusRejected)
}

func TestDecodeStateFillsNilMaps(t *testing.T) {
	s, err := DecodeState([]byte(`{"trips":{"T1":{"id":"T1","step":"tanker","fields":null}}}`))
	if err != nil {
		t.Fatal(err)
	}
	b := &opb{}
	mustApply(t, s, b.op("a", KindFieldSet, "trips/T1/notes", "hi"), planner, StatusApplied)
}
