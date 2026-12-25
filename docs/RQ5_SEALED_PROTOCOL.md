# RQ-5: Sealed multi-campaign qualification gate

Status: joint-objective gate integrated through #259; exact-target decision integration is a release candidate change; representative validation pending.
This is a separate offline qualification screen, not a release certificate.

A native campaign accepts at most five repetitions. Five perfect
independent repetitions give a conditional 95% marginal upper bound of
52.18% on the mean exceedance fraction. At least 72 perfect independent repetitions are needed for that original
marginal diagnostic. Assessment schema v2 additionally requires four joint
one-sided bounds, covering request/journey latency and request/journey
error fractions. Each uses alpha=0.0125, giving at least 95% joint coverage
by the union bound. Even with zero observed events, at least 86 independent
repetitions are needed for a 5% budget and 437 for a 1% budget. These are
mathematical best-case minima, not a recommended sample size. Repetitions
are independent units only if the experimental design supports independence
between every repetition (including repetitions in one campaign). If entire campaigns are the independent units, this protocol
must not be used to treat their individual trials as independent.

## Workflow

Prepare a local JSON draft **before** any qualification traffic. Example
values are illustrative; substitute the actual scenario fingerprint,
revision identifiers, target and native configuration.

```json
{
  "mode": "arrival",
  "target": "http://127.0.0.1:8080",
  "scenario": "read-reference",
  "workload_fingerprint": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "workload_revision": "reference-v1",
  "application_revision": "fixture-v1",
  "environment": "lab",
  "level": 10,
  "worker_limit": 20,
  "max_rps": 100,
  "observation": "30s",
  "window_duration": "5s",
  "request_p95_ms": 100,
  "journey_p95_ms": 150,
  "max_error_rate": 0.01,
  "campaigns": 88,
  "repetitions_per_campaign": 5,
  "minimum_gap": "10s",
  "reset_protocol": "Document the state reset and isolation of every trial, including external dependencies."
}
```

For closed mode use `"mode":"closed"` and set the worker limit equal
to the exact VU level. The level in arrival mode is scheduled starts/s.
These units are not interchangeable.

```sh
damocline rq5 seal --file rq5-draft.json --out rq5-sealed.json
# Collect and retain all predeclared campaign artifacts. Do not replace
# non-passing ones. Use the same full native campaign schedule and controls.
# Supply every --campaign in chronological execution order:
damocline rq5 assess --protocol rq5-sealed.json \
  --campaign c01.json --campaign c02.json ... --campaign c88.json \
  --out rq5-assessment.json
```

The ellipsis is a documentation placeholder; explicitly list all files.
The illustrative 88 x 5 design (440 repetitions) is only sufficient in
the all-zero best case for the 1% error budget. The 64 MiB evidence limit,
nonzero failure/latency fractions or a tighter budget can make this design
inconclusive; do not drop runs or loosen objectives to obtain approval.
Set the native cooldown to satisfy the declared inter-trial gap and
enforce the same gap across campaigns. A local seal records the count,
target, identity, load, observation/window duration, key objectives and
declared reset/gap design. The remaining native schedule and controls
must match across artifacts; retain a copy of the exact full scenario
and campaign commands before the experiment. A seal and timestamps are
not signatures, trusted chronology or a guarantee against omitted or
replaced evidence. Reset compliance is not independently attested.

## Offline checks and output

- Exactly the sealed number of campaigns and trials, with native artifact
  replay, passing exact-level native demand assessment, unique trial IDs,
  and exact-source SHA-256 fingerprints.
- Each observation must match the sealed fields, have current window-tail
  evidence and complete delivery with valid recomputed quality. Native
  campaign designs must match, including calibration configuration.
- Native phase timestamps must be after the seal, chronological and
  nonoverlapping, with the declared gap between trials. A 1 ms tolerance
  covers the persisted elapsed-time rounding, not experimental dependence.
- All four upper bounds must be strictly below their respective budgets:
  5% for each latency tail and the sealed max_error_rate for each error
  fraction. The observation-window completion population is used for all
  four endpoints, with equal weight per repetition. The upper confidence
  bounds use one-sided alpha=0.0125 each. The union bound gives at least 95%
  joint one-sided coverage, conditional on independent repetitions. This
  is not a simultaneous two-sided interval; outcomes inside a repetition
  may be dependent. A zero budget cannot be established by finite samples.
  The original marginal latency bounds remain diagnostic. A schema-v1
  assessment's positive latency-only state does not establish v2 support.
- The output is `CONDITIONAL_STATISTICAL_SUPPORT` or `INCONCLUSIVE`.
  The former only establishes the declared statistical screen under
  its assumptions, not production capacity, universal error budgets,
  representative workload, or an infrastructure recommendation.

Exit codes: 0 conditional statistical support (or successful seal),
1 inconclusive assessment, 2 invalid invocation, seal or I/O failure.
The assessment is saved for both positive and inconclusive decisions.
Output files are created exclusively, never overwritten. The command
is offline and generates no traffic. Inputs are bounded to 100 files,
16 MiB each and 64 MiB total. Single-campaign plan and sustained-arrival goal assessments preserve an
`OBSERVED_EXACT_TARGET_PASS` separately from the decision
`INSUFFICIENT_EVIDENCE`. The confirmation protocol likewise reports observed
confirmation passes without a planning number. The offline RQ-5 command is
the separate positive exact-target decision path. The assessment JSON embeds
the sealed protocol, exact demand, observed state and capacity state; no
previously asserted assessment JSON is accepted as evidence. Optional
`--peak-users` (closed) or `--peak-journeys-per-second` (arrival), with
`--growth-percent` and `--reserve-percent`, must calculate exactly the
sealed level; no extrapolation or unit conversion is allowed. Without these
flags the demand is the sealed level itself. A conditional result is not an
operational recommendation. The byte limits remain deliberately bounded;
measure native artifact sizes before sealing a large design, never omit
files, and report an infeasible design as insufficient evidence.

## Validation

Deterministic regression cases cover changed seals, missing and repeated
artifacts, repeated trial identities, mismatched designs/SLOs, pre-seal
and overlapping phases, invalid native replay and the 71/72-repetition
boundary for the original diagnostic, and the 85/86 and 436/437 joint
objective boundaries using the actual interval implementation. The complete
native campaign replay and CLI require hosted CI and independent field
validation. No RQ-5 MET claim is made.

Every required phase must have valid recorded and recomputed measurement quality, no unresolved transport events, and the same generator identity and effective CPU entitlement as its observation. Observation repetitions must retain that envelope across campaigns. A closed-loop campaign also passes the native offline audit with consistent workload and generator identity before entering the statistical gate.

The non-short integration test `TestRQ5NativeClosedReplay` (`internal/rq5e2e`) generates a self-calibrated loopback campaign, replays 43 synthetic copies with distinct trial identities and timing, and exercises the native decoder and all four bounds for a 5% budget. It also checks the total artifact size and duplicate rejection. This is a software-path regression, not independent field evidence or a 1% qualification experiment.
