package statistics

import (
	"errors"
	"math"
)

// TailBlock is an independently replicated, equally sized observation block.
// Exceedances counts completed observations strictly above a declared latency
// threshold. Dependence within a block is allowed; independence BETWEEN blocks
// is required and cannot be established by this function.
type TailBlock struct {
	Samples     int
	Exceedances int
}

// BlockTailInterval describes the mean fraction of observations exceeding the
// threshold across independent, equal-sized blocks. Coverage is conditional
// on the assumptions, not a claim about an arbitrary production workload.
type BlockTailInterval struct {
	Blocks   int
	Fraction float64
	Lower95  float64
	Upper95  float64
}

const (
	maxTailBlocks = 100_000
	minTailBlocks = 2
)

// IndependentBlockTailInterval95 inverts bounded-variable Chernoff bounds
// (Bernoulli KL divergence) with 0.025 in each tail. Independent block
// fractions in [0,1] may have arbitrary within-block dependence. The target
// is the average expected fraction across these blocks; a stationary future
// population interpretation requires a separate sampling/design argument.
// Equal block sizes make block weighting equal to observation weighting.
// This experimental calculation does not validate generator quality,
// cancellations, workload equivalence or block independence. Do not use it
// alone to approve capacity.
func IndependentBlockTailInterval95(blocks []TailBlock) (BlockTailInterval, error) {
	n := len(blocks)
	if n < minTailBlocks || n > maxTailBlocks {
		return BlockTailInterval{}, errors.New("need between 2 and 100000 independent blocks")
	}
	size := blocks[0].Samples
	if size <= 0 {
		return BlockTailInterval{}, errors.New("block size must be positive")
	}
	var sum float64
	for _, b := range blocks {
		if b.Samples != size || b.Exceedances < 0 || b.Exceedances > b.Samples {
			return BlockTailInterval{}, errors.New("blocks must have equal positive size and valid exceedance counts")
		}
		sum += float64(b.Exceedances) / float64(size)
	}
	return independentMeanFractionInterval95(sum/float64(n), n), nil
}

// IndependentRepetitionTailInterval95 estimates the mean of the per-repetition
// exceedance fractions, weighting each complete repetition equally regardless
// of its sample count. This is NOT the pooled request-weighted tail fraction.
// Independence between repetitions is required; dependence within each is
// unrestricted. A representative stationary design is a separate requirement.
func IndependentRepetitionTailInterval95(repetitions []TailBlock) (BlockTailInterval, error) {
	n := len(repetitions)
	if n < minTailBlocks || n > maxTailBlocks {
		return BlockTailInterval{}, errors.New("need between 2 and 100000 independent repetitions")
	}
	var sum float64
	for _, r := range repetitions {
		if r.Samples <= 0 || r.Exceedances < 0 || r.Exceedances > r.Samples {
			return BlockTailInterval{}, errors.New("repetitions must have positive sample sizes and valid exceedance counts")
		}
		sum += float64(r.Exceedances) / float64(r.Samples)
	}
	return independentMeanFractionInterval95(sum/float64(n), n), nil
}

func independentMeanFractionInterval95(p float64, n int) BlockTailInterval {
	// Rounding in the sum must not move a probability out of [0,1].
	p = math.Max(0, math.Min(1, p))
	budget := -math.Log(0.025) / float64(n)
	lower, upper := 0.0, 1.0
	if p > 0 {
		left, right := 0.0, p
		for range 64 {
			mid := left + (right-left)/2
			if bernoulliKL(p, mid) > budget {
				left = mid
			} else {
				right = mid
			}
		}
		lower = left
	}
	if p < 1 {
		left, right := p, 1.0
		for range 64 {
			mid := left + (right-left)/2
			if bernoulliKL(p, mid) > budget {
				right = mid
			} else {
				left = mid
			}
		}
		upper = right
	}
	return BlockTailInterval{Blocks: n, Fraction: p, Lower95: lower, Upper95: upper}
}

func bernoulliKL(p, q float64) float64 {
	if p == q {
		return 0
	}
	if q <= 0 || q >= 1 {
		return math.Inf(1)
	}
	if p == 0 {
		return -math.Log1p(-q)
	}
	if p == 1 {
		return -math.Log(q)
	}
	return p*math.Log(p/q) + (1-p)*(math.Log1p(-p)-math.Log1p(-q))
}
