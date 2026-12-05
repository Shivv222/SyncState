//go:build js && wasm

// Command wasm exposes the shared merge engine to the browser as
// globalThis.StateSyncEngine. Every function takes and returns JSON strings,
// so the browser runs exactly the code the server runs.
//
// Build: GOOS=js GOARCH=wasm go build -o ../web/public/engine.wasm ./cmd/wasm
package main

import (
	"encoding/json"
	"syscall/js"

	"statesync/internal/engine"
)

type event struct {
	Seq    int64         `json:"seq"`
	Op     engine.Op     `json:"op"`
	Result engine.Result `json:"result"`
}

func errJSON(err error) any {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(b)
}

// applyOps(stateJSON, opsJSON, role) -> {"state":…, "results":[…]}
// Builds a device's optimistic view: confirmed state + its pending ops.
func applyOps(_ js.Value, args []js.Value) any {
	s, err := engine.DecodeState([]byte(args[0].String()))
	if err != nil {
		return errJSON(err)
	}
	var ops []engine.Op
	if err := json.Unmarshal([]byte(args[1].String()), &ops); err != nil {
		return errJSON(err)
	}
	results := engine.ApplyAll(s, ops, engine.Ctx{Role: engine.Role(args[2].String())})
	b, _ := json.Marshal(map[string]any{"state": s, "results": results})
	return string(b)
}

// replay(stateJSON, eventsJSON) -> stateJSON
// Folds server events (already ordered by seq) into a state.
func replay(_ js.Value, args []js.Value) any {
	s, err := engine.DecodeState([]byte(args[0].String()))
	if err != nil {
		return errJSON(err)
	}
	var evs []event
	if err := json.Unmarshal([]byte(args[1].String()), &evs); err != nil {
		return errJSON(err)
	}
	for _, ev := range evs {
		engine.Replay(s, ev.Op, ev.Result.Status)
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// replayFrames(eventsJSON) -> [stateJSON after each event]
// Powers the session timeline: one rebuilt state per event.
func replayFrames(_ js.Value, args []js.Value) any {
	var evs []event
	if err := json.Unmarshal([]byte(args[0].String()), &evs); err != nil {
		return errJSON(err)
	}
	s := engine.NewState()
	frames := make([]json.RawMessage, len(evs))
	for i, ev := range evs {
		engine.Replay(s, ev.Op, ev.Result.Status)
		frames[i], _ = json.Marshal(s)
	}
	b, _ := json.Marshal(frames)
	return string(b)
}

// tierOf(opJSON) -> tier
func tierOf(_ js.Value, args []js.Value) any {
	var op engine.Op
	if err := json.Unmarshal([]byte(args[0].String()), &op); err != nil {
		return ""
	}
	return string(engine.TierOf(op))
}

func main() {
	js.Global().Set("StateSyncEngine", js.ValueOf(map[string]any{
		"applyOps":     js.FuncOf(applyOps),
		"replay":       js.FuncOf(replay),
		"replayFrames": js.FuncOf(replayFrames),
		"tierOf":       js.FuncOf(tierOf),
		"steps":        js.ValueOf([]any{"tanker", "driver", "route", "review", "dispatch"}),
		"rulesVersion": engine.RulesVersion,
	}))
	if ready := js.Global().Get("__stateSyncEngineReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {} // keep the Go runtime alive
}
