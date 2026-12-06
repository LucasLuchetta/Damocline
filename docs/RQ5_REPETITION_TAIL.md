# RQ-5: Repetition-level observation tail analysis

Status: implementation under review; integrated CI and representative
qualification are pending. This is a separate conditional diagnostic,
not a change to a native campaign outcome or tested-demand decision.

## Estimand

One repetition contributes its mean fraction of completed observations in
the configured observation windows strictly above the configured latency
threshold. The request and completed-journey populations are separate.
Within a repetition, pool the counts of all its observation windows;
then give each repetition equal weight, even with different sample counts.
This estimates the mean expected repetition fraction, NOT a pooled
request-weighted fraction, a worst-window percentile, or a statement
about omitted work. Work completing outside the recorded observation
windows (drain) is excluded from this specific estimand.

The bounded-variable Chernoff/KL inversion in [RQ5_BLOCK_TAIL.md](RQ5_BLOCK_TAIL.md)
applies to the fractions in [0,1], without requiring equally sized
repetitions. Each marginal interval uses a two-sided 95% bound conditional
on independent repetitions; no simultaneous 95% claim is made for the
two populations. Independence between repetitions and representative
stationarity require an independently justified experiment design.
A cooldown or an absent monotone trend is not proof.

## Replay and quality

Offline closed-loop demand evaluation and open-arrival campaign goal
evaluation include `repetition_tails` in the assessment JSON. The field
is recomputed from native reports, not taken from an asserted saved
statistical conclusion. The analysis requires every predeclared
observation phase, at least five repetitions, matching configuration,
target and generator identity, non-overlapping time evidence, passing
native objectives, valid recomputed quality, no lost/cancelled work and
complete, consistent v41 window tail counters. The open-arrival path
also excludes detected monotonic carry-over. Raw artifact validation
requires all five scalar fields in each present request/journey tail:
omitted zero is not measured zero. Historical reports with no tail
evidence remain readable.

A conditional interval spanning the 5% threshold remains INCONCLUSIVE.
Even five independent repetitions with zero exceedances yield an upper
bound of about 52.18%; at least 72 all-zero independent repetitions
would be needed for a marginal upper bound strictly below 5% with this
worst-case method. Existing campaigns are bounded to small repeat counts;
raising limits or pooling correlated HTTP requests to force a positive
conclusion is not part of this change.

Single-campaign observed passes are separate from capacity decisions, which
remain INSUFFICIENT_EVIDENCE. IID window checks remain prerequisites, not
joint confidence. The separate [sealed RQ-5 gate](RQ5_SEALED_PROTOCOL.md)
replays all predeclared native campaigns and evaluates four joint one-sided
bounds for the exact demand. Its conditional support does not certify
independence, representativeness or operational capacity. RQ-5 remains
IN_PROGRESS pending candidate validation and independent experiments.

## Tests

The seeded Markov simulation uses a stationary two-state chain with
p=0.10 and lag-1 correlation 0.85, 80 independent repetitions of varying
size per experiment and 2,000 experiments. Its coverage threshold is
0.93 allowing Monte Carlo variation; this is a synthetic control only.
The unit tests check unequal sizes, duplication of correlated observations,
small sample size, missing or altered tail counters and incomplete or
incompatible repetitions. The three new statistics tests were run
in isolation in Linux with the race detector: 3/3 passed and Markov
coverage was 1.000 in this seeded control (conservative, not a universal
guarantee). Exact source/test blob hashes matched the repository.
Integrated tests and both hosted OS checks remain required.
