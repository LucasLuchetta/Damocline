# RQ-5: Sealed multi-campaign qualification gate

Status: code under review; integrated and representative validation pending.
This is a separate offline qualification screen, not a release certificate.

A native campaign accepts at most five repetitions. Five perfect
independent repetitions give a conditional 95% marginal upper bound of
52.18% on the mean exceedance fraction. At least 72 perfect independent
repetitions are needed to put that bound strictly below 5%. For example,
15 campaigns of five repetitions yield 75 candidate repetitions; these
are independent units only if the experimental design really supports
independence between every repetition (including repetitions in one
campaign). If entire campaigns are the independent units, this protocol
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
  "campaigns": 15,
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
  --campaign c01.json --campaign c02.json ... --campaign c15.json \
  --out rq5-assessment.json
```

The ellipsis is a documentation placeholder; explicitly list all files.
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
- Both marginal upper bounds must be strictly below 5%. Each has a
  one-sided 2.5% error budget; the union bound gives at least 95% joint
  one-sided coverage of the two means, conditional on independent
  repetitions. This is not a simultaneous two-sided interval.
- The output is `CONDITIONAL_STATISTICAL_SUPPORT` or `INCONCLUSIVE`.
  The former only establishes the declared statistical screen under
  its assumptions, not production capacity, universal error budgets,
  representative workload, or an infrastructure recommendation.

Exit codes: 0 conditional statistical support (or successful seal),
1 inconclusive assessment, 2 invalid invocation, seal or I/O failure.
The assessment is saved for both positive and inconclusive decisions.
Output files are created exclusively, never overwritten. The command
is offline and generates no traffic. Inputs are bounded to 100 files,
16 MiB each and 64 MiB total. Existing campaign and goal verdicts remain
unchanged; the explicit RQ-5 gate is an additional qualification step.

## Validation

Deterministic regression cases cover changed seals, missing and repeated
artifacts, repeated trial identities, mismatched designs/SLOs, pre-seal
and overlapping phases, invalid native replay and the 71/72-repetition
boundary using the actual interval implementation. The complete
native campaign replay and CLI require hosted CI and independent field
validation. No RQ-5 MET claim is made.
