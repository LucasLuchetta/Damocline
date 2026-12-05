package report

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestObserveLatencyTailUsesRawDurationsAndSeparatesCancellation(t *testing.T) {
	m := NewMetricSet()
	m.Record(10*time.Millisecond, true, false, "")
	m.Record(10*time.Millisecond+time.Nanosecond, false, false, "timeout")
	m.Record(9*time.Millisecond, true, false, "")
	m.Record(100*time.Millisecond, false, true, "cancelled")
	got, ok := m.ObserveLatencyTail(10)
	want := LatencyTail{ThresholdMS: 10, Samples: 3, Exceedances: 1, Failures: 1, Cancelled: 1}
	if !ok || got != want {
		t.Fatalf("got %+v (%v), want %+v", got, ok, want)
	}
	snapshot := m.Snapshot()
	if _, ok := snapshot.ObserveLatencyTail(10); ok {
		t.Fatal("a snapshot must not invent counts from rounded percentiles")
	}
	for _, invalid := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, ok := m.ObserveLatencyTail(invalid); ok {
			t.Fatalf("invalid threshold accepted: %v", invalid)
		}
	}
}

func TestWindowLatencyTailSchemaAndAccounting(t *testing.T) {
	m := NewMetricSet()
	m.Record(11*time.Millisecond, true, false, "")
	requests, _ := m.ObserveLatencyTail(10)
	journeys, _ := m.ObserveLatencyTail(20)
	r := Result{SchemaVersion: WindowLatencyTailSchemaVersion, Config: RunConfig{P95LimitMS: 10, JourneyP95LimitMS: 20}}
	w := WindowResult{Metrics: m.Snapshot(), Journeys: m.Snapshot(), LatencyTail: &WindowLatencyTail{Requests: requests, Journeys: journeys}}
	r.Windows = []WindowResult{w, w}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Result
	if err := json.Unmarshal(data, &decoded); err != nil || !ValidWindowLatencyTails(decoded) {
		t.Fatalf("valid round-trip evidence rejected: %v", err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Result)
	}{
		{"old schema", func(r *Result) { r.SchemaVersion-- }},
		{"missing window", func(r *Result) { r.Windows[0].LatencyTail = nil }},
		{"wrong threshold", func(r *Result) { r.Windows[0].LatencyTail.Journeys.ThresholdMS = 10 }},
		{"wrong count", func(r *Result) { r.Windows[0].LatencyTail.Requests.Samples++ }},
		{"excess exceedances", func(r *Result) { r.Windows[0].LatencyTail.Requests.Exceedances = 2 }},
		{"negative exceedances", func(r *Result) { r.Windows[0].LatencyTail.Requests.Exceedances = -1 }},
		{"wrong failures", func(r *Result) { r.Windows[0].LatencyTail.Requests.Failures++ }},
		{"wrong cancellations", func(r *Result) { r.Windows[0].LatencyTail.Journeys.Cancelled++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var copy Result
			if err := json.Unmarshal(data, &copy); err != nil {
				t.Fatal(err)
			}
			tc.mutate(&copy)
			if ValidWindowLatencyTails(copy) {
				t.Fatal("inconsistent evidence accepted")
			}
		})
	}
	r.SchemaVersion--
	for i := range r.Windows {
		r.Windows[i].LatencyTail = nil
	}
	if !ValidWindowLatencyTails(r) {
		t.Fatal("historical reports without optional evidence must remain readable")
	}
}
