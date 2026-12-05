package engine

import "encoding/json"

// Replay applies an op from the server log. The log records the decision
// made at the time, so rejected ops are skipped and accepted ones are
// re-applied without re-checking permissions: a role revoked later must not
// rewrite history. Server, devices and the timeline all replay this way.
func Replay(s *State, op Op, status Status) {
	if status == StatusRejected {
		return
	}
	Apply(s, op, Ctx{System: true})
}

// DecodeState parses a state and fills in nil maps so Apply never writes
// into a nil map, whatever the JSON looked like.
func DecodeState(b []byte) (*State, error) {
	s := NewState()
	if len(b) > 0 && string(b) != "null" {
		if err := json.Unmarshal(b, s); err != nil {
			return nil, err
		}
	}
	s.normalize()
	return s, nil
}

func (s *State) normalize() {
	if s.Trips == nil {
		s.Trips = map[string]*Trip{}
	}
	if s.Devices == nil {
		s.Devices = map[string]*DeviceUI{}
	}
	if s.Ledger == nil {
		s.Ledger = map[string]*LedgerEntry{}
	}
	for _, t := range s.Trips {
		if t.Fields == nil {
			t.Fields = map[string]*Field{}
		}
		if t.Stops == nil {
			t.Stops = map[string]*Stop{}
		}
		if t.Conflicts == nil {
			t.Conflicts = []Conflict{}
		}
	}
}
