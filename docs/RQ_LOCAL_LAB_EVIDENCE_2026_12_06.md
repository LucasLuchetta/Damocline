# RQ local qualification evidence — 2026-12-05/06

Scope: Windows amd64 generator and same-host synthetic targets. These are
operator-supplied local artifact observations, not representative capacity
qualification. Raw ZIPs remain private; hashes identify the examined artifacts
and are not signatures. No RQ criterion is promoted to MET.

| Lab / mode | Source revision | Launcher result | SHA-256 of private ZIP |
| --- | --- | --- | --- |
| 01 initial | 67ad4d2 | 11/11 steps passed | c0ca2241bfb7eddeb1736705735f1619ae6b8d1bdc208a2411190c7f855b6a4e |
| 01 complete | 67ad4d2 | 10/12 steps passed; race suite and repeated acceptance failed | eb7371466096c2875ec55eeefd8f85b093238b4de645507ddf1f18e74295b9a2 |
| 02 triage | e1fa9f1 | 8/9 passed; campaign failed | fdea56ba6dceb4d3aee45df78b541611a6a54124cce95a0bff369752e5743ae8 |
| 02 all | e1fa9f1 | 10/12 passed; first calibration and its status check failed | 376508335ac230e44eb53a7687ce939f7d2a4945efb13d1ff9bd23b7763739cc |
| 03 diagnostics | e1fa9f1 + local diagnostic overlay | native calibration passed; observer exit-code verification failed | 091c69ea04950f48bde0abf7dd457b08e7d26e836bb9b003e4dcdd724922bed4 |
| 03 original/instrumented comparison | e1fa9f1 / same revision + local diagnostic overlay | both native calibrations passed; both observer exit-code checks failed | 75d13f2c7e02954ead675aa716e444c2b85bf19c79748496d65227ee396d47b4 |

## Conclusions and blockers

- The v41 golden compatibility failure in Lab 01 complete is fixed by #248:
  both Lab 02 targeted schema runs passed. The isolated capacity E2E,
  self-calibration, campaign and replay groups passed in Lab 02 all. These
  do not replace a successful full three-repeat race suite.
- Lab 02 triage open-arrival observation dropped two late slots; Lab 02 all
  first calibration failed a 10/s HTTP profile, then passed on a separate
  calibration. The intermittent host/runtime scheduling cause remains
  unconfirmed. Drops must continue to invalidate delivery.
- Lab 03 original/instrumented comparison is a single pair; both native
  calibration statuses passed. The observer exit status was not verified
  by the launcher; do not treat the overall diagnostic as passed or infer
  instrument equivalence, absence of future stalls or a root-cause fix.
- Hosted CI #649 for #248 failed on Windows
  (`TestStartupTransientFailsShortWarmupButSettlesWithWindowedWarmup`,
  second settled trial observation NON_STATIONARY); Linux and four
  cross-builds passed. This is an unresolved timing-sensitive failure,
  not a golden-fixture failure. See
  https://github.com/LucasLuchetta/Damocline/actions/runs/47585137920.
- Next: run the existing WordPress counterbalanced comparison, retaining
  all pairs and independent Apache ledgers. This is one read-only journey
  on one Docker host, not the complete RQ-3 matrix. Then execute a
  physically separate LAN reference, expand to authenticated and heavy
  journeys, predeclare repeat/load controls and retain negative outcomes.
