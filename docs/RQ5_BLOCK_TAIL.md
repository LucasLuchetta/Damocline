# RQ-5: Experimental independent-block tail interval

**Status:** experimental implementation; hosted test evidence pending. Not
used in campaign verdicts. RQ-5 remains in progress.

## Estimand and assumptions

For a fixed, predeclared latency threshold, let X_i be the fraction of
completed observations strictly exceeding it in block i. Blocks must have
the same positive observation count; X_i lies in [0,1]. Observations within
a block may be dependent. Blocks must be independent of one another. The
estimand is the average expected block fraction, equal to the expected
observation fraction for these equal-sized blocks. A future-population
interpretation requires a representative, stationary sampling design.

For an applicable stationary latency distribution, a 5% exceedance budget
corresponds to the p95 threshold. This does not certify a particular
window's p95 or the worst case across windows. It does not account for
cancelled or omitted work, error-rate SLOs or generator validity.

## Method

For bounded independent variables, convexity gives
E[exp(t X_i)] <= 1 + E[X_i]*(exp(t)-1).
Concavity of log then bounds the product of moment generating functions
by the corresponding Bernoulli expression at the mean expectation.
Optimizing the exponential tail bound gives exp(-n D(p || q)), where
p is the observed block mean, q is the hypothesized expected mean, and
D is binary KL divergence. Invert n D(p || q) <= -log(0.025) on each
side of p. The union bound yields at least 95% coverage under the
stated independence assumptions, up to numerical precision.

The implementation rounds the inverted bounds outward at the final
bisection step. It rejects invalid counts, unequal sizes and fewer than
two or more than 100,000 blocks. A small sample can return a very wide
interval rather than a meaningful SLO conclusion.

Example: 100 independent blocks with zero exceedances yield an upper
bound of approximately 3.62%, irrespective of whether each block contains
10 or 1,000 identical observations. With only two perfect blocks the
upper bound is approximately 84.19%. More correlated requests inside
one block do not add independent evidence.

## Falsification tests

The seeded Go tests include 2,000 experiments with perfectly correlated
observations within independent blocks (Bernoulli p=0.05), contrasted with
incorrectly treating all observations as independent; another 2,000
experiments mix shared and independent Bernoulli observations inside
blocks (p=0.10, within-block correlation 0.60). The simulation tolerance
is coverage >= 0.93 for the block method, allowing Monte Carlo variation.
The deliberately naive method must have coverage below 0.65 in the
perfect-correlation experiment. These are simulated controls, not field
evidence. Run:

```sh
go test ./internal/statistics -run '^TestIndependentBlockTailInterval' -count=1 -v
```

## Before runtime integration

- Define an auditable source for threshold-specific block counts; current
  per-window p95 values alone cannot reconstruct those counts.
- Predeclare block size and separation, target estimand, sample adequacy,
  and treatment of timeouts, incomplete requests and dropped work.
- Validate on additional serial-dependence and between-repetition
  carry-over controls. Adjacent windows must not be assumed independent.
- Preserve native quality and SLO gates; insufficient evidence must never
  produce a capacity approval. Add versioned evidence and offline replay
  if a future report persists the method.

The helper is deliberately not called by any capacity assessor or
Watcher.
