# RQ-6: Exact-target closed-loop exploration replay

Status: implementation under review; integrated validation pending.

The former offline closed-loop goal assessor accepted native PASS/FAIL
labels with a basic generator health screen. A historical schema-v3 report
without SLOs, a target, completed journeys or named-step evidence could
earn SHORT_TRIAL_TARGET_PASSED (and a bare FAIL label could earn
SLO_MISSED_AT_TESTED_TARGET). Neither claim was reproducible from that
evidence.

The revised exact-target assessment requires:

- Supported native run schemas (the same schema floor as arrival replay),
  matching target, scenario, workload fingerprint, full configuration and
  generator identity, exact stage duration and nonoverlapping timestamps.
- Exactly the declared number of repeated runs for PASS; a FAIL must be
  the final run, after zero or more verified passes, within the repeat
  budget. Duplicate or out-of-envelope probe levels are rejected.
- Both saved and recomputed measurement quality must be valid; generator
  capacity and network-path screens, completed journey and named
  workflow sample coverage, and finite objectives are required.
- Request, journey, step, profile and recorded-window objective evidence
  is recomputed. A saved PASS with a breach, or FAIL without a breach,
  is inconclusive. Generator degradation never identifies a server cause.

The stage and timestamp checks allow 1 ms for persisted elapsed-time
rounding. Existing reports remain readable; missing evidence cannot
be upgraded from a descriptive historical label. The explorer's reported
passing/failing levels remain observations of its saved labels, explicitly
not certified limits. Native traffic generation and its safety ceilings
are unchanged. A positive short-trial goal is still not sustainable
capacity, user equivalence, or an infrastructure recommendation.

Tests cover legacy counterexamples, changed objectives/target/generator,
overlapping repetitions, short observations, missing samples or quality,
cancellations, and mismatched outcomes. Isolated gate tests inject only
the quality assessor to exercise decision paths; production always
uses report.AssessQuality. Integrated CI and independent qualification
are required. This fixes one RQ-6 path, not all capacity approval paths.


## Related live exploration and confirmation paths

The live closed-loop explorer now applies its existing generator headroom
and network-path checks to PASS as well as FAIL stages. The underlying
native observations are retained; the stage is inconclusive if the
generator or path limits delivery. The open-arrival explorer already
screens both outcomes.

The sealed capacity confirmation assessment also suppresses conditional
planning levels and margins when measurement quality is unqualified or
a required failing-level confirmation is missing. A candidate SLO pass
count remains descriptive; it cannot by itself set the positive
confirmation state. This does not issue any operational recommendation
or relax the existing safety thresholds.
