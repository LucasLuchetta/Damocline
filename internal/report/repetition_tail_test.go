package report

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/generatorhealth"
)

func repetitionTailFixture() []Result {
	runs := make([]Result, 5)
	for i := range runs {
		count := 100 + i
		metrics := MetricSet{Total: count, Success: count}
		tail := LatencyTail{ThresholdMS: 100, Samples: count}
		runs[i] = Result{
			SchemaVersion: WindowLatencyTailSchemaVersion,
			Target:        "http://127.0.0.1:18088", Outcome: "PASS",
			StartedAt:      time.Date(2026, 1, 1, 0, 0, 2*i, 0, time.UTC).Format(time.RFC3339Nano),
			ElapsedSeconds: 1, ObservationSeconds: 1,
			Config:  RunConfig{WorkloadFingerprint: "fixture", Duration: "1s", WindowDuration: "1s", P95LimitMS: 100},
			Metrics: metrics, Journeys: metrics, Quality: &Quality{State: QualityValid},
			Generator:         &generatorhealth.Summary{CPUCapacityKnown: true, CPUCapacityCores: 2, CPUCapacitySource: "fixture", GOMAXPROCS: 2, LogicalCPUs: 2},
			IterationsStarted: int64(count), IterationsCompleted: int64(count),
			Windows: []WindowResult{{StartSeconds: 0, EndSeconds: 1, Metrics: metrics, Journeys: metrics,
				LatencyTail: &WindowLatencyTail{Requests: tail, Journeys: tail}}},
		}
	}
	return runs
}

func TestRepetitionTailsUseWholeObservationPhases(t *testing.T) {
	runs := repetitionTailFixture()
	valid := func(Result) *Quality { return &Quality{State: QualityValid} }
	got := assessRepetitionTails(runs, 5, valid)
	if got.State != "INCONCLUSIVE" || got.Requests == nil || got.Journeys == nil ||
		got.Requests.Blocks != 5 || got.Journeys.Blocks != 5 || got.Requests.Fraction != 0 || got.Journeys.Upper95 <= 0.05 {
		t.Fatalf("five perfect repetitions cannot establish a 5%% budget: %+v", got)
	}
	for name, change := range map[string]func([]Result){
		"missing tail":     func(r []Result) { r[2].Windows[0].LatencyTail = nil },
		"missing window":   func(r []Result) { r[2].Windows = nil },
		"dropped work":     func(r []Result) { r[2].ArrivalsDropped = 1 },
		"limited evidence": func(r []Result) { r[2].Quality.State = QualityLimited },
		"target mismatch":  func(r []Result) { r[2].Target = "http://127.0.0.1:18089" },
		"overlap":          func(r []Result) { r[2].StartedAt = r[1].StartedAt },
		"CPU entitlement":  func(r []Result) { r[2].Generator.CPUCapacityCores = 1 },
		"missing CPU":      func(r []Result) { r[2].Generator = nil },
		"CPU source":       func(r []Result) { r[2].Generator.CPUCapacitySource = "other" },
		"tampered count":   func(r []Result) { r[2].Windows[0].LatencyTail.Journeys.Samples++ },
	} {
		t.Run(name, func(t *testing.T) {
			runs := repetitionTailFixture()
			change(runs)
			if out := assessRepetitionTails(runs, 5, valid); out.State != "INCONCLUSIVE" || out.Requests != nil || out.Journeys != nil {
				t.Fatalf("inadmissible repetition entered the interval: %+v", out)
			}
		})
	}
	if out := assessRepetitionTails(runs[:4], 5, valid); out.Requests != nil || out.State != "INCONCLUSIVE" {
		t.Fatalf("missing repetition accepted: %+v", out)
	}
}

func TestWindowTailPresenceRejectsOmittedZero(t *testing.T) {
	good := LatencyTail{ThresholdMS: 100, Samples: 1}
	for _, missing := range []string{"threshold_ms", "samples", "exceedances", "failures", "cancelled"} {
		raw, err := json.Marshal(good)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		delete(fields, missing)
		tail, err := json.Marshal(map[string]any{"requests": fields, "journeys": good})
		if err != nil {
			t.Fatal(err)
		}
		if err := validateWindowTailFields(tail, WindowLatencyTailSchemaVersion, "tail"); err == nil {
			t.Fatalf("missing %s accepted as measured zero", missing)
		}
	}
}
