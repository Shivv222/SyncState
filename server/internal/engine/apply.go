package engine

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type fieldSpec struct {
	tier      Tier
	label     string
	canonical func(json.RawMessage) (json.RawMessage, error)
}

const MaxFuelLitres = 60000

var fieldSpecs = map[string]fieldSpec{
	"tanker":  {TierDocument, "Tanker", stringValue(40)},
	"depot":   {TierDocument, "Depot", stringValue(60)},
	"notes":   {TierDocument, "Notes", stringValue(500)},
	"driver":  {TierCritical, "Driver", stringValue(60)},
	"fuelQty": {TierCritical, "Fuel quantity", intValue(0, MaxFuelLitres)},
}

func stringValue(maxLen int) func(json.RawMessage) (json.RawMessage, error) {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("expected a string")
		}
		s = strings.TrimSpace(s)
		if len(s) > maxLen {
			return nil, fmt.Errorf("must be at most %d characters", maxLen)
		}
		return json.Marshal(s)
	}
}

func intValue(lo, hi int) func(json.RawMessage) (json.RawMessage, error) {
	return func(raw json.RawMessage) (json.RawMessage, error) {
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("expected a number")
		}
		n := int(f)
		if float64(n) != f || n < lo || n > hi {
			return nil, fmt.Errorf("must be a whole number between %d and %d", lo, hi)
		}
		return json.Marshal(n)
	}
}

// TierOf derives the tier from the op itself; the client's claim is ignored.
func TierOf(op Op) Tier {
	switch op.Kind {
	case KindUISet:
		return TierEphemeral
	case KindStepSet:
		return TierWorkflow
	case KindConflictResolve:
		return TierCritical
	case KindFieldSet:
		if _, field, ok := tripPath(op.Path); ok {
			if spec, ok := fieldSpecs[field]; ok {
				return spec.tier
			}
		}
		return TierDocument
	case KindLedgerMark:
		return TierAction
	case KindTripDispatch:
		return TierSystem
	default:
		return TierDocument
	}
}

// opError is a rejection with a machine-readable code.
type opError struct{ code, msg string }

func (e *opError) Error() string { return e.msg }

func reject(code, format string, args ...any) *opError {
	return &opError{code: code, msg: fmt.Sprintf(format, args...)}
}

// Apply applies one op to s in place and reports what happened. A rejected
// op leaves s untouched. Apply is deterministic.
func Apply(s *State, op Op, ctx Ctx) Result {
	res := Result{OpID: op.ID, Status: StatusApplied}
	conflictID, err := apply(s, op, ctx)
	switch {
	case err != nil:
		res.Status, res.Reason, res.Code = StatusRejected, err.msg, err.code
	case conflictID != "":
		res.Status, res.ConflictID = StatusConflict, conflictID
	}
	return res
}

// ApplyAll applies ops in order and returns one result per op.
func ApplyAll(s *State, ops []Op, ctx Ctx) []Result {
	out := make([]Result, len(ops))
	for i, op := range ops {
		out[i] = Apply(s, op, ctx)
	}
	return out
}

func apply(s *State, op Op, ctx Ctx) (string, *opError) {
	if op.ID == "" || op.HLC == "" || op.DeviceID == "" {
		return "", reject("invalid", "op is missing id, hlc or deviceId")
	}
	if err := permitted(op, ctx); err != nil {
		return "", err
	}
	switch op.Kind {
	case KindUISet:
		return "", applyUI(s, op)
	case KindLedgerMark:
		return "", applyLedger(s, op, ctx)
	case KindTripCreate:
		return "", applyTripCreate(s, op)
	}

	tripID, _, ok := tripPath(op.Path)
	if !ok {
		return "", reject("invalid", "bad path %q", op.Path)
	}
	t := s.Trips[tripID]
	if t == nil {
		return "", reject("missing", "trip %s does not exist", tripID)
	}
	if t.Status == "dispatched" {
		return "", reject("dispatched", "trip %s is already dispatched", tripID)
	}

	// Mutate a copy and commit only if the business invariants still hold,
	// so no interleaving of ops can produce an invalid trip.
	next := t.clone()
	var conflictID string
	var err *opError
	switch op.Kind {
	case KindFieldSet:
		conflictID, err = applyFieldSet(next, op)
	case KindStopAdd:
		err = applyStopAdd(next, op)
	case KindStopRemove:
		err = applyStopRemove(next, op)
	case KindStepSet:
		err = applyStep(next, op)
	case KindConflictResolve:
		err = applyResolve(next, op)
	case KindTripDispatch:
		err = applyDispatch(next, op)
	default:
		err = reject("invalid", "unknown op kind %q", op.Kind)
	}
	if err != nil {
		return "", err
	}
	if verr := next.Check(); verr != nil {
		return "", reject("invariant", "%s", verr.Error())
	}
	s.Trips[tripID] = next
	return conflictID, nil
}

func permitted(op Op, ctx Ctx) *opError {
	if ctx.System {
		return nil
	}
	switch op.Kind {
	case KindTripDispatch:
		return reject("permission", "only the server can dispatch a trip")
	case KindUISet:
		return nil // everyone may record where they are
	}
	switch ctx.Role {
	case RoleViewer:
		return reject("permission", "your role (viewer) cannot edit trips")
	case RolePlanner:
		if op.Kind == KindLedgerMark {
			return reject("permission", "your role (planner) cannot run dispatch actions")
		}
		return nil
	case RoleDispatcher:
		return nil
	}
	return reject("permission", "unknown role %q", ctx.Role)
}

// tripPath parses "trips/{id}" and "trips/{id}/{field}".
func tripPath(p string) (id, field string, ok bool) {
	parts := strings.Split(p, "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] != "trips" || parts[1] == "" {
		return "", "", false
	}
	if len(parts) == 3 {
		field = parts[2]
	}
	return parts[1], field, true
}

func applyUI(s *State, op Op) *opError {
	want := "devices/" + op.DeviceID + "/ui"
	if op.Path != want {
		return reject("invalid", "a device can only write its own UI state")
	}
	if len(op.Value) == 0 || !json.Valid(op.Value) {
		return reject("invalid", "ui value must be JSON")
	}
	d := s.Devices[op.DeviceID]
	if d != nil && d.HLC >= op.HLC {
		return nil // an older snapshot of the UI; latest wins, never a conflict
	}
	s.Devices[op.DeviceID] = &DeviceUI{DeviceID: op.DeviceID, UI: compact(op.Value), HLC: op.HLC}
	return nil
}

func applyTripCreate(s *State, op Op) *opError {
	id, field, ok := tripPath(op.Path)
	if !ok || field != "" {
		return reject("invalid", "bad path %q", op.Path)
	}
	if _, exists := s.Trips[id]; exists {
		return reject("exists", "trip %s already exists", id)
	}
	var v struct {
		Name  string `json:"name"`
		Depot string `json:"depot"`
	}
	_ = json.Unmarshal(op.Value, &v)
	t := &Trip{
		ID: id, Name: strings.TrimSpace(v.Name), CreatedHLC: op.HLC, CreatedBy: op.DeviceID,
		Step: Steps[0], StepHLC: op.HLC, Status: "planning",
		Fields: map[string]*Field{}, Stops: map[string]*Stop{}, Conflicts: []Conflict{},
	}
	// Every trip starts where the tanker loads. It is set at creation and
	// can still be changed like any document field.
	if depot := strings.TrimSpace(v.Depot); depot != "" && len(depot) <= 60 {
		b, _ := json.Marshal(depot)
		t.Fields["depot"] = &Field{Value: b, HLC: op.HLC, By: op.DeviceID}
	}
	s.Trips[id] = t
	return nil
}

func applyFieldSet(t *Trip, op Op) (string, *opError) {
	_, name, _ := tripPath(op.Path)
	spec, ok := fieldSpecs[name]
	if !ok {
		return "", reject("invalid", "unknown field %q", name)
	}
	val, err := spec.canonical(op.Value)
	if err != nil {
		return "", reject("invalid", "%s %s", spec.label, err.Error())
	}
	cur := t.Fields[name]
	if cur == nil {
		cur = &Field{}
	}

	if spec.tier != TierCritical {
		if op.HLC > cur.HLC { // per-field last-writer-wins by HLC
			t.Fields[name] = &Field{Value: val, HLC: op.HLC, By: op.DeviceID}
		}
		return "", nil
	}

	// Critical field: accept only if the writer saw the current version.
	incoming := Candidate{Value: val, HLC: op.HLC, By: op.DeviceID, OpID: op.ID}
	if ci := t.conflictFor(name); ci >= 0 {
		t.Conflicts[ci].addCandidate(incoming)
		return t.Conflicts[ci].ID, nil
	}
	if op.Base == cur.HLC {
		t.Fields[name] = &Field{Value: val, HLC: op.HLC, By: op.DeviceID}
		return "", nil
	}
	if cur.By == op.DeviceID {
		// The only unseen write is this device's own (its edits arrived out
		// of order). Nobody else's work is at stake: newest HLC wins.
		if op.HLC > cur.HLC {
			t.Fields[name] = &Field{Value: val, HLC: op.HLC, By: op.DeviceID}
		}
		return "", nil
	}
	if string(cur.Value) == string(val) {
		return "", nil // both sides chose the same value: nothing to resolve
	}
	c := Conflict{ID: "c_" + op.ID, Field: name}
	c.Candidates = []Candidate{{Value: cur.Value, HLC: cur.HLC, By: cur.By, Stored: true}, incoming}
	t.Conflicts = append(t.Conflicts, c)
	return c.ID, nil
}

func (c *Conflict) addCandidate(in Candidate) {
	for i, existing := range c.Candidates {
		if !existing.Stored && existing.By == in.By {
			c.Candidates[i] = in // a device's newer edit replaces its older one
			return
		}
	}
	c.Candidates = append(c.Candidates, in)
}

func applyResolve(t *Trip, op Op) *opError {
	// Resolution targets the field, not a conflict id: a device's optimistic
	// view may have raised the same conflict under a different id before the
	// server saw it, and there is only ever one open conflict per field.
	var v struct {
		Field string          `json:"field"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(op.Value, &v); err != nil {
		return reject("invalid", "bad resolve payload")
	}
	idx := t.conflictFor(v.Field)
	if idx < 0 {
		return reject("stale", "conflict was already resolved")
	}
	field := v.Field
	val, err := fieldSpecs[field].canonical(v.Value)
	if err != nil {
		return reject("invalid", "%s %s", fieldSpecs[field].label, err.Error())
	}
	t.Fields[field] = &Field{Value: val, HLC: op.HLC, By: op.DeviceID}
	t.Conflicts = append(t.Conflicts[:idx:idx], t.Conflicts[idx+1:]...)
	return nil
}

func applyStopAdd(t *Trip, op Op) *opError {
	var v struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Order int    `json:"order"`
	}
	if err := json.Unmarshal(op.Value, &v); err != nil || v.ID == "" {
		return reject("invalid", "stop needs an id")
	}
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || len(v.Name) > 60 {
		return reject("invalid", "stop name must be 1-60 characters")
	}
	st := t.Stops[v.ID]
	if st == nil {
		st = &Stop{ID: v.ID}
		t.Stops[v.ID] = st
	}
	if op.HLC > st.UpdHLC {
		st.Name, st.Order, st.UpdHLC, st.By = v.Name, v.Order, op.HLC, op.DeviceID
	}
	if op.HLC > st.AddHLC {
		st.AddHLC = op.HLC
	}
	return nil
}

func applyStopRemove(t *Trip, op Op) *opError {
	var v struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(op.Value, &v); err != nil || v.ID == "" {
		return reject("invalid", "stop needs an id")
	}
	st := t.Stops[v.ID]
	if st == nil {
		return reject("missing", "stop %s does not exist", v.ID)
	}
	if op.HLC > st.RemoveHLC {
		st.RemoveHLC = op.HLC
	}
	return nil
}

func applyStep(t *Trip, op Op) *opError {
	var v struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.Unmarshal(op.Value, &v); err != nil {
		return reject("invalid", "bad step payload")
	}
	from, to := StepIndex(v.From), StepIndex(v.To)
	if from < 0 || to < 0 {
		return reject("invalid", "unknown step")
	}
	if v.From != t.Step {
		return reject("stale", "stale transition %s → %s: trip is now at %s", v.From, v.To, t.Step)
	}
	if to > from+1 {
		return reject("invalid", "cannot skip from %s to %s", v.From, v.To)
	}
	if v.To == "dispatch" && to > from && len(t.Conflicts) > 0 {
		return reject("conflict", "settle the open conflict before moving to dispatch")
	}
	t.Step, t.StepHLC = v.To, op.HLC
	return nil
}

func applyDispatch(t *Trip, op Op) *opError {
	var v struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(op.Value, &v)
	if t.Step != "dispatch" {
		return reject("invalid", "trip must be at the dispatch step (it is at %s)", t.Step)
	}
	if len(t.Conflicts) > 0 {
		// Two screens disagree about something that matters: a person has to
		// choose before anything is sent.
		return reject("conflict", "settle the open conflict before dispatching")
	}
	t.Status, t.DispatchKey = "dispatched", v.Key
	return nil
}

var ledgerRank = map[string]int{"intended": 0, "sent": 1, "confirmed": 2, "failed": 2}

func applyLedger(s *State, op Op, ctx Ctx) *opError {
	key := strings.TrimPrefix(op.Path, "ledger/")
	if key == "" || key == op.Path {
		return reject("invalid", "bad ledger path %q", op.Path)
	}
	var v struct {
		Action string          `json:"action"`
		TripID string          `json:"tripId"`
		Status string          `json:"status"`
		Result json.RawMessage `json:"result,omitempty"`
		Error  string          `json:"error,omitempty"`
	}
	if err := json.Unmarshal(op.Value, &v); err != nil {
		return reject("invalid", "bad ledger payload")
	}
	rank, ok := ledgerRank[v.Status]
	if !ok {
		return reject("invalid", "unknown ledger status %q", v.Status)
	}
	if rank == 2 && !ctx.System {
		return reject("permission", "only the server can confirm or fail an action")
	}
	e := s.Ledger[key]
	if e == nil {
		if v.Action != "dispatch" && v.Action != "notify_driver" {
			return reject("invalid", "unknown action %q", v.Action)
		}
		e = &LedgerEntry{Key: key, Action: v.Action, TripID: v.TripID, Status: v.Status, Device: op.DeviceID, HLC: op.HLC}
		s.Ledger[key] = e
	} else if v.Status == "sent" && e.Status == "sent" {
		e.Retries++ // a safe retry with the same idempotency key
	}
	// Statuses only move forward: a late "sent" can never undo "confirmed".
	if rank > ledgerRank[e.Status] {
		e.Status, e.HLC = v.Status, op.HLC
	}
	if rank == 2 {
		e.Result, e.Error = compact(v.Result), v.Error
	}
	return nil
}

// ActiveStops returns the stops that are present, in route order.
func (t *Trip) ActiveStops() []*Stop {
	out := []*Stop{}
	for _, s := range t.Stops {
		if s.Active() {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (t *Trip) Str(field string) string {
	var s string
	if f := t.Fields[field]; f != nil {
		_ = json.Unmarshal(f.Value, &s)
	}
	return s
}

func (t *Trip) Int(field string) int {
	var n int
	if f := t.Fields[field]; f != nil {
		_ = json.Unmarshal(f.Value, &n)
	}
	return n
}

func (t *Trip) conflictFor(field string) int {
	for i, c := range t.Conflicts {
		if c.Field == field {
			return i
		}
	}
	return -1
}

// Check enforces the business invariants: a trip can never be past a step
// whose requirements are not met, whatever order edits arrive in.
func (t *Trip) Check() error {
	si := StepIndex(t.Step)
	if si < 0 {
		return fmt.Errorf("unknown step %q", t.Step)
	}
	if si > 0 && t.Str("tanker") == "" {
		return fmt.Errorf("pick a tanker first")
	}
	if si > 1 && t.Str("driver") == "" {
		return fmt.Errorf("pick a driver first")
	}
	if si > 2 {
		// The route is the depot (fixed start) plus at least one delivery.
		if t.Str("depot") == "" {
			return fmt.Errorf("choose the depot the tanker loads at")
		}
		if len(t.ActiveStops()) < 1 {
			return fmt.Errorf("add at least one delivery stop")
		}
		if t.Int("fuelQty") <= 0 {
			return fmt.Errorf("enter the fuel quantity")
		}
	}
	if t.Status == "dispatched" && len(t.Conflicts) > 0 {
		return fmt.Errorf("a dispatched trip cannot have open conflicts")
	}
	if t.Status == "dispatched" && t.Step != "dispatch" {
		return fmt.Errorf("a dispatched trip must stay at the dispatch step")
	}
	return nil
}

func (t *Trip) clone() *Trip {
	c := *t
	c.Fields = make(map[string]*Field, len(t.Fields))
	for k, f := range t.Fields {
		fc := *f
		c.Fields[k] = &fc
	}
	c.Stops = make(map[string]*Stop, len(t.Stops))
	for k, s := range t.Stops {
		sc := *s
		c.Stops[k] = &sc
	}
	c.Conflicts = make([]Conflict, len(t.Conflicts))
	for i, cf := range t.Conflicts {
		cf.Candidates = append([]Candidate(nil), cf.Candidates...)
		c.Conflicts[i] = cf
	}
	return &c
}

// Clone deep-copies a state. Raw JSON values are immutable once stored, so
// they are shared rather than copied.
func (s *State) Clone() *State {
	out := NewState()
	for k, t := range s.Trips {
		out.Trips[k] = t.clone()
	}
	for k, d := range s.Devices {
		dc := *d
		out.Devices[k] = &dc
	}
	for k, e := range s.Ledger {
		ec := *e
		out.Ledger[k] = &ec
	}
	return out
}

// Validate checks every trip's invariants (used by the simulation harness).
func (s *State) Validate() error {
	for id, t := range s.Trips {
		if err := t.Check(); err != nil {
			return fmt.Errorf("trip %s: %w", id, err)
		}
	}
	return nil
}

func compact(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	b, _ := json.Marshal(v)
	return b
}
