// Package sim is a deterministic chaos harness. It runs the real server
// Room, the real ledger service and the real engine against N simulated
// devices over a hostile network (drops, duplicates, reordering, devices
// going offline, roles changing, clocks skewed), then checks that:
//
//  1. every device converges to exactly the server's state,
//  2. no business invariant is ever violated, on the server or on any
//     device's optimistic view, at any step,
//  3. every idempotency key executes at most once, and no trip is
//     dispatched twice.
//
// A run is a pure function of its seed, so any failure is reproducible.
package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"sort"

	"statesync/internal/engine"
	"statesync/internal/hlc"
	"statesync/internal/ledger"
	"statesync/internal/store"
	"statesync/internal/syncer"
)

type Config struct {
	Devices     int
	Steps       int
	Trips       int
	DropRate    float64
	DupRate     float64
	ReorderRate float64
}

func DefaultConfig() Config {
	return Config{Devices: 5, Steps: 400, Trips: 2, DropRate: 0.10, DupRate: 0.10, ReorderRate: 0.30}
}

type Report struct {
	Seed       uint64
	ServerSeq  int64
	Applied    int
	Rejected   int
	Conflicts  int
	SetAside   int
	Dispatched int
	Executions int
}

const user = "u_sim"

type down struct {
	kind    string // events | ack | welcome | pong
	events  []store.Event
	results []engine.Result
	welcome *syncer.Welcome
	seq     int64
}

type up struct {
	from int
	ops  []engine.Op
}

type world struct {
	cfg     Config
	rng     *rand.Rand
	ctx     context.Context
	st      *store.Memory
	room    *syncer.Room
	ledger  *ledger.Service
	clients []*client
	ups     []up
	now     int64
	chaos   bool
	execs   map[string]int
	keys    []string
	opN     int
	report  Report
	pending []pendingDown
}

type client struct {
	w        *world
	idx      int
	id       string
	clock    *hlc.Clock
	online   bool
	role     engine.Role
	conf     *engine.State
	seq      int64
	buffer   map[int64]store.Event
	outbox   []engine.Op
	inbox    []down
	gapTicks int
	behind   bool
}

func (c *client) DeviceID() string { return c.id }

// Send is called by the room (under its lock) for broadcasts.
func (c *client) Send(msg any) bool {
	m, ok := msg.(syncer.Msg)
	if !ok {
		return true
	}
	if m.Type == "events" {
		// The room walks its subscribers in map order; park the message and
		// let the world deliver in device order so runs stay deterministic.
		c.w.pending = append(c.w.pending, pendingDown{c, down{kind: "events", events: m.Events}})
	}
	return true
}

type pendingDown struct {
	c *client
	d down
}

func (w *world) flushPending() {
	sort.SliceStable(w.pending, func(i, j int) bool { return w.pending[i].c.idx < w.pending[j].c.idx })
	for _, p := range w.pending {
		p.c.deliver(p.d)
	}
	w.pending = w.pending[:0]
}

// deliver puts a message on the wire to this client, maybe losing or
// duplicating it.
func (c *client) deliver(d down) {
	w := c.w
	if w.chaos && w.rng.Float64() < w.cfg.DropRate {
		return
	}
	c.inbox = append(c.inbox, d)
	if w.chaos && w.rng.Float64() < w.cfg.DupRate {
		c.inbox = append(c.inbox, d)
	}
}

func Run(seed uint64, cfg Config) (Report, error) {
	ctx := context.Background()
	w := &world{cfg: cfg, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)), ctx: ctx, execs: map[string]int{}, chaos: true}
	w.report.Seed = seed
	w.st = store.NewMemory()
	hub := syncer.NewHub(w.st)
	room, err := hub.Room(ctx, user)
	if err != nil {
		return w.report, err
	}
	room.SetClock(hlc.NewWithSource("server", func() int64 { return w.now }))
	w.room = room
	w.ledger = &ledger.Service{Hub: hub, Executions: func(k string) { w.execs[k]++ }}

	for i := 0; i < cfg.Devices; i++ {
		skew := int64(w.rng.IntN(4000)) - 2000 // device clocks disagree by up to ±2s
		c := &client{w: w, idx: i, id: fmt.Sprintf("dev%d", i), role: store.DefaultRole,
			conf: engine.NewState(), buffer: map[int64]store.Event{}}
		c.clock = hlc.NewWithSource(c.id, func() int64 { return w.now + skew })
		w.clients = append(w.clients, c)
		c.goOnline()
	}

	for step := 0; step < cfg.Steps; step++ {
		w.now += int64(w.rng.IntN(40))
		c := w.clients[w.rng.IntN(len(w.clients))]
		switch p := w.rng.Float64(); {
		case p < 0.40:
			c.edit()
		case p < 0.60:
			w.deliverUp()
		case p < 0.85:
			c.receive()
		case p < 0.91:
			if c.online {
				c.goOffline()
			} else {
				c.goOnline()
			}
		case p < 0.92:
			w.changeRole()
		case p < 0.97:
			c.flush()
		default:
			w.action(c)
		}
		if err := w.checkInvariants(); err != nil {
			return w.report, fmt.Errorf("step %d: %w", step, err)
		}
	}
	if err := w.quiesce(); err != nil {
		return w.report, err
	}
	return w.report, w.checkFinal()
}

// ---- device behaviour -------------------------------------------------------

func (c *client) view() *engine.State {
	v := c.conf.Clone()
	engine.ApplyAll(v, c.outbox, engine.Ctx{Role: c.role})
	return v
}

func (c *client) goOnline() {
	c.online = true
	welcome, err := c.w.room.Join(c.w.ctx, c, c.seq)
	if err != nil {
		panic(err)
	}
	welcome.Role, _ = c.w.st.GetRole(c.w.ctx, user)
	c.deliver(down{kind: "welcome", welcome: &welcome})
	c.sendOutbox()
}

func (c *client) goOffline() {
	c.online = false
	c.w.room.Leave(c)
	c.inbox = nil // whatever was in flight to us is lost with the link
}

func (c *client) sendOutbox() {
	if !c.online || len(c.outbox) == 0 {
		return
	}
	ops := append([]engine.Op(nil), c.outbox...)
	c.w.sendUp(up{from: c.idx, ops: ops})
}

// flush is the heartbeat: resend anything unacknowledged and learn the
// server's latest seq.
func (c *client) flush() {
	if !c.online {
		return
	}
	c.sendOutbox()
	c.deliver(down{kind: "pong", seq: c.w.room.Seq()})
}

func (c *client) rejoin() {
	c.w.room.Leave(c)
	c.goOnline()
	c.gapTicks, c.behind = 0, false
}

func (c *client) receive() {
	if !c.online || len(c.inbox) == 0 {
		if c.online && c.behind {
			c.rejoin()
		}
		return
	}
	i := 0
	if c.w.chaos && c.w.rng.Float64() < c.w.cfg.ReorderRate {
		i = c.w.rng.IntN(len(c.inbox))
	}
	d := c.inbox[i]
	c.inbox = append(c.inbox[:i:i], c.inbox[i+1:]...)
	c.handle(d)
}

func (c *client) handle(d down) {
	switch d.kind {
	case "welcome":
		wl := d.welcome
		c.role = wl.Role
		if wl.Snapshot != nil && wl.Snapshot.Seq > c.seq {
			s, err := engine.DecodeState(wl.Snapshot.State)
			if err != nil {
				panic(err)
			}
			c.conf, c.seq = s, wl.Snapshot.Seq
			for _, ev := range c.w.allOpIDsUpTo(c.seq) {
				c.dropFromOutbox(ev)
			}
		}
		c.ingest(wl.Events)
	case "events":
		c.ingest(d.events)
	case "ack":
		for _, r := range d.results {
			if c.dropFromOutbox(r.OpID) && r.Status == engine.StatusRejected {
				c.w.report.SetAside++
			}
		}
	case "pong":
		if d.seq > c.seq {
			c.behind = true
		}
	}
}

// ingest applies server events strictly in seq order, buffering early ones.
func (c *client) ingest(evs []store.Event) {
	for _, ev := range evs {
		if ev.Seq > c.seq {
			c.buffer[ev.Seq] = ev
		}
	}
	for {
		ev, ok := c.buffer[c.seq+1]
		if !ok {
			break
		}
		delete(c.buffer, ev.Seq)
		syncer.Replay(c.conf, ev)
		c.seq = ev.Seq
		c.clock.UpdateString(ev.Op.HLC)
		c.dropFromOutbox(ev.Op.ID) // our own op came back in order: no longer pending
	}
	if len(c.buffer) > 0 {
		c.gapTicks++
		if c.gapTicks > 3 {
			c.behind = true
		}
	} else {
		c.gapTicks = 0
	}
}

func (c *client) dropFromOutbox(opID string) bool {
	for i, op := range c.outbox {
		if op.ID == opID {
			c.outbox = append(c.outbox[:i:i], c.outbox[i+1:]...)
			return true
		}
	}
	return false
}

func (c *client) emit(kind, path string, value any, base string) {
	c.w.opN++
	v, _ := json.Marshal(value)
	op := engine.Op{
		ID: fmt.Sprintf("op_%s_%d", c.id, c.w.opN), UserID: user, DeviceID: c.id,
		HLC: c.clock.Now().String(), Kind: kind, Path: path, Value: v, Base: base,
	}
	op.Tier = engine.TierOf(op)
	c.outbox = append(c.outbox, op)
	if c.online {
		c.w.sendUp(up{from: c.idx, ops: []engine.Op{op}})
	}
}

var (
	names   = []string{"Sohar", "Nizwa", "Ibri", "Sur", "Barka", "Rustaq"}
	tankers = []string{"OM-4471", "OM-5502", "OM-1180", ""}
	drivers = []string{"R. Al-Harthy", "S. Al-Busaidi", "K. Al-Amri"}
	depots  = []string{"Sohar Terminal", "Mina Al Fahal", ""}
)

func (c *client) edit() {
	r := c.w.rng
	tripID := fmt.Sprintf("T%d", r.IntN(c.w.cfg.Trips)+1)
	v := c.view()
	t := v.Trips[tripID]
	if t == nil {
		c.emit(engine.KindTripCreate, "trips/"+tripID, map[string]string{"name": "Trip " + tripID, "depot": depots[r.IntN(len(depots))]}, "")
		return
	}
	p := "trips/" + tripID
	if len(t.Conflicts) > 0 && r.IntN(2) == 0 {
		// People resolve the conflict cards they are shown.
		cf := t.Conflicts[r.IntN(len(t.Conflicts))]
		cand := cf.Candidates[r.IntN(len(cf.Candidates))]
		c.emit(engine.KindConflictResolve, p+"/conflicts", map[string]any{"field": cf.Field, "value": cand.Value}, "")
		return
	}
	switch r.IntN(10) {
	case 0:
		c.emit(engine.KindFieldSet, p+"/tanker", tankers[r.IntN(len(tankers))], "")
	case 1:
		if r.IntN(3) == 0 {
			c.emit(engine.KindFieldSet, p+"/depot", depots[r.IntN(len(depots))], "")
		} else {
			c.emit(engine.KindFieldSet, p+"/notes", fmt.Sprintf("note %d", r.IntN(100)), "")
		}
	case 2:
		// Critical fields are set once and changed rarely, as in real planning.
		if t.Str("driver") == "" || r.IntN(4) == 0 {
			c.emit(engine.KindFieldSet, p+"/driver", drivers[r.IntN(len(drivers))], baseOf(t, "driver"))
		}
	case 3:
		if t.Int("fuelQty") == 0 || r.IntN(4) == 0 {
			c.emit(engine.KindFieldSet, p+"/fuelQty", 1000*(r.IntN(40)+1), baseOf(t, "fuelQty"))
		}
	case 4:
		c.emit(engine.KindStopAdd, p+"/stops", map[string]any{"id": fmt.Sprintf("s%d", r.IntN(5)), "name": names[r.IntN(len(names))], "order": r.IntN(5)}, "")
	case 5:
		c.emit(engine.KindStopRemove, p+"/stops", map[string]any{"id": fmt.Sprintf("s%d", r.IntN(5))}, "")
	case 6, 7:
		i := engine.StepIndex(t.Step)
		to := i + 1
		switch r.IntN(8) {
		case 0:
			to = i - 1
		case 1:
			to = i + 2 // an illegal skip
		}
		if to < 0 || to >= len(engine.Steps) {
			return
		}
		c.emit(engine.KindStepSet, p+"/step", map[string]string{"from": t.Step, "to": engine.Steps[to]}, "")
	case 8:
		if len(t.Conflicts) == 0 {
			return
		}
		cf := t.Conflicts[r.IntN(len(t.Conflicts))]
		cand := cf.Candidates[r.IntN(len(cf.Candidates))]
		c.emit(engine.KindConflictResolve, p+"/conflicts", map[string]any{"field": cf.Field, "value": cand.Value}, "")
	case 9:
		c.emit(engine.KindUISet, "devices/"+c.id+"/ui", map[string]any{"tripId": tripID, "scrollY": r.IntN(900)}, "")
	}
}

func baseOf(t *engine.Trip, field string) string {
	if f := t.Fields[field]; f != nil {
		return f.HLC
	}
	return ""
}

// ---- network and server -----------------------------------------------------

func (w *world) sendUp(u up) {
	if w.chaos && w.rng.Float64() < w.cfg.DropRate {
		return
	}
	w.ups = append(w.ups, u)
	if w.chaos && w.rng.Float64() < w.cfg.DupRate {
		w.ups = append(w.ups, u)
	}
}

func (w *world) deliverUp() {
	if len(w.ups) == 0 {
		return
	}
	i := 0
	if w.chaos && w.rng.Float64() < w.cfg.ReorderRate {
		i = w.rng.IntN(len(w.ups))
	}
	u := w.ups[i]
	w.ups = append(w.ups[:i:i], w.ups[i+1:]...)
	c := w.clients[u.from]
	if !c.online {
		return // the connection this batch was travelling on is gone
	}
	role, _ := w.st.GetRole(w.ctx, user)
	results, err := w.room.Submit(w.ctx, c.id, u.ops, role)
	if err != nil {
		panic(err)
	}
	w.flushPending() // events reach devices before the submitter's ack, as on a real socket
	c.deliver(down{kind: "ack", results: results})
}

func (w *world) changeRole() {
	roles := []engine.Role{engine.RoleViewer, engine.RolePlanner, engine.RoleDispatcher, engine.RoleDispatcher, engine.RoleDispatcher, engine.RoleDispatcher}
	role := roles[w.rng.IntN(len(roles))]
	_ = w.st.SetRole(w.ctx, user, role)
	for _, c := range w.clients {
		if c.online && w.rng.Float64() > w.cfg.DropRate { // some devices miss the news
			c.role = role
		}
	}
}

// action runs a dispatch or driver notification through the real ledger,
// sometimes reusing an old key to model a retry from another device.
func (w *world) action(c *client) {
	var key string
	if len(w.keys) > 0 && w.rng.IntN(2) == 0 {
		key = w.keys[w.rng.IntN(len(w.keys))]
	} else {
		w.opN++
		key = fmt.Sprintf("k_%d", w.opN)
		w.keys = append(w.keys, key)
	}
	act := "dispatch"
	if w.rng.IntN(3) == 0 {
		act = "notify_driver"
	}
	trip := fmt.Sprintf("T%d", w.rng.IntN(w.cfg.Trips)+1)
	// Dispatchers press the button on trips that look ready on their screen.
	trips := c.view().Trips
	ids := make([]string, 0, len(trips))
	for id := range trips {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if trips[id].Step == "dispatch" && w.rng.IntN(2) == 0 {
			trip = id
			break
		}
	}
	_, _ = w.ledger.Execute(w.ctx, user, ledger.Request{Key: key, Action: act, TripID: trip, DeviceID: c.id})
	w.flushPending()
}

func (w *world) allOpIDsUpTo(seq int64) []string {
	evs, _ := w.st.EventsSince(w.ctx, user, 0, int(seq))
	ids := make([]string, len(evs))
	for i, e := range evs {
		ids[i] = e.Op.ID
	}
	return ids
}

// quiesce heals the network and lets every device catch up.
func (w *world) quiesce() error {
	w.chaos = false
	for _, c := range w.clients {
		if !c.online {
			c.goOnline()
		}
	}
	for round := 0; round < 1000; round++ {
		for len(w.ups) > 0 {
			w.deliverUp()
		}
		for _, c := range w.clients {
			for len(c.inbox) > 0 {
				c.receive()
			}
		}
		settled := len(w.ups) == 0
		seq := w.room.Seq()
		for _, c := range w.clients {
			if len(c.outbox) > 0 || c.seq != seq || len(c.inbox) > 0 {
				settled = false
			}
			c.flush()
			c.receive()
			if c.behind {
				c.rejoin()
			}
		}
		if settled {
			return nil
		}
	}
	return fmt.Errorf("did not settle")
}

func (w *world) checkInvariants() error {
	var err error
	w.room.Read(func(s *engine.State, _ int64) { err = s.Validate() })
	if err != nil {
		return fmt.Errorf("server invariant violated: %w", err)
	}
	for _, c := range w.clients {
		if err := c.view().Validate(); err != nil {
			return fmt.Errorf("device %s view invariant violated: %w", c.id, err)
		}
	}
	return nil
}

func (w *world) checkFinal() error {
	var server []byte
	w.room.Read(func(s *engine.State, seq int64) {
		server, _ = json.Marshal(s)
		w.report.ServerSeq = seq
		for _, t := range s.Trips {
			if t.Status == "dispatched" {
				w.report.Dispatched++
			}
		}
	})
	for _, c := range w.clients {
		mine, _ := json.Marshal(c.conf)
		if !bytes.Equal(mine, server) {
			return fmt.Errorf("divergence: device %s (seq %d) differs from server (seq %d)", c.id, c.seq, w.report.ServerSeq)
		}
		view, _ := json.Marshal(c.view())
		if !bytes.Equal(view, server) {
			return fmt.Errorf("divergence: device %s optimistic view differs from server", c.id)
		}
	}
	// A device that rebuilds from the log from scratch must land on the same state.
	evs, _ := w.st.EventsSince(w.ctx, user, 0, 0)
	rebuilt := engine.NewState()
	dispatches := map[string]int{}
	for _, ev := range evs {
		syncer.Replay(rebuilt, ev)
		switch ev.Result.Status {
		case engine.StatusApplied:
			w.report.Applied++
			if ev.Op.Kind == engine.KindTripDispatch {
				dispatches[ev.Op.Path]++
			}
		case engine.StatusRejected:
			w.report.Rejected++
		case engine.StatusConflict:
			w.report.Conflicts++
		}
	}
	if b, _ := json.Marshal(rebuilt); !bytes.Equal(b, server) {
		return fmt.Errorf("divergence: replaying the log from scratch does not reproduce the server state")
	}
	keys := make([]string, 0, len(w.execs))
	for k := range w.execs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w.report.Executions++
		if w.execs[k] > 1 {
			return fmt.Errorf("idempotency violated: key %s executed %d times", k, w.execs[k])
		}
	}
	for path, n := range dispatches {
		if n > 1 {
			return fmt.Errorf("%s dispatched %d times", path, n)
		}
	}
	return nil
}
