// Package ledger runs side-effecting actions (dispatch, notify driver)
// exactly once per idempotency key, however many times a request is
// retried and from however many devices.
package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"statesync/internal/engine"
	"statesync/internal/store"
	"statesync/internal/syncer"
)

var (
	ErrForbidden = errors.New("your role cannot run this action")
	ErrBadInput  = errors.New("bad action request")
	ErrKeyOwner  = errors.New("idempotency key belongs to another user")
)

type Request struct {
	Key      string `json:"key"`
	Action   string `json:"action"`
	TripID   string `json:"tripId"`
	DeviceID string `json:"deviceId"`
}

type Service struct {
	Hub            *syncer.Hub
	Latency        time.Duration // simulated external call time
	NotifyFailRate float64       // probability the SMS gateway fails
	// Executions counts real executions per key (used by tests to prove
	// "exactly once").
	Executions func(key string)
}

// Execute returns the action record. A known key returns its existing
// record without running anything again.
func (s *Service) Execute(ctx context.Context, userID string, req Request) (store.Action, error) {
	if req.Key == "" || req.TripID == "" || (req.Action != "dispatch" && req.Action != "notify_driver") {
		return store.Action{}, ErrBadInput
	}
	st := s.Hub.Store()
	role, err := st.GetRole(ctx, userID)
	if err != nil {
		return store.Action{}, err
	}
	rec, created, err := st.CreateAction(ctx, store.Action{
		Key: req.Key, UserID: userID, DeviceID: req.DeviceID, Action: req.Action, TripID: req.TripID, Status: "pending",
	})
	if err != nil {
		return store.Action{}, err
	}
	if rec.UserID != userID {
		return store.Action{}, ErrKeyOwner
	}
	if !created {
		if bumped, err := st.BumpAttempts(ctx, req.Key); err == nil {
			rec = bumped
		}
		return rec, nil // already running or finished: never run twice
	}

	// The side effect must finish even if the caller's connection drops
	// mid-request; that is exactly the case the ledger exists for.
	ctx = context.WithoutCancel(ctx)
	room, err := s.Hub.Room(ctx, userID)
	if err != nil {
		return rec, err
	}
	var result json.RawMessage
	var execErr error
	if role != engine.RoleDispatcher {
		// Recorded as failed (not just refused) so every device sees why the
		// action did not happen, instead of a request stuck at "sent".
		execErr = fmt.Errorf("%w (role: %s)", ErrForbidden, role)
	} else {
		if s.Executions != nil {
			s.Executions(req.Key)
		}
		result, execErr = s.run(ctx, room, req)
	}
	rec.Status, rec.Result = "confirmed", result
	if execErr != nil {
		rec.Status, rec.Error = "failed", execErr.Error()
	}
	if err := st.UpdateAction(ctx, rec); err != nil {
		return rec, err
	}
	mark, _ := json.Marshal(map[string]any{
		"action": req.Action, "tripId": req.TripID, "status": rec.Status, "result": result, "error": rec.Error,
	})
	_, err = room.SubmitSystem(ctx, []engine.Op{{
		ID: "sys_" + req.Key + "_done", DeviceID: "server", HLC: room.Now(),
		Kind: engine.KindLedgerMark, Path: "ledger/" + req.Key, Value: mark,
	}})
	return rec, err
}

func (s *Service) run(ctx context.Context, room *syncer.Room, req Request) (json.RawMessage, error) {
	var trip *engine.Trip
	room.Read(func(st *engine.State, _ int64) {
		if t := st.Trips[req.TripID]; t != nil {
			c := *t
			trip = &c
		}
	})
	if trip == nil {
		return nil, fmt.Errorf("trip %s does not exist", req.TripID)
	}

	switch req.Action {
	case "dispatch":
		if trip.Status == "dispatched" {
			return already(trip.DispatchKey), nil
		}
		if trip.Step != "dispatch" {
			return nil, fmt.Errorf("trip is at the %s step, not ready to dispatch", trip.Step)
		}
		if len(trip.Conflicts) > 0 {
			return nil, errors.New("not sent: two screens disagree on a value. Choose one, then dispatch again")
		}
		sleep(ctx, s.Latency)
		val, _ := json.Marshal(map[string]string{"key": req.Key})
		res, err := room.SubmitSystem(ctx, []engine.Op{{
			ID: "sys_" + req.Key + "_dispatch", DeviceID: "server", HLC: room.Now(),
			Kind: engine.KindTripDispatch, Path: "trips/" + req.TripID, Value: val,
		}})
		if err != nil {
			return nil, err
		}
		if res[0].Status == engine.StatusRejected {
			if res[0].Code == "dispatched" {
				// Another device dispatched it first with its own key.
				var key string
				room.Read(func(st *engine.State, _ int64) { key = st.Trips[req.TripID].DispatchKey })
				return already(key), nil
			}
			return nil, errors.New(res[0].Reason)
		}
		return json.Marshal(map[string]any{
			"message":   fmt.Sprintf("Trip %s dispatched", req.TripID),
			"reference": "DSP-" + shortRef(req.Key),
		})

	case "notify_driver":
		driver := trip.Str("driver")
		if driver == "" {
			return nil, errors.New("no driver assigned")
		}
		sleep(ctx, s.Latency)
		if s.NotifyFailRate > 0 && rand.Float64() < s.NotifyFailRate {
			return nil, errors.New("SMS gateway timed out")
		}
		return json.Marshal(map[string]any{
			"message":   fmt.Sprintf("SMS sent to %s", driver),
			"reference": "SMS-" + shortRef(req.Key),
		})
	}
	return nil, ErrBadInput
}

func already(key string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"message": "Already dispatched", "alreadyDispatched": true, "dispatchKey": key})
	return b
}

func shortRef(key string) string {
	if len(key) > 6 {
		return key[len(key)-6:]
	}
	return key
}

func sleep(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}
