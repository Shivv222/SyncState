// Package engine is the shared merge engine. It is pure (no I/O, no clocks,
// no randomness) so the same code compiles into the Go server and, through
// GOOS=js GOARCH=wasm, into the browser. Given the same starting state and the
// same sequence of operations, every copy produces byte-identical results.
package engine

import "encoding/json"

type Tier string

const (
	TierEphemeral Tier = "ephemeral" // scroll, open panel, draft text: latest wins
	TierWorkflow  Tier = "workflow"  // wizard step: only valid transitions
	TierDocument  Tier = "document"  // stops, notes: add/remove set + per-field LWW
	TierCritical  Tier = "critical"  // fuel quantity, driver: user chooses on conflict
	TierAction    Tier = "action"    // action ledger marks
	TierSystem    Tier = "system"    // server-only effects
)

const (
	KindTripCreate      = "trip.create"
	KindFieldSet        = "field.set"
	KindStopAdd         = "stop.add"
	KindStopRemove      = "stop.remove"
	KindStepSet         = "step.set"
	KindConflictResolve = "conflict.resolve"
	KindUISet           = "ui.set"
	KindLedgerMark      = "ledger.mark"
	KindTripDispatch    = "trip.dispatch"
)

type Op struct {
	ID       string          `json:"id"`
	UserID   string          `json:"userId"`
	DeviceID string          `json:"deviceId"`
	HLC      string          `json:"hlc"`
	Tier     Tier            `json:"tier"`
	Path     string          `json:"path"`
	Kind     string          `json:"kind"`
	Value    json.RawMessage `json:"value,omitempty"`
	// Base is the HLC of the version the device saw when it edited a
	// critical field. A mismatch means someone else changed it meanwhile.
	Base string `json:"base,omitempty"`
}

type Status string

const (
	StatusApplied  Status = "applied"
	StatusRejected Status = "rejected"
	StatusConflict Status = "conflict"
)

type Result struct {
	OpID       string `json:"opId"`
	Status     Status `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Code       string `json:"code,omitempty"` // machine-readable reason: permission | stale | invalid | dispatched | ...
	ConflictID string `json:"conflictId,omitempty"`
}

type Role string

const (
	RoleViewer     Role = "viewer"
	RolePlanner    Role = "planner"
	RoleDispatcher Role = "dispatcher"
)

// Ctx carries who is applying the op. System is set only by the server for
// effects it produces itself (dispatch confirmations, ledger results).
type Ctx struct {
	Role   Role `json:"role"`
	System bool `json:"system"`
}

var Steps = []string{"tanker", "driver", "route", "review", "dispatch"}

func StepIndex(step string) int {
	for i, s := range Steps {
		if s == step {
			return i
		}
	}
	return -1
}

// Field is a last-writer register. Value is canonical JSON so two equal
// values always compare equal byte-for-byte.
type Field struct {
	Value json.RawMessage `json:"value"`
	HLC   string          `json:"hlc"`
	By    string          `json:"by"`
}

type Stop struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Order     int    `json:"order"`
	AddHLC    string `json:"addHlc"`
	RemoveHLC string `json:"removeHlc,omitempty"`
	UpdHLC    string `json:"updHlc"`
	By        string `json:"by"`
}

func (s *Stop) Active() bool { return s.AddHLC > s.RemoveHLC }

type Candidate struct {
	Value  json.RawMessage `json:"value"`
	HLC    string          `json:"hlc"`
	By     string          `json:"by"`
	OpID   string          `json:"opId,omitempty"`
	Stored bool            `json:"stored"` // true for the value currently in the field
}

type Conflict struct {
	ID         string      `json:"id"`
	Field      string      `json:"field"`
	Candidates []Candidate `json:"candidates"`
}

type Trip struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	CreatedHLC  string            `json:"createdHlc"`
	CreatedBy   string            `json:"createdBy"`
	Step        string            `json:"step"`
	StepHLC     string            `json:"stepHlc"`
	Status      string            `json:"status"` // planning | dispatched
	DispatchKey string            `json:"dispatchKey,omitempty"`
	Fields      map[string]*Field `json:"fields"`
	Stops       map[string]*Stop  `json:"stops"`
	Conflicts   []Conflict        `json:"conflicts"`
}

type DeviceUI struct {
	DeviceID string          `json:"deviceId"`
	UI       json.RawMessage `json:"ui"`
	HLC      string          `json:"hlc"`
}

type LedgerEntry struct {
	Key     string          `json:"key"`
	Action  string          `json:"action"`
	TripID  string          `json:"tripId"`
	Status  string          `json:"status"` // intended | sent | confirmed | failed
	Device  string          `json:"device"`
	HLC     string          `json:"hlc"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   string          `json:"error,omitempty"`
	Retries int             `json:"retries"`
}

type State struct {
	Trips   map[string]*Trip        `json:"trips"`
	Devices map[string]*DeviceUI    `json:"devices"`
	Ledger  map[string]*LedgerEntry `json:"ledger"`
}

func NewState() *State {
	return &State{
		Trips:   map[string]*Trip{},
		Devices: map[string]*DeviceUI{},
		Ledger:  map[string]*LedgerEntry{},
	}
}
