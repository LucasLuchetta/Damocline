package capacitygoal

import (
	"strings"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/explorer"
	"github.com/LucasLuchetta/Damocline/internal/generatorhealth"
	"github.com/LucasLuchetta/Damocline/internal/report"
)

func closedReplayFixture() explorer.Result {
	metrics := report.MetricSet{Total: 25, Success: 25, P95MS: 50}
	run := report.Result{
		SchemaVersion:      report.CurrentSchemaVersion,
		Name:               "closed-reference",
		Target:             "http://127.0.0.1:18080",
		Outcome:            "PASS",
		StartedAt:          "2026-01-01T00:00:00Z",
		ElapsedSeconds:     30,
		ObservationSeconds: 30,
		Config: report.RunConfig{Mode: "closed", Users: 20, Duration: "30s", WorkloadFingerprint: "fixture",
			MaxRPS: 100, P95LimitMS: 100, MaxErrorRate: 0.01, MinSamplesPerStep: 1},
		Metrics: metrics, Journeys: metrics, Steps: []report.StepResult{{Name: "read", Metrics: metrics}},
		Quality:           &report.Quality{State: report.QualityValid},
		IterationsStarted: 25, IterationsCompleted: 25,
		Generator: &generatorhealth.Summary{Samples: 4, GoCPUValid: true, GoCPUUtilizationRatio: 0.17,
			ProcessSamples: 4, ProcessCPUSamples: 3, ProcessCPUValid: true, PeakProcessRSSBytes: 1024},
		GeneratorIdentity: report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.26.0",
			RunnerIdentityMethod: "git_commit", RunnerIdentity: strings.Repeat("a", 40)},
	}
	second := run
	second.StartedAt = "2026-01-01T00:00:31Z"
	return explorer.Result{
		SchemaVersion: 1, Scenario: run.Name, Target: run.Target, StageDuration: "30s",
		MinUsers: 1, MaxUsers: 50, Repeats: 2,
		Probes: []explorer.Probe{{Users: 20, Status: "PASS", Runs: []report.Result{run, second}}},
	}
}

func TestClosedGoalReplayRejectsIncompatibleTrials(t *testing.T) {
	ex := closedReplayFixture()
	if issue := closedProbeDesignIssue(ex, ex.Probes[0], 30*time.Second); issue != "" {
		t.Fatalf("compatible design rejected: %s", issue)
	}
	for name, mutate := range map[string]func(*report.Result){
		"duplicate timestamp": func(r *report.Result) { r.StartedAt = "2026-01-01T00:00:00Z" },
		"overlap":             func(r *report.Result) { r.StartedAt = "2026-01-01T00:00:29Z" },
		"changed SLO":         func(r *report.Result) { r.Config.P95LimitMS++ },
		"changed target":      func(r *report.Result) { r.Target = "http://127.0.0.1:18081" },
		"changed generator":   func(r *report.Result) { r.GeneratorIdentity.OS = "windows" },
		"short observation":   func(r *report.Result) { r.ObservationSeconds-- },
		"missing fingerprint": func(r *report.Result) { r.Config.WorkloadFingerprint = "" },
		"legacy schema":       func(r *report.Result) { r.SchemaVersion = 3 },
	} {
		t.Run(name, func(t *testing.T) {
			ex := closedReplayFixture()
			mutate(&ex.Probes[0].Runs[1])
			if issue := closedProbeDesignIssue(ex, ex.Probes[0], 30*time.Second); issue == "" {
				t.Fatal("incompatible design accepted")
			}
			a, err := Evaluate(ex, Goal{PeakUsers: 20})
			if err != nil || a.State != "INSUFFICIENT_EVIDENCE" {
				t.Fatalf("incompatible design supported demand: %+v, %v", a, err)
			}
		})
	}
}

func TestClosedGoalReplayChecksQualityAndObjectiveEvidence(t *testing.T) {
	// Inject only the quality result to exercise decision gates independently
	// of the much larger calibration/reference fixture. Production always
	// uses report.AssessQuality; this is not a calibrated native report.
	valid := func(report.Result) *report.Quality { return &report.Quality{State: report.QualityValid} }
	run := closedReplayFixture().Probes[0].Runs[0]
	if issue := closedGoalRunIssue(run, "PASS", valid); issue != "" {
		t.Fatalf("valid decision inputs rejected: %s", issue)
	}
	for name, mutate := range map[string]func(*report.Result){
		"missing quality": func(r *report.Result) { r.Quality = nil },
		"limited quality": func(r *report.Result) { r.Quality = &report.Quality{State: report.QualityLimited} },
		"missing steps":   func(r *report.Result) { r.Steps = nil },
		"missing samples": func(r *report.Result) { r.Journeys = report.MetricSet{} },
		"breached SLO":    func(r *report.Result) { r.Metrics.P95MS = 200 },
		"no latency SLO":  func(r *report.Result) { r.Config.P95LimitMS = 0 },
		"cancelled work":  func(r *report.Result) { r.Journeys.Cancelled = 1 },
		"no generator":    func(r *report.Result) { r.Generator = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := closedReplayFixture().Probes[0].Runs[0]
			mutate(&r)
			if issue := closedGoalRunIssue(r, "PASS", valid); issue == "" {
				t.Fatal("inadequate evidence accepted")
			}
		})
	}
	if issue := closedGoalRunIssue(run, "PASS", report.AssessQuality); issue == "" {
		t.Fatal("a synthetic stored VALID label bypassed real quality replay")
	}
	run.Outcome = "FAIL"
	if issue := closedGoalRunIssue(run, "FAIL", valid); issue == "" {
		t.Fatal("FAIL label without an objective breach accepted")
	}
	run.Metrics.P95MS = 200
	if issue := closedGoalRunIssue(run, "FAIL", valid); issue != "" {
		t.Fatalf("valid failure evidence rejected: %s", issue)
	}
}

func TestClosedGoalReplayRequiresExactRepeatCount(t *testing.T) {
	ex := closedReplayFixture()
	ex.Probes[0].Runs = append(ex.Probes[0].Runs, ex.Probes[0].Runs[0])
	a, err := Evaluate(ex, Goal{PeakUsers: 20})
	if err != nil || a.State != "INSUFFICIENT_EVIDENCE" || !strings.Contains(strings.Join(a.Findings, " "), "repetition schedule") {
		t.Fatalf("extra repeated evidence was accepted: %+v, %v", a, err)
	}
}
