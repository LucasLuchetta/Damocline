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


## Subsequent controlled evidence (Labs 04–06.1)

The later private ZIPs were reopened and their SHA-256 values and assessment
counts checked. The generator and target were physically separate in the
LAN experiments; the WordPress comparison used a single Docker host.
All experiments used the base revision e1fa9f170e33248c17d6e0106451add2a86a0b58;
Lab 06 additionally used a local diagnostic overlay. These are historical
observations, not validation of the corrected release candidate.

| Lab | Result | SHA-256 of private ZIP |
| --- | --- | --- |
| 04 WordPress | 4 counterbalanced pairs, all protocol-accepted; one throughput RED_FLAG | f702d7db4e654cf7ccf21b2540a2823b71dd0ac86a4ae0a4af7ac08ab54efa74 |
| 05 first launch | No runs; invalid native k6 executable | 5c1833bdcf1a31167196d190072a9dc4093f15aad2e3a7341f71a372d99b1d45 |
| 05 completed | 64 pairs, 128 measured runs, 24,808 server/client requests reconciled | 68f3d76aebd67c85d0b4019c9e1441a734c70735fc0b3a120665d2d10473b901 |
| 06 partial | Six k6 timing probes; analysis interrupted by a field-name mismatch | 9a78d6c0da5d8efe78aab2262a35194bb89ecdb6278708f365ef01ff6f90dcf3 |
| 06.1 completed | Six timing probes and 25 HTTP runs; 11,980 server/client requests reconciled | 3c6e509f073bfcdedff2f839d96f86a24310a3c5dcd9099b17d7c3bc0b391122 |

### RQ-2/RQ-3: controlled comparison, not equivalence

- Lab 04: all four pairs used one closed-loop actor, and the comparison
  classifications were EXPLAINABLE_DIFFERENCE, RED_FLAG, CONSISTENT,
  EXPLAINABLE_DIFFERENCE. The pair-two throughput difference remains
  unresolved; do not infer either tool is faster or a sustainable limit.
- Lab 05: three synthetic journeys (read, authenticated write/read, heavy
  search), four load levels, five repetitions, plus four negative-control
  pairs. All 128 client/server request counts matched. Damocline produced
  42 PASS, 20 FAIL, 2 INCONCLUSIVE; all 64 reports were LIMITED quality.
  Both tools detected the intentional non-approval conditions (38/38
  engine-level negative screens). A recovery run starts after reset;
  this is not proof of recovery without reset.
- Damocline accounted for its planned schedule in 64/64 runs; k6 had an
  additional arrival in 40/64 runs. No one-arrival correction was applied
  to the reported data. Lab 06 reproduced this with no HTTP: five of six
  timing probes and four of five HTTP comparisons showed one extra k6
  arrival. This is evidence of a temporal convention difference, not
  proof of a k6 defect. No Lab 05 group had five fully delivered
  comparable pairs in the exploratory statistical analysis.
- Lab 05 lost 15 and 10 late arrivals in two read/saturation runs.
  Lab 06.1 had 12 late arrivals in the original engine's fifth run;
  its maximal scheduler delay was about 174 ms. Restricting CPU did not
  establish a unique cause of the spontaneous host/runtime stalls.
- Lab 06.1 pressure repetition five recorded 479/480 planned arrivals
  with no reported drops or cancellations. Independent requests reconciled
  at 479, and the trace check rejected the planned-slot count. #249
  aligned the scheduler epoch/deadline and introduced an independent
  expected-count check. The real-host defect must be rechecked on the
  final corrected revision; no historical pass is transferred to it.
- Lab 06.1: 25/25 negative screens held, 14/15 traces validated, four
  of five pressure runs met the declared pressure check. All 20 native
  reports remained LIMITED. The paired original/instrumented and
  instrumented/pinned intervals are exploratory only (five repetitions);
  pressure/pinned had three comparable pairs and native/k6 had zero
  exact-delivery pairs. No comparative confidence claim is justified.

### RQ-4: authenticated controls

Lab 05 recorded 4,212 synthetic drafts across both clients and all
ownership reconciliation flags were true. The deliberate invalid-cookie
and cross-owner controls were rejected by the reference application.
This supports controlled ownership evidence, not an independent proof
of every real authentication lifecycle, session rotation, or weighted
workflow distribution on two environments.

### Release implication

No RQ status is promoted to MET. The two environments used different
workloads (one WordPress read journey versus three synthetic LAN
journeys); they cannot satisfy the same three-journey representative
matrix. Reconcile temporal/success definitions in advance, validate the
fixed scheduler, and complete the matrix on a second independent server
and network. Preserve all raw outcomes, with private target data kept
outside Git. A passing regular CI does not replace these experiments.


## Lab 07.1: corrected arrival accounting and partial-response trace regression

Private ZIP SHA-256: c14a6ff7b4450b65f744f9dc9d618f20b99a9377fd1e157449eadbdd7c3f1562.
Revision 7e8e49f55c9a3ca09f238568b44f3e66ca77bad9 (includes #252, #253, #254);
binary SHA-256 6ee9c0478a5a67e566a28bbbd77ff4cd84091624b40381fa946780cddac0af06.
Windows Go 1.26.3, separate LAN synthetic target. All 20 measured runs
completed: 16 MATCH, 2 INCONCLUSIVE, 2 MISMATCH. Not certified.

- 7,740 of 7,740 centered arrivals accounted for: 6,322 admitted, 1,173
  late, 245 busy, zero pre-admission cancellations. All fifteen saturated
  runs accounted for 480/480 even with a maximum lag of 2063.173 ms.
  The prior 479/480 defect did not recur in this controlled scope.
- All three light runs passed; the 503 control observed 60/60 independent
  server 503 responses; the one-worker control recorded 239 busy drops
  and 61 successful requests. No saturated or negative-control run passed.
- Server/client reconciliation was exact for 18/20 runs. The two mismatches
  were r3/pressure (87 completed client attempts, 58 server requests, 57
  client timeouts; server 37 HTTP 200 and 21 HTTP 503, client recorded 24
  HTTP 200 and 6 HTTP 503) and r4/pressure (229 attempts, 225 server
  requests, 6 client timeouts; server 147 HTTP 200 and 78 HTTP 503, client
  recorded 145 HTTP 200 and 78 HTTP 503). A completed client timeout is
  not proof of a received server request, and a server response written
  is not proof the client received it. Aggregate counts cannot establish
  per-request correspondence. Both outcomes were INCONCLUSIVE/INVALID.
- Both invalid reports show first-byte counts exceeding complete plus
  incomplete body-phase counts: 43 vs 30 and 225 vs 223. The engine's
  client.Do error branch omitted an incomplete response-phase observation
  when the first byte arrived before a complete response could be parsed.
  The correction records that phase without inventing HTTP status/body
  measurements or modifying timeout classification. This addresses the
  trace defect, not the client/server count discrepancies or host stalls.
- Only one of five CPU-pressure runs met the declared competitor CPU
  threshold (approximately 79.2%; other runs 59.2%, 8.8%, 9.5%, 36.9%).
  The pressure intervention is not reproducibly established. No causal
  conclusion about host scheduling is supported. The other 18 reports
  remain LIMITED. RQ-1 through RQ-6 remain open.

Future independent-ledger fault testing should correlate request IDs
and distinguish attempted, transmitted, received, responded, and
client-completed events; do not subtract timeouts from aggregate counts
to force agreement. No rerun of the entire matrix is required merely
to verify the partial-header trace fix; use deterministic unit/integration
controls first.


## Lab 08: independent per-request transport fault reconciliation

Private evidence ZIP SHA-256: ce900d06b448810f04fedfd2f4d6ec8089d14b299c0b843ffea6c479d2e0b033.
Executed revision: 223312518e65d8876fc61cdb1c1e2149759126ad (both #255
and #256 integrated). Windows/amd64 Go 1.26.3, separate LAN reference
server (Python 3.12.3). The tracked-diff log was empty; the recorded
test-only probe SHA-256 is
33bd131fe27fc3e8269485a8674afd3088aa2bd31973fd1ec15c94ba6bdd206a.
Recorded engine source SHA-256:
06bc777de10ada33a41dda5f16e8660e71b8a49105519c3e71ba49360a9c72f6.
Recorded crosscheck source SHA-256:
61b886417a6b33ecf7ef7d756b63c81d06ebf64b51283c3347becfbf38bd86a8.

The ZIP was reopened and its raw client NDJSON and server JSON were
independently checked against the predeclared identity plan. All 35
unique client IDs were present exactly once; all 30 expected server
IDs were present exactly once; the five injected no-send IDs were
absent from the server. All seven controls reconciled in five
repetitions each.

| Control | Client status | Client outcome/reason | Server receipts | Reconciled |
| --- | --- | --- | --- | --- |
| HTTP 200 | 200 | success | 5 | 5/5 |
| HTTP 503 | 503 | http_503 | 5 | 5/5 |
| Partial headers, connection closes | none | transport | 5 | 5/5 |
| Truncated body | 200 | body_read | 5 | 5/5 |
| Timeout before headers | none | timeout | 5 | 5/5 |
| Timeout after first byte | none | timeout | 5 | 5/5 |
| Injected timeout before transmission | none | timeout | 0 | 5/5 |

Aggregate trace counts: 35 attempts, 35 completed attempt observations,
30 writes, 25 first-byte observations, 10 complete response phases,
15 incomplete phases, zero transparent retries. All five expected
successes and all 30 expected failures retained their classification.
No client cancellations, remaining in-flight work, server overflow or
active server work were recorded. Focused engine and crosscheck
regression logs both reported success.

**Interpretation:** the partial-header defect from Lab 07.1 did not
recur in this controlled per-request test. This supports the HTTP
transport portion of RQ-2 on this exact revision. It does not
retroactively reconcile the uncorrelated Lab 07.1 requests, test
concurrent scheduling or transparent retries under load, establish
representative capacity, or certify RQ-2 in its entirety. The probe
used sequential test-only calls to execute; it did not run a native
capacity campaign. The no-send fault was injected, not observed on
the LAN. The master CI for this revision was still in progress at
evidence review. The lab's qualification field was NOT_CERTIFIED.
