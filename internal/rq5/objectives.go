package rq5

import (
	"errors"

	"github.com/LucasLuchetta/Damocline/internal/report"
	"github.com/LucasLuchetta/Damocline/internal/statistics"
)

// Four simultaneous one-sided bounds use Bonferroni's inequality. The
// outcomes may be dependent on each other within a repetition.
const objectiveAlpha = 0.05 / 4

type ObjectiveBound struct {
	Metric      string  `json:"metric"`
	Repetitions int     `json:"repetitions"`
	Fraction    float64 `json:"mean_fraction"`
	Upper       float64 `json:"upper_bound"`
	Budget      float64 `json:"budget"`
	Alpha       float64 `json:"one_sided_alpha"`
}

// objectiveBounds is called only after the native replay and repetition-tail
// evidence gates succeed. Use the same observation-window completion
// population for all four endpoints, never individual request independence.
func objectiveBounds(runs []report.Result, errorBudget float64) ([]ObjectiveBound, error) {
	if !finite(errorBudget) || errorBudget < 0 || errorBudget >= 1 {
		return nil, errors.New("invalid objective error budget")
	}
	var blocks [4][]statistics.TailBlock
	for _, run := range runs {
		if len(run.Windows) == 0 || !report.ValidWindowLatencyTails(run) {
			return nil, errors.New("missing or inconsistent window objective evidence")
		}
		var perRun [4]statistics.TailBlock
		for _, window := range run.Windows {
			if window.LatencyTail == nil {
				return nil, errors.New("missing window objective evidence")
			}
			req, journey := window.LatencyTail.Requests, window.LatencyTail.Journeys
			if req.Samples <= 0 || journey.Samples <= 0 || req.Cancelled != 0 || journey.Cancelled != 0 {
				return nil, errors.New("incomplete window objective evidence")
			}
			for i, tail := range []report.LatencyTail{req, journey, req, journey} {
				limit := run.Metrics.Total
				if i%2 == 1 {
					limit = run.Journeys.Total
				}
				if perRun[i].Samples > limit || tail.Samples > limit-perRun[i].Samples {
					return nil, errors.New("window objective samples exceed full run population")
				}
				perRun[i].Samples += tail.Samples
				if i < 2 {
					perRun[i].Exceedances += tail.Exceedances
				} else {
					perRun[i].Exceedances += tail.Failures
				}
			}
		}
		for i := range blocks {
			blocks[i] = append(blocks[i], perRun[i])
		}
	}
	names := [4]string{"request_latency_tail", "journey_latency_tail", "request_error_rate", "journey_error_rate"}
	budgets := [4]float64{0.05, 0.05, errorBudget, errorBudget}
	out := make([]ObjectiveBound, 0, len(names))
	for i, name := range names {
		mean, upper, err := statistics.IndependentRepetitionFractionUpper(blocks[i], objectiveAlpha)
		if err != nil {
			return nil, err
		}
		out = append(out, ObjectiveBound{
			Metric: name, Repetitions: len(runs), Fraction: mean,
			Upper: upper, Budget: budgets[i], Alpha: objectiveAlpha,
		})
	}
	return out, nil
}

func supportsAllObjectives(bounds []ObjectiveBound) bool {
	if len(bounds) != 4 {
		return false
	}
	names := [4]string{"request_latency_tail", "journey_latency_tail", "request_error_rate", "journey_error_rate"}
	for i, b := range bounds {
		if b.Metric != names[i] || b.Repetitions < report.MinimumTailRepetitions ||
			b.Alpha != objectiveAlpha || !finite(b.Upper) || !finite(b.Budget) ||
			b.Upper < 0 || b.Budget <= 0 || b.Budget >= 1 || b.Upper >= b.Budget {
			return false
		}
	}
	return true
}
