package rq5

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/report"
	"github.com/LucasLuchetta/Damocline/internal/statistics"
)

func draftFixture() Protocol {
	return Protocol{
		Mode: "arrival", Target: "http://127.0.0.1:8080", Scenario: "rq5",
		WorkloadFingerprint: "sha256:" + strings.Repeat("a", 64),
		WorkloadRevision:    "workload-v1", ApplicationRevision: "app-v1", Environment: "lab",
		Level: 4, WorkerLimit: 10, MaxRPS: 50, Observation: "10s", WindowDuration: "2s",
		RequestP95MS: 100, JourneyP95MS: 200, MaxErrorRate: 0.01,
		Campaigns: 2, RepetitionsPerCampaign: 3, MinimumGap: "1s", ResetProtocol: "Reset test state before every trial.",
	}
}

func sealedFixture(t *testing.T) Protocol {
	t.Helper()
	p, err := Seal(draftFixture(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProtocolSealRejectsChangedDesign(t *testing.T) {
	p := sealedFixture(t)
	if err := Verify(p); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Protocol){
		"repetition count": func(p *Protocol) { p.Campaigns++ },
		"latency limit":    func(p *Protocol) { p.JourneyP95MS++ },
		"gap":              func(p *Protocol) { p.MinimumGap = "2s" },
		"seal time":        func(p *Protocol) { p.SealedAt = "2026-01-02T00:00:00Z" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := p
			change(&changed)
			if Verify(changed) == nil {
				t.Fatal("changed protocol verified")
			}
		})
	}
	if _, err := Seal(p, time.Now()); err == nil {
		t.Fatal("already sealed protocol was resealed")
	}
	draft := draftFixture()
	draft.Target = "https://user:password@example.com/private"
	if _, err := Seal(draft, time.Now()); err == nil {
		t.Fatal("non-origin target accepted")
	}
}

func trialFixture(p Protocol, n int) trialEvidence {
	at, _ := time.Parse(time.RFC3339Nano, p.SealedAt)
	run := report.Result{
		SchemaVersion: report.WindowLatencyTailSchemaVersion,
		Name:          p.Scenario, Target: p.Target, Outcome: "PASS",
		StartedAt:      at.Add(time.Duration(2+12*n) * time.Second).Format(time.RFC3339Nano),
		ElapsedSeconds: 10, ObservationSeconds: 10,
		Config: report.RunConfig{Mode: p.Mode, Users: p.WorkerLimit, ArrivalRate: p.Level, MaxRPS: p.MaxRPS,
			WorkloadFingerprint: p.WorkloadFingerprint, WorkloadRevision: p.WorkloadRevision,
			ApplicationRevision: p.ApplicationRevision, Environment: p.Environment,
			Duration: p.Observation, WindowDuration: p.WindowDuration, P95LimitMS: p.RequestP95MS,
			JourneyP95LimitMS: p.JourneyP95MS, MaxErrorRate: p.MaxErrorRate},
	}
	return trialEvidence{id: fmt.Sprintf("trial-%d", n), observation: run, phases: []report.Result{run}}
}

func campaignFixture(p Protocol, offset int) campaignEvidence {
	e := campaignEvidence{design: []byte("same design"), passed: true}
	for i := 0; i < p.RepetitionsPerCampaign; i++ {
		e.trials = append(e.trials, trialFixture(p, offset+i))
	}
	return e
}

func TestAssessmentRejectsIncompatibleOrReusedCampaigns(t *testing.T) {
	p := sealedFixture(t)
	raw := [][]byte{[]byte("first"), []byte("second")}
	decode := func(p Protocol, data []byte) (campaignEvidence, error) {
		if string(data) == "first" {
			return campaignFixture(p, 0), nil
		}
		return campaignFixture(p, 3), nil
	}
	valid, err := assess(p, raw, decode)
	// The decoder fixture does not claim valid real measurement quality.
	// Passing design checks must not by itself approve a capacity claim.
	if err != nil || valid.State != "INCONCLUSIVE" || valid.Repetitions != 6 || valid.Tails == nil {
		t.Fatalf("expected six design-compatible but unqualified trials: %+v, %v", valid, err)
	}
	for name, change := range map[string]func(*campaignEvidence){
		"design mismatch": func(e *campaignEvidence) { e.design = []byte("different") },
		"failed replay":   func(e *campaignEvidence) { e.passed = false },
		"missing trial":   func(e *campaignEvidence) { e.trials = e.trials[:2] },
		"duplicate trial": func(e *campaignEvidence) { e.trials[0].id = "trial-0" },
		"overlap":         func(e *campaignEvidence) { e.trials[0].phases[0].StartedAt = trialFixture(p, 2).observation.StartedAt },
		"pre-seal":        func(e *campaignEvidence) { e.trials[0].phases[0].StartedAt = "2025-12-31T23:59:59Z" },
		"changed SLO":     func(e *campaignEvidence) { e.trials[0].observation.Config.P95LimitMS++ },
	} {
		t.Run(name, func(t *testing.T) {
			out, err := assess(p, raw, func(p Protocol, data []byte) (campaignEvidence, error) {
				e, err := decode(p, data)
				if string(data) == "second" {
					change(&e)
				}
				return e, err
			})
			if err != nil || out.State != "INCONCLUSIVE" || out.Tails != nil {
				t.Fatalf("bad evidence entered statistical calculation: %+v, %v", out, err)
			}
		})
	}
	for _, artifacts := range [][][]byte{raw[:1], {raw[0], raw[0]}} {
		out, err := assess(p, artifacts, decode)
		if err != nil || out.State != "INCONCLUSIVE" || out.Tails != nil {
			t.Fatalf("missing or duplicated artifact accepted: %+v, %v", out, err)
		}
	}
}

func TestAssessmentRejectsUnvalidatedNativeArtifacts(t *testing.T) {
	for _, mode := range []string{"arrival", "closed"} {
		draft := draftFixture()
		draft.Mode = mode
		if mode == "closed" {
			draft.WorkerLimit = draft.Level
		}
		p, err := Seal(draft, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		out, err := Assess(p, [][]byte{[]byte(`{"trials":[]}`), []byte(`{"trials":null}`)})
		if err != nil || out.State != "INCONCLUSIVE" || out.Tails != nil {
			t.Fatalf("%s malformed native evidence accepted: %+v, %v", mode, out, err)
		}
	}
}

func TestJointTailGateNeedsBothUpperBoundsBelowBudget(t *testing.T) {
	for _, n := range []int{5, 71, 72, 75} {
		blocks := make([]statistics.TailBlock, n)
		for i := range blocks {
			blocks[i].Samples = 100 + i
		}
		interval, err := statistics.IndependentRepetitionTailInterval95(blocks)
		if err != nil {
			t.Fatal(err)
		}
		tails := report.RepetitionTailAssessment{State: "CONDITIONAL_BELOW_TAIL_BUDGET", Requests: &interval, Journeys: &interval}
		if got, want := supportsTailBudget(tails), n >= 72; got != want {
			t.Fatalf("%d perfect repetitions: gate=%t, upper=%f, want %t", n, got, interval.Upper95, want)
		}
		tails.Journeys = nil
		if supportsTailBudget(tails) {
			t.Fatal("missing journey interval approved")
		}
	}
}

func TestExactDemandCannotChangeSealedLoadOrUnits(t *testing.T) {
	p := sealedFixture(t)
	if d, err := ResolveDemand(p, 0, 2, 50, 20); err != nil || d.Target != 4 || d.Mode != "arrival" {
		t.Fatalf("exact calculated demand rejected: %+v %v", d, err)
	}
	for _, args := range [][4]float64{{4, 0, 0, 0}, {0, 5, 0, 0}, {0, 0, 10, 0}, {4, 4, 0, 0}} {
		if _, err := ResolveDemand(p, int(args[0]), int(args[1]), args[2], args[3]); err == nil {
			t.Fatalf("incompatible demand accepted: %v", args)
		}
	}
	out, err := AssessForDemand(p, nil, 0, 4, 0, 0)
	if err != nil || out.CapacityState != "INSUFFICIENT_EVIDENCE" || out.Demand.Target != 4 || out.Scope.ID != p.ID {
		t.Fatalf("missing evidence must retain the exact scope without support: %+v %v", out, err)
	}
}

func TestJointCapacityDecisionRequiresObservedAndAllFourBounds(t *testing.T) {
	for _, n := range []int{436, 437} {
		blocks := make([]statistics.TailBlock, n)
		for i := range blocks {
			blocks[i].Samples = 100
		}
		interval, err := statistics.IndependentRepetitionTailInterval95(blocks)
		if err != nil {
			t.Fatal(err)
		}
		tails := report.RepetitionTailAssessment{State: "CONDITIONAL_BELOW_TAIL_BUDGET", Requests: &interval, Journeys: &interval}
		bounds, err := objectiveBounds(objectiveFixture(n, 0), 0.01)
		if err != nil {
			t.Fatal(err)
		}
		for _, observed := range []string{"", "OBSERVED_EXACT_TARGET_PASS"} {
			out := Assessment{State: "INCONCLUSIVE", CapacityState: "INSUFFICIENT_EVIDENCE", ObservedState: observed}
			applyJointDecision(&out, tails, bounds)
			want := n == 437 && observed != ""
			if (out.CapacityState == "CONDITIONAL_STATISTICAL_SUPPORT") != want || (out.State == "CONDITIONAL_STATISTICAL_SUPPORT") != want {
				t.Fatalf("n=%d observed=%q: %+v", n, observed, out)
			}
		}
	}
}

func TestUnresolvedTransportBlocksQualification(t *testing.T) {
	for _, d := range []report.HTTPDiagnostics{
		{NetworkTimeouts: 1},
		{DNSFailures: 1},
		{ConnectionFailures: 1},
		{TLSFailures: 1},
		{TransportFailures: 1},
	} {
		if !hasUnresolvedTransport(report.Result{Metrics: report.MetricSet{HTTP: d}}) {
			t.Fatalf("ambiguous transport accepted: %+v", d)
		}
	}
	run := report.Result{Steps: []report.StepResult{{HTTPTrace: report.HTTPTrace{TransportRetryCount: 1}}}}
	if !hasUnresolvedTransport(run) || hasUnresolvedTransport(report.Result{}) {
		t.Fatal("transparent retry must block; absence of transport events must not")
	}
}
