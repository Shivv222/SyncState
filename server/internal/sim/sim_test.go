package sim

import (
	"os"
	"strconv"
	"testing"
)

// TestConvergence runs randomized multi-device scenarios. Set SIM_RUNS for
// a longer soak, e.g. SIM_RUNS=10000 go test ./internal/sim.
func TestConvergence(t *testing.T) {
	runs := 300
	if v, err := strconv.Atoi(os.Getenv("SIM_RUNS")); err == nil && v > 0 {
		runs = v
	}
	cfg := DefaultConfig()
	var total Report
	for seed := uint64(1); seed <= uint64(runs); seed++ {
		rep, err := Run(seed, cfg)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		total.Applied += rep.Applied
		total.Rejected += rep.Rejected
		total.Conflicts += rep.Conflicts
		total.Dispatched += rep.Dispatched
		total.SetAside += rep.SetAside
	}
	t.Logf("%d runs, 0 divergences · ops applied=%d rejected=%d conflicts=%d · trips dispatched=%d",
		runs, total.Applied, total.Rejected, total.Conflicts, total.Dispatched)
}

func TestRunIsDeterministic(t *testing.T) {
	a, errA := Run(42, DefaultConfig())
	b, errB := Run(42, DefaultConfig())
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	if a != b {
		t.Fatalf("same seed, different outcome:\n%+v\n%+v", a, b)
	}
}
