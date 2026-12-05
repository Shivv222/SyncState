// Package metrics collects timing samples and publishes them to CloudWatch
// using the Embedded Metric Format: one JSON log line per minute, which
// CloudWatch Logs turns into metrics. No AWS SDK or credentials needed.
package metrics

import (
	"encoding/json"
	"io"
	"math"
	"sort"
	"sync"
	"time"
)

// Window keeps the samples observed since the last Drain.
type Window struct {
	mu      sync.Mutex
	samples map[string][]float64
}

func NewWindow() *Window { return &Window{samples: map[string][]float64{}} }

const maxSamples = 10_000 // per metric per window; older samples are dropped

func (w *Window) Observe(name string, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.samples[name]
	if len(s) >= maxSamples {
		s = s[1:]
	}
	w.samples[name] = append(s, v)
}

func (w *Window) Drain() map[string][]float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.samples
	w.samples = map[string][]float64{}
	return out
}

// Percentile of sorted-or-not samples (nearest rank). Returns 0 for none.
func Percentile(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	return s[i]
}

// Datum is one published value.
type Datum struct {
	Name  string
	Value float64
	Unit  string // Milliseconds, Count, Percent, None
}

// WriteEMF writes one Embedded Metric Format record.
func WriteEMF(w io.Writer, namespace string, dims map[string]string, data []Datum, at time.Time) error {
	if len(data) == 0 {
		return nil
	}
	dimNames := make([]string, 0, len(dims))
	for k := range dims {
		dimNames = append(dimNames, k)
	}
	sort.Strings(dimNames)
	defs := make([]map[string]string, 0, len(data))
	rec := map[string]any{}
	for k, v := range dims {
		rec[k] = v
	}
	for _, d := range data {
		defs = append(defs, map[string]string{"Name": d.Name, "Unit": d.Unit})
		rec[d.Name] = d.Value
	}
	rec["_aws"] = map[string]any{
		"Timestamp": at.UnixMilli(),
		"CloudWatchMetrics": []map[string]any{{
			"Namespace":  namespace,
			"Dimensions": [][]string{dimNames},
			"Metrics":    defs,
		}},
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}
