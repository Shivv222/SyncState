package metrics

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestPercentile(t *testing.T) {
	xs := []float64{}
	for i := 1; i <= 100; i++ {
		xs = append(xs, float64(i))
	}
	if p := Percentile(xs, 95); p != 95 {
		t.Fatalf("p95=%v", p)
	}
	if p := Percentile(nil, 95); p != 0 {
		t.Fatalf("empty p95=%v", p)
	}
}

func TestWindowDrains(t *testing.T) {
	w := NewWindow()
	w.Observe("a", 1)
	w.Observe("a", 2)
	if got := w.Drain()["a"]; len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	if len(w.Drain()) != 0 {
		t.Fatal("not drained")
	}
}

func TestWriteEMF(t *testing.T) {
	var buf bytes.Buffer
	err := WriteEMF(&buf, "StateSync", map[string]string{"Service": "statesync"},
		[]Datum{{"SyncLatencyP95", 12.5, "Milliseconds"}}, time.UnixMilli(1000))
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["SyncLatencyP95"] != 12.5 || rec["Service"] != "statesync" {
		t.Fatalf("record: %v", rec)
	}
	aws := rec["_aws"].(map[string]any)
	cwm := aws["CloudWatchMetrics"].([]any)[0].(map[string]any)
	if cwm["Namespace"] != "StateSync" {
		t.Fatalf("namespace: %v", cwm)
	}
}
