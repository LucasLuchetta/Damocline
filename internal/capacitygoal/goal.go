// Package capacitygoal compares a business target against observed explorer
// trials. It does NOT certify sustainable server or human-user capacity.
package capacitygoal

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/explorer"
	"github.com/LucasLuchetta/Damocline/internal/report"
)

// Goal expresses the demand to test, measured in synthetic actors executing
// the same defined closed-loop business journey (not registered/logged-in people).
type Goal struct {
	PeakUsers      int     `json:"peak_users"`
	GrowthPercent  float64 `json:"growth_percent"`
	ReservePercent float64 `json:"reserve_percent"`
}

// Assessment deliberately separates planned demand from observations.
type Assessment struct {
	TargetUsers               int
	PeakUsers                 int
	GrowthPercent             float64
	ReservePercent            float64
	State                     string
	ObservedPassingUsers      *int
	FirstObservedFailingUsers *int
	MatchedProbeUsers         *int
	MatchedTrials             int
	Findings                  []string
	Next                      []string
}

func (g Goal) required() (int, error) {
	if g.PeakUsers < 1 || g.PeakUsers > 1000000 {
		return 0, errors.New("peak-users must be between 1 and 1000000")
	}
	for _, p := range []float64{g.GrowthPercent, g.ReservePercent} {
		if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1000 {
			return 0, errors.New("growth-percent and reserve-percent must be finite values from 0 to 1000")
		}
	}
	// Percentages represent successive multipliers: planned peak after growth,
	// then a reserve on that projected peak. This is NOT measured capacity.
	value := math.Ceil(float64(g.PeakUsers) * (1 + g.GrowthPercent/100) * (1 + g.ReservePercent/100))
	if math.IsInf(value, 0) || value > float64(int(^uint(0)>>1)) {
		return 0, errors.New("calculated target overflows integer bounds")
	}
	return int(value), nil
}

func EvaluatedUsers(g Goal) (int, error) { return g.required() }

// Evaluate is deliberately conservative: a historical synthetic passing level
// does not establish long-term sustainability or equivalence to human users.
func Evaluate(ex explorer.Result, g Goal) (Assessment, error) {
	target, err := g.required()
	if err != nil {
		return Assessment{}, err
	}
	if ex.SchemaVersion < 1 || ex.SchemaVersion > explorer.CurrentSchemaVersion || ex.Scenario == "" || ex.MaxUsers < ex.MinUsers || ex.MinUsers < 1 || ex.MaxUsers < 1 ||
		ex.Repeats < 2 || ex.Repeats > 4 || len(ex.Probes) == 0 {
		return Assessment{}, errors.New("invalid or empty capacity exploration: expected repeated schema-v1 to schema-v3 probes")
	}
	if err := explorer.ValidateEnvelope(ex); err != nil {
		return Assessment{}, err
	}
	stage, err := time.ParseDuration(ex.StageDuration)
	if err != nil || stage < 10*time.Second || stage > 3*time.Minute {
		return Assessment{}, errors.New("missing or invalid stage duration")
	}
	a := Assessment{
		PeakUsers: g.PeakUsers, GrowthPercent: g.GrowthPercent, ReservePercent: g.ReservePercent,
		TargetUsers: target, State: "INSUFFICIENT_EVIDENCE",
		ObservedPassingUsers:      ex.HighestPassingUsers,
		FirstObservedFailingUsers: ex.FirstFailingUsers,
		Findings: []string{
			"Goal represents synthetic closed-loop workload-equivalent active actors, not distinct humans or logged-in sessions.",
			"Capacity exploration currently uses short stages; passing trials do not establish sustained production capacity.",
			"No infrastructure upgrade is justified by these HTTP observations alone.",
		},
		Next: []string{"Test the exact target workload with representative, independently verified sessions and safety limits.",
			"Repeat a sustained campaign with generator, application, database and host telemetry before confirming capacity.",
		},
	}
	if note := report.AggregateEnvelopeNote(ex.LoadEnvelope); note != "" {
		a.Findings = append(a.Findings, note)
	}
	if target > ex.MaxUsers {
		a.State = "OUTSIDE_TESTED_CEILING"
		a.Findings = append(a.Findings, fmt.Sprintf("Required load %d exceeds the exploration ceiling of %d VUs. No conclusion about meeting that demand is possible.", target, ex.MaxUsers))
		return a, nil
	}
	var matched *explorer.Probe
	seenLevels := make(map[int]bool, len(ex.Probes))
	for idx := range ex.Probes {
		p := &ex.Probes[idx]
		if p.Users < ex.MinUsers || p.Users > ex.MaxUsers || seenLevels[p.Users] {
			return Assessment{}, errors.New("capacity report contains a duplicate probe or one outside its declared bounds")
		}
		seenLevels[p.Users] = true
		if p.Users == target {
			if matched != nil {
				return Assessment{}, errors.New("duplicate target probe is ambiguous")
			}
			matched = p
		}
	}
	if matched == nil {
		a.State = "TARGET_NOT_DIRECTLY_TESTED"
		a.Findings = append(a.Findings, fmt.Sprintf("No recorded trial exercised the exact required %d VUs. A nearby passing or failing level is not a direct validation.", target))
		return a, nil
	}
	a.MatchedProbeUsers = &matched.Users
	a.MatchedTrials = len(matched.Runs)
	if matched.Status == "ABORTED" || matched.Status == "INCONCLUSIVE" {
		a.Findings = append(a.Findings, "Target-stage results were interrupted or declared inconclusive.")
		return a, nil
	}
	if len(matched.Runs) == 0 {
		a.Findings = append(a.Findings, "Target-stage result contains no run observations.")
		return a, nil
	}
	if matched.Status != "PASS" && matched.Status != "FAIL" {
		a.Findings = append(a.Findings, "The exact target has no supported terminal probe label.")
		return a, nil
	}
	if len(matched.Runs) > ex.Repeats || matched.Status == "PASS" && len(matched.Runs) != ex.Repeats {
		a.Findings = append(a.Findings, "The exact target run count does not match its declared repetition schedule.")
		return a, nil
	}
	if issue := closedProbeDesignIssue(ex, *matched, stage); issue != "" {
		a.Findings = append(a.Findings, issue)
		return a, nil
	}
	for index, r := range matched.Runs {
		expected := "PASS"
		if matched.Status == "FAIL" && index == len(matched.Runs)-1 {
			expected = "FAIL"
		}
		if issue := closedGoalRunIssue(r, expected, report.AssessQuality); issue != "" {
			a.Findings = append(a.Findings, issue)
			return a, nil
		}
	}
	if matched.Status == "FAIL" {
		a.State = "SLO_MISSED_AT_TESTED_TARGET"
		a.Findings = append(a.Findings, fmt.Sprintf("At %d synthetic VUs, a recorded trial missed configured objectives. This does not identify a hardware bottleneck.", target))
		a.Next = append([]string{"Investigate failed steps, error reasons, and resource telemetry before changing infrastructure."}, a.Next...)
		return a, nil
	}
	a.State = "SHORT_TRIAL_TARGET_PASSED"
	a.Findings = append(a.Findings, fmt.Sprintf("%d short synthetic trials at the exact %d-VU target passed their configured criteria. Sustained capacity and the real-user workload equivalence remain unverified.", len(matched.Runs), target))
	if !matched.Runs[0].Config.SeparateSessions {
		a.Findings = append(a.Findings, "Independent authenticated identities were not verified; VUs must not be advertised as distinct people.")
	}
	return a, nil
}

// closedProbeDesignIssue checks the exact native runs rather than the saved
// explorer summary. Historical artifacts remain readable, but absent native
// evidence cannot support a positive or application-failure conclusion.
func closedProbeDesignIssue(ex explorer.Result, probe explorer.Probe, stage time.Duration) string {
	if len(probe.Runs) == 0 {
		return "The exact target has no native trial evidence."
	}
	if ex.Target == "" {
		return "The exploration lacks a declared target identity; sustained capacity and even the short-trial claim remain unverified."
	}
	first := probe.Runs[0]
	var previousEnd time.Time
	for _, run := range probe.Runs {
		if !assessableRunSchema(run.SchemaVersion) {
			return "The exact target lacks a supported native report schema; historical labels are descriptive only."
		}
		duration, err := time.ParseDuration(run.Config.Duration)
		if err != nil || duration != stage || math.IsNaN(run.ObservationSeconds) || math.Abs(run.ObservationSeconds-stage.Seconds()) > 0.001 ||
			run.Config.Mode != "closed" || run.Config.Users != probe.Users ||
			run.Name != ex.Scenario || run.Target != ex.Target || run.Config.WorkloadFingerprint == "" ||
			!reflect.DeepEqual(run.Config, first.Config) || run.GeneratorIdentity != first.GeneratorIdentity {
			return "The exact target trials do not share the declared workload, generator, target and full observation design."
		}
		start, err := time.Parse(time.RFC3339Nano, run.StartedAt)
		if err != nil || run.ElapsedSeconds < run.ObservationSeconds || math.IsNaN(run.ElapsedSeconds) ||
			math.IsInf(run.ElapsedSeconds, 0) || run.ElapsedSeconds > 24*60*60 ||
			(!previousEnd.IsZero() && start.Before(previousEnd.Add(-time.Millisecond))) {
			return "The exact target lacks distinct, chronological and non-overlapping trial timestamps."
		}
		previousEnd = start.Add(time.Duration(run.ElapsedSeconds * float64(time.Second)))
	}
	return ""
}

func closedGoalRunIssue(run report.Result, expected string, assess func(report.Result) *report.Quality) string {
	q := assess(run)
	if run.Quality == nil || run.Quality.State != report.QualityValid || q == nil || q.State != report.QualityValid {
		return "The exact target lacks valid recorded and recomputed measurement quality; it cannot establish an application outcome."
	}
	if issue := report.GeneratorCapacityIssue(run); issue != "" {
		return issue
	}
	if issue := savedRunCoverageIssue(run); issue != "" {
		return issue
	}
	if run.Config.P95LimitMS <= 0 || math.IsNaN(run.Config.P95LimitMS) || math.IsInf(run.Config.P95LimitMS, 0) ||
		run.Config.JourneyLatencyLimitMS() <= 0 || math.IsNaN(run.Config.JourneyLatencyLimitMS()) || math.IsInf(run.Config.JourneyLatencyLimitMS(), 0) ||
		run.Config.MaxErrorRate < 0 || run.Config.MaxErrorRate >= 1 || math.IsNaN(run.Config.MaxErrorRate) || math.IsInf(run.Config.MaxErrorRate, 0) {
		return "The exact target lacks finite, usable latency and error objectives."
	}
	if run.Outcome != expected || (expected == "FAIL") != savedRunSLOBreach(run) {
		return "The saved probe label or native outcome disagrees with the recomputed objective evidence."
	}
	return ""
}
