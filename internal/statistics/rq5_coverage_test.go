package statistics

import (
	"math"
	"math/rand"
	"testing"
)

func TestExtremePercentilesFailResourceScreen(t *testing.T) {
	for _, p := range []float64{math.SmallestNonzeroFloat64, 1e-300, 1e-20, math.Nextafter(1, 0)} {
		if _, err := MinimumSamplesForPercentileRankInterval95(p); err == nil {
			t.Fatalf("unbounded sample requirement accepted for percentile %g", p)
		}
		if _, _, err := PercentileRankInterval95(1000, p); err == nil {
			t.Fatalf("rank interval bypassed resource screen for percentile %g", p)
		}
	}
}

func TestExtremeErrorBudgetsFailResourceScreen(t *testing.T) {
	for _, p := range []float64{math.SmallestNonzeroFloat64, 1e-300, 1e-20} {
		if _, err := ZeroFailureSamples95(p); err == nil {
			t.Fatalf("unrepresentable sample requirement accepted for error budget %g", p)
		}
	}
}

// Simulate independent repetition-level pass/fail outcomes with known
// Bernoulli probability and variance p*(1-p). This checks the exact interval
// under its declared assumptions, not correlated runs or HTTP requests.
func TestRepetitionPassFractionIntervalCoverage(t *testing.T) {
	const trials = 20
	const experiments = 5000
	type interval struct{ low, high float64 }
	var intervals [trials + 1]interval
	for k := range intervals {
		low, high, err := BinomialProportionInterval95(k, trials)
		if err != nil {
			t.Fatal(err)
		}
		intervals[k] = interval{low, high}
	}
	rng := rand.New(rand.NewSource(0x525135))
	for _, probability := range []float64{0.1, 0.5, 0.9} {
		covered := 0
		for range experiments {
			passes := 0
			for range trials {
				if rng.Float64() < probability {
					passes++
				}
			}
			ci := intervals[passes]
			if ci.low <= probability && probability <= ci.high {
				covered++
			}
		}
		coverage := float64(covered) / experiments
		// Clopper-Pearson is conservative; allow Monte Carlo variation
		// below 95%, without requiring exact nominal coverage.
		if coverage < 0.93 || coverage > 1 {
			t.Fatalf("independent repetition coverage %.4f at p=%.1f", coverage, probability)
		}
		t.Logf("independent repetition coverage %.4f at p=%.1f", coverage, probability)
	}
}
