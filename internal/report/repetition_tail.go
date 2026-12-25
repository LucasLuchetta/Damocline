package report

import (
	"math"
	"reflect"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/statistics"
)

const MinimumTailRepetitions = 5

// RepetitionTailAssessment is conditional research evidence, not a capacity
// verdict. Each observation phase contributes one fraction; windows within
// a phase are never treated as independent. No pooled request interval is used.
type RepetitionTailAssessment struct {
	State       string                        `json:"state"`
	Method      string                        `json:"method"`
	Assumption  string                        `json:"assumption"`
	Repetitions int                           `json:"repetitions"`
	Requests    *statistics.BlockTailInterval `json:"requests,omitempty"`
	Journeys    *statistics.BlockTailInterval `json:"journeys,omitempty"`
	Reason      string                        `json:"reason"`
}

// AssessRepetitionTails uses only the observation-window completion population.
// Drain observations outside that horizon must reconcile as part of the full
// run, but are not silently included in the window estimand. Independence
// and stationarity are not proven by a saved report or by a cooldown.
func AssessRepetitionTails(runs []Result, expected int) RepetitionTailAssessment {
	return assessRepetitionTails(runs, expected, AssessQuality)
}

func assessRepetitionTails(runs []Result, expected int, assess func(Result) *Quality) RepetitionTailAssessment {
	out := RepetitionTailAssessment{
		State: "INCONCLUSIVE", Method: "EQUAL_WEIGHT_REPETITION_FRACTION_CHERNOFF_KL_95",
		Assumption:  "Independent repetitions; arbitrary within-repetition dependence. Conditional on the observation-window completion population; stationarity and representativeness not established.",
		Repetitions: len(runs),
	}
	if len(runs) != expected || expected < MinimumTailRepetitions || expected > 100000 {
		out.Reason = "All predeclared repetitions are required, with at least five complete observation phases."
		return out
	}
	first := runs[0]
	requests := make([]statistics.TailBlock, 0, expected)
	journeys := make([]statistics.TailBlock, 0, expected)
	var previousEnd, previousStart time.Time
	for _, run := range runs {
		start, err := time.Parse(time.RFC3339Nano, run.StartedAt)
		if err != nil || start.IsZero() || (!previousStart.IsZero() && !start.After(previousStart)) || run.ElapsedSeconds <= 0 || math.IsNaN(run.ElapsedSeconds) || math.IsInf(run.ElapsedSeconds, 0) ||
			run.ElapsedSeconds >= float64(math.MaxInt64)/float64(time.Second) ||
			(!previousEnd.IsZero() && start.Before(previousEnd.Add(-time.Millisecond))) {
			out.Reason = "Observation repetitions have missing or overlapping time evidence."
			return out
		}
		previousStart = start
		previousEnd = start.Add(time.Duration(run.ElapsedSeconds * float64(time.Second)))
		if run.Target == "" || run.Target != first.Target || run.Config.WorkloadFingerprint == "" ||
			!reflect.DeepEqual(run.Config, first.Config) || !SameGeneratorEnvelope(run, first) ||
			run.ObservationSeconds != first.ObservationSeconds {
			out.Reason = "Repetitions do not share the same workload, target, generator identity and observation design."
			return out
		}
		q := assess(run)
		if run.Outcome != "PASS" || run.Quality == nil || run.Quality.State != QualityValid ||
			q == nil || q.State != QualityValid || run.ArrivalsDropped != 0 ||
			run.Metrics.Cancelled != 0 || run.Journeys.Cancelled != 0 ||
			run.IterationsStarted != run.IterationsCompleted {
			out.Reason = "A repetition has incomplete delivery, non-passing objectives or non-valid measurement quality."
			return out
		}
		req, journey, ok := repetitionWindowTails(run)
		if !ok {
			out.Reason = "A repetition lacks complete, reconciled observation-window tail evidence."
			return out
		}
		requests = append(requests, req)
		journeys = append(journeys, journey)
	}
	req, err := statistics.IndependentRepetitionTailInterval95(requests)
	if err != nil {
		out.Reason = err.Error()
		return out
	}
	journey, err := statistics.IndependentRepetitionTailInterval95(journeys)
	if err != nil {
		out.Reason = err.Error()
		return out
	}
	out.Requests, out.Journeys = &req, &journey
	if req.Upper95 < 0.05 && journey.Upper95 < 0.05 {
		out.State = "CONDITIONAL_BELOW_TAIL_BUDGET"
		out.Reason = "Both marginal upper bounds are below 5%; no joint confidence claim is made. Independence, representativeness and all other capacity gates still require separate evidence."
	} else if req.Lower95 > 0.05 || journey.Lower95 > 0.05 {
		out.State = "CONDITIONAL_ABOVE_TAIL_BUDGET"
		out.Reason = "At least one lower bound exceeds 5% under the declared assumptions."
	} else {
		out.Reason = "The conditional 95% bounds do not establish both 5% tail budgets."
	}
	return out
}

// SameGeneratorEnvelope compares generator identity and effective CPU
// entitlement, not transient utilization. Missing runtime evidence cannot
// establish equivalence between native runs.
func SameGeneratorEnvelope(a, b Result) bool {
	if a.Generator == nil || b.Generator == nil || a.GeneratorIdentity != b.GeneratorIdentity {
		return false
	}
	x, y := a.Generator, b.Generator
	return x.CPUCapacityKnown && y.CPUCapacityKnown && x.CPUCapacityCores > 0 &&
		x.CPUCapacityCores == y.CPUCapacityCores && x.CPUCapacitySource != "" &&
		x.CPUCapacitySource == y.CPUCapacitySource && x.GOMAXPROCS > 0 && x.GOMAXPROCS == y.GOMAXPROCS &&
		x.LogicalCPUs > 0 && x.LogicalCPUs == y.LogicalCPUs
}

func repetitionWindowTails(run Result) (statistics.TailBlock, statistics.TailBlock, bool) {
	var req, journey statistics.TailBlock
	if len(run.Windows) == 0 || !validObservationWindowBounds(run) || !ValidWindowLatencyTails(run) {
		return req, journey, false
	}
	for _, w := range run.Windows {
		if w.LatencyTail == nil || w.LatencyTail.Requests.Samples <= 0 || w.LatencyTail.Journeys.Samples <= 0 ||
			w.LatencyTail.Requests.Cancelled != 0 || w.LatencyTail.Journeys.Cancelled != 0 {
			return req, journey, false
		}
		r, j := w.LatencyTail.Requests, w.LatencyTail.Journeys
		// Check before addition to avoid overflow on untrusted artifacts.
		if run.Metrics.Total < req.Samples || run.Journeys.Total < journey.Samples ||
			r.Samples > run.Metrics.Total-req.Samples || j.Samples > run.Journeys.Total-journey.Samples {
			return req, journey, false
		}
		req.Samples += r.Samples
		req.Exceedances += r.Exceedances
		journey.Samples += j.Samples
		journey.Exceedances += j.Exceedances
	}
	return req, journey, true
}
