package crosscheck

import (
	"strings"
	"testing"

	"github.com/LucasLuchetta/Damocline/internal/report"
)

func TestCrosscheckExtractedPathPlaceholder(t *testing.T) {
	run := runReport(4, 0, 25)
	run.Steps[0].Path = "/drafts/{{draft_id}}"
	p, err := ParseLog(strings.NewReader(nginxLines(runStart, 4, 200, "/drafts/draft-1", 0.01)), FormatNginx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Compare(run, p, FormatNginx, DefaultOptions())
	if err != nil || r.Overall != Match {
		t.Fatalf("extracted path should reconcile: %v\n%s", err, Markdown(r))
	}
}

func TestCrosscheckOverlappingRoutesAreNotAssessable(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		run := runReport(1, 0, 25)
		run.Steps[0].Path = "/drafts/{{draft_id}}"
		literal := run.Steps[0]
		literal.Name = "current"
		literal.Path = "/drafts/current"
		run.Steps = append(run.Steps, literal)
		if reverse {
			run.Steps[0], run.Steps[1] = run.Steps[1], run.Steps[0]
		}
		p, err := ParseLog(strings.NewReader(nginxLines(runStart, 2, 200, "/drafts/current", 0.01)), FormatNginx)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Compare(run, p, FormatNginx, DefaultOptions())
		if err != nil || r.Overall != NotAssessable || r.UnattributedInWin != 2 || r.ClockSkew.Suspected {
			t.Fatalf("ambiguous route evidence must not produce a match or false skew: %v\n%s", err, Markdown(r))
		}
		for _, step := range r.Steps {
			if step.Entries != 0 {
				t.Fatal("ambiguous evidence was attributed to a route")
			}
			for _, check := range step.Checks {
				if check.Verdict != NotAssessable {
					t.Fatalf("ambiguous metric was assessed: %+v", check)
				}
			}
		}
	}
}

func TestCrosscheckIndependentMismatchSurvivesAmbiguousRoute(t *testing.T) {
	run := runReport(1, 0, 25)
	run.Steps[0].Path = "/drafts/{{draft_id}}"
	literal := run.Steps[0]
	literal.Name = "current"
	literal.Path = "/drafts/current"
	independent := report.StepResult{Name: "health", Method: "GET", Path: "/health", Metrics: runReport(1, 0, 25).Steps[0].Metrics}
	run.Steps = append(run.Steps, literal, independent)
	log := nginxLines(runStart, 2, 200, "/drafts/current", 0.01) + nginxLines(runStart, 1, 503, "/health", 0.01)
	p, err := ParseLog(strings.NewReader(log), FormatNginx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Compare(run, p, FormatNginx, DefaultOptions())
	if err != nil || r.Overall != Mismatch {
		t.Fatalf("an independently attributable contradiction must remain visible: %v\n%s", err, Markdown(r))
	}
}

func TestCrosscheckLatencyDoesNotAssignCause(t *testing.T) {
	p, err := ParseLog(strings.NewReader(nginxLines(runStart, 4, 200, "/", 0.01)), FormatNginx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Compare(runReport(4, 0, 25), p, FormatNginx, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	check := find(t, r, "p95_ms")
	if check.Verdict != Match || !strings.Contains(check.Explanation, "cannot identify the cause") {
		t.Fatalf("latency comparison must not assign a root cause: %+v", check)
	}
}
