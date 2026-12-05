package statistics

import (
	"math"
	"math/rand"
	"testing"
)

func TestIndependentBlockTailIntervalBoundaries(t *testing.T) {
	blocks := make([]TailBlock, 100)
	for i := range blocks {
		blocks[i] = TailBlock{Samples: 50}
	}
	got, err := IndependentBlockTailInterval95(blocks)
	wantUpper := -math.Expm1(math.Log(0.025) / 100)
	if err != nil || got.Blocks != 100 || got.Fraction != 0 || got.Lower95 != 0 ||
		math.Abs(got.Upper95-wantUpper) > 1e-12 {
		t.Fatalf("zero exceedances: %+v, err=%v, want upper %g", got, err, wantUpper)
	}
	few, err := IndependentBlockTailInterval95(blocks[:2])
	if err != nil || few.Upper95 <= 0.05 {
		t.Fatalf("two perfect blocks cannot establish a 5%% tail budget: %+v, %v", few, err)
	}
	for i := range blocks {
		blocks[i].Exceedances = blocks[i].Samples
	}
	got, err = IndependentBlockTailInterval95(blocks)
	if err != nil || got.Fraction != 1 || got.Upper95 != 1 ||
		math.Abs(got.Lower95-(1-wantUpper)) > 1e-12 {
		t.Fatalf("all exceedances: %+v, err=%v", got, err)
	}
}

func TestIndependentBlockTailIntervalRejectsInvalidEvidence(t *testing.T) {
	for _, blocks := range [][]TailBlock{
		nil,
		{{Samples: 5}},
		{{Samples: 0}, {Samples: 0}},
		{{Samples: 2}, {Samples: 3}},
		{{Samples: 2, Exceedances: -1}, {Samples: 2}},
		{{Samples: 2, Exceedances: 3}, {Samples: 2}},
		make([]TailBlock, maxTailBlocks+1),
	} {
		if _, err := IndependentBlockTailInterval95(blocks); err == nil {
			t.Fatalf("invalid block evidence accepted (length %d)", len(blocks))
		}
	}
}

func TestIndependentBlockTailIntervalDoesNotRewardDuplicatingCorrelatedSamples(t *testing.T) {
	blocks := []TailBlock{{Samples: 10, Exceedances: 1}, {Samples: 10, Exceedances: 3}, {Samples: 10, Exceedances: 2}}
	first, err := IndependentBlockTailInterval95(blocks)
	if err != nil {
		t.Fatal(err)
	}
	for i := range blocks {
		blocks[i].Samples *= 100
		blocks[i].Exceedances *= 100
	}
	second, err := IndependentBlockTailInterval95(blocks)
	if err != nil || first != second || math.Abs(first.Fraction-0.2) > 1e-12 ||
		first.Lower95 > first.Fraction || first.Upper95 < first.Fraction {
		t.Fatalf("duplicating observations within blocks must not narrow uncertainty: %+v vs %+v, %v", first, second, err)
	}
}

// Independent blocks have perfectly correlated observations: every request
// in a block either exceeds the threshold or does not. The true marginal
// tail fraction is 0.05 and block-fraction variance is 0.05*0.95.
// Treating all requests as independent falsely multiplies the information.
func TestIndependentBlockTailIntervalClusteredCoverage(t *testing.T) {
	const (
		blocks      = 100
		size        = 30
		experiments = 2000
		probability = 0.05
	)
	type pair struct{ correct, naive BlockTailInterval }
	var intervals [blocks + 1]pair
	for k := range intervals {
		b := make([]TailBlock, blocks)
		flat := make([]TailBlock, blocks*size)
		for i := range b {
			b[i].Samples = size
			if i < k {
				b[i].Exceedances = size
			}
		}
		for i := range flat {
			flat[i].Samples = 1
			if i < k*size {
				flat[i].Exceedances = 1
			}
		}
		correct, err := IndependentBlockTailInterval95(b)
		if err != nil {
			t.Fatal(err)
		}
		naive, err := IndependentBlockTailInterval95(flat)
		if err != nil {
			t.Fatal(err)
		}
		intervals[k] = pair{correct, naive}
	}
	rng := rand.New(rand.NewSource(0x52513542))
	correctCovered, naiveCovered := 0, 0
	for range experiments {
		k := 0
		for range blocks {
			if rng.Float64() < probability {
				k++
			}
		}
		ci := intervals[k]
		if ci.correct.Lower95 <= probability && probability <= ci.correct.Upper95 {
			correctCovered++
		}
		if ci.naive.Lower95 <= probability && probability <= ci.naive.Upper95 {
			naiveCovered++
		}
	}
	correctCoverage := float64(correctCovered) / experiments
	naiveCoverage := float64(naiveCovered) / experiments
	if correctCoverage < 0.93 || naiveCoverage >= 0.65 {
		t.Fatalf("coverage: independent blocks %.3f, falsely independent observations %.3f", correctCoverage, naiveCoverage)
	}
	t.Logf("coverage: independent blocks %.3f, falsely independent observations %.3f", correctCoverage, naiveCoverage)
}

// Mixture of perfectly correlated and independent observations gives a
// partially correlated block with known expected fraction and variance:
// p*(1-p)*(rho+(1-rho)/size), for rho=0.6.
func TestIndependentBlockTailIntervalPartialCorrelationCoverage(t *testing.T) {
	const (
		n           = 80
		size        = 20
		experiments = 2000
		p           = 0.10
		rho         = 0.60
	)
	rng := rand.New(rand.NewSource(0x52513543))
	blocks := make([]TailBlock, n)
	covered := 0
	for range experiments {
		for i := range blocks {
			k := 0
			if rng.Float64() < rho {
				if rng.Float64() < p {
					k = size
				}
			} else {
				for range size {
					if rng.Float64() < p {
						k++
					}
				}
			}
			blocks[i] = TailBlock{Samples: size, Exceedances: k}
		}
		ci, err := IndependentBlockTailInterval95(blocks)
		if err != nil {
			t.Fatal(err)
		}
		if ci.Lower95 <= p && p <= ci.Upper95 {
			covered++
		}
	}
	coverage := float64(covered) / experiments
	if coverage < 0.93 {
		t.Fatalf("partially correlated block coverage %.3f", coverage)
	}
	t.Logf("partially correlated block coverage %.3f", coverage)
}
