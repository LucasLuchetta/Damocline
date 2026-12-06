package rq5

import (
	"math"
	"testing"

	"github.com/LucasLuchetta/Damocline/internal/report"
)

func objectiveFixture(n int, errors int) []report.Result {
	runs := make([]report.Result, n)
	for i := range runs {
		count := 100 + i%10
		m := report.MetricSet{Total: count, Success: count - errors, Failures: errors}
		tail := report.LatencyTail{ThresholdMS: 100, Samples: count, Failures: errors}
		runs[i] = report.Result{
			SchemaVersion: report.WindowLatencyTailSchemaVersion,
			Config:        report.RunConfig{P95LimitMS: 100},
			Metrics:       m,
			Journeys:      m,
			Windows: []report.WindowResult{{
				Metrics: m, Journeys: m,
				LatencyTail: &report.WindowLatencyTail{Requests: tail, Journeys: tail},
			}},
		}
	}
	return runs
}

func TestJointObjectiveGateRequiresErrorBudgetEvidence(t *testing.T) {
	for _, tc := range []struct {
		n      int
		budget float64
		want   bool
	}{
		{5, 0.05, false},
		{85, 0.05, false},
		{86, 0.05, true},
		{100, 0.01, false},
		{436, 0.01, false},
		{437, 0.01, true},
		{500, 0, false},
	} {
		bounds, err := objectiveBounds(objectiveFixture(tc.n, 0), tc.budget)
		if err != nil || len(bounds) != 4 || supportsAllObjectives(bounds) != tc.want {
			t.Fatalf("n=%d budget=%g want=%t bounds=%+v err=%v", tc.n, tc.budget, tc.want, bounds, err)
		}
		expected := -math.Expm1(math.Log(objectiveAlpha) / float64(tc.n))
		for _, b := range bounds {
			if math.Abs(b.Upper-expected) > 1e-12 || b.Fraction != 0 {
				t.Fatalf("zero-event bound differs from exact endpoint: %+v expected=%g", b, expected)
			}
		}
	}
}

func TestJointObjectiveGateUsesEqualWeightAndRejectsMissingEvidence(t *testing.T) {
	runs := objectiveFixture(500, 1)
	bounds, err := objectiveBounds(runs, 0.01)
	if err != nil || supportsAllObjectives(bounds) {
		t.Fatalf("nonzero error fractions must block the declared budget: %+v %v", bounds, err)
	}
	var expected float64
	for _, run := range runs {
		expected += 1 / float64(run.Metrics.Total)
	}
	expected /= float64(len(runs))
	if len(bounds) != 4 || math.Abs(bounds[2].Fraction-expected) > 1e-12 || bounds[0].Fraction != 0 {
		t.Fatalf("error and latency fractions conflated or weighted by request count: %+v", bounds)
	}
	runs[0].Windows[0].LatencyTail = nil
	if _, err := objectiveBounds(runs, 0.01); err == nil {
		t.Fatal("missing tail evidence accepted")
	}
	runs = objectiveFixture(100, 0)
	runs[0].Windows[0].LatencyTail.Requests.Failures++
	if _, err := objectiveBounds(runs, 0.05); err == nil {
		t.Fatal("contradictory failure counter accepted")
	}
	bounds, err = objectiveBounds(objectiveFixture(100, 0), 0.05)
	if err != nil || !supportsAllObjectives(bounds) {
		t.Fatalf("valid joint bounds rejected: %+v %v", bounds, err)
	}
	if supportsAllObjectives(bounds[:3]) {
		t.Fatal("missing fourth objective accepted")
	}
	bounds[3].Upper = bounds[3].Budget
	if supportsAllObjectives(bounds) {
		t.Fatal("equality with objective budget accepted")
	}
}
