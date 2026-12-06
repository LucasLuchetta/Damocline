package statistics

import (
	"math"
	"math/rand"
	"testing"
)

func TestIndependentRepetitionTailEqualWeight(t *testing.T) {
	blocks := []TailBlock{{Samples: 10, Exceedances: 10}, {Samples: 10000}}
	got, err := IndependentRepetitionTailInterval95(blocks)
	if err != nil || got.Blocks != 2 || got.Fraction != 0.5 {
		t.Fatalf("expected equally weighted 50%% tail, not pooled request rate: %+v, %v", got, err)
	}
	blocks[1].Samples *= 100
	again, err := IndependentRepetitionTailInterval95(blocks)
	if err != nil || got != again {
		t.Fatalf("duplicating correlated observations changed interval: %+v, %v", again, err)
	}
}

func TestIndependentRepetitionTailSmallSample(t *testing.T) {
	blocks := make([]TailBlock, 5)
	for i := range blocks {
		blocks[i].Samples = 1000 + i
	}
	got, err := IndependentRepetitionTailInterval95(blocks)
	want := -math.Expm1(math.Log(0.025) / 5)
	if err != nil || got.Fraction != 0 || got.Lower95 != 0 || math.Abs(got.Upper95-want) > 1e-12 || got.Upper95 <= 0.05 {
		t.Fatalf("five perfect repetitions cannot establish a 5%% budget: %+v, %v", got, err)
	}
	for _, invalid := range [][]TailBlock{nil, {{Samples: 1}}, {{Samples: 1}, {Samples: 0}}, {{Samples: 1}, {Samples: 1, Exceedances: 2}}} {
		if _, err := IndependentRepetitionTailInterval95(invalid); err == nil {
			t.Fatalf("accepted invalid evidence: %+v", invalid)
		}
	}
}

// Each independent repetition is a stationary two-state Markov chain.
// P(X_next=1|X=1)=p+rho*(1-p), P(X_next=1|X=0)=p*(1-rho).
// Its marginal mean is p and lag-k correlation is rho^k. Sizes vary by
// repetition; the mean of the equally weighted repetition fractions is p.
func TestIndependentRepetitionTailMarkovCoverage(t *testing.T) {
	const (
		n           = 80
		experiments = 2000
		p           = 0.10
		rho         = 0.85
	)
	rng := rand.New(rand.NewSource(0x52513544))
	blocks := make([]TailBlock, n)
	covered := 0
	for range experiments {
		for i := range blocks {
			size := 20 + i%31
			state := rng.Float64() < p
			k := 0
			for j := 0; j < size; j++ {
				if state {
					k++
				}
				next := p * (1 - rho)
				if state {
					next += rho
				}
				state = rng.Float64() < next
			}
			blocks[i] = TailBlock{Samples: size, Exceedances: k}
		}
		ci, err := IndependentRepetitionTailInterval95(blocks)
		if err != nil {
			t.Fatal(err)
		}
		if ci.Lower95 <= p && p <= ci.Upper95 {
			covered++
		}
	}
	coverage := float64(covered) / experiments
	if coverage < 0.93 {
		t.Fatalf("Markov within-repetition coverage %.3f", coverage)
	}
	t.Logf("Markov within-repetition coverage %.3f", coverage)
}
