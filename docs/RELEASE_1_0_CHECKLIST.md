# Release 1.0 qualification checklist

**State: BLOCKED — not certified for release 1.0.**

The source of acceptance criteria remains [Reliability Qualification](RELIABILITY_QUALIFICATION.md).
This checklist tracks work, not a new or weaker acceptance standard. The candidate
must be pinned by full Git SHA, and the evidence must apply to that revision
or have a documented, reviewed justification for equivalence. Passing builds,
a green PR, an operator-supplied hash and a descriptive SLO pass are not
release certification.

| Requirement | Established evidence | Release blocker |
| --- | --- | --- |
| RQ-1 | #248/#249 repaired compatibility and schedule accounting; #250/#251 passed regular PR CI. | Record full master CI history and unresolved failures; satisfy the 20-consecutive-run or documented-root-cause/fix criterion; complete the exact-candidate Linux and Windows three-repeat race suite. |
| RQ-2 | Lab 07.1 reconciled all 7,740 scheduled arrivals, with two unresolved client/server discrepancies. Lab 08 reconciled all 35 individual transport attempts on 2233125, including 15 incomplete response phases. | Complete the expected-count/fault/limit matrix on the candidate, including concurrent native traffic, cancellations, rate/worker limits and independent records under generator degradation. Historical Lab 07.1 discrepancies remain unresolved. |
| RQ-3 | One WordPress journey on one host; three synthetic journeys in a separate LAN environment. | Repeat the same representative three-journey/four-load matrix in two independent environments, with the same offered load, success semantics, independent ledgers and constrained-generator cases. Resolve the WordPress RED_FLAG and the k6 schedule comparability issue without changing raw results. |
| RQ-4 | Controlled loopback ownership/rotation/weighted-mix fixtures and LAN authentication controls. | Independent repeated identity, per-user state and weight verification across representative environments. |
| RQ-5 | Merged #250 and #251 provide repetition-level conditional intervals and an offline sealed multi-campaign gate. | Demonstrate experimental independence/representativeness and coverage under known autocorrelation and run-to-run variance. Ensure capacity decisions use justified block/repetition intervals, not conditional IID request intervals alone. Insufficient data must remain inconclusive. |
| RQ-6 | #252–#254 add closed-loop replay, live explorer headroom/path checks, confirmation planning guards, external SLO contradiction checks and explicit arrival-plan duration evidence; #255–#256 add partial-response trace and aggregate uncertainty guards. | Complete deterministic non-approval cases across all decision/reporting paths and audit the separation of observations from causal hypotheses; verify against degraded real generator/network evidence. |

## Order of operations

1. #252 through #256 have merged. Confirm the regular CI of the current
   code candidate 223312518e65d8876fc61cdb1c1e2149759126ad (four platform
   builds passed; integrated OS tests were pending at Lab 08 review).
   Run the full RQ-1 race workflow for the final exact candidate and
   retain both complete artifacts; a prior revision does not certify it.
2. Fix only failures tied to qualification. Record failing logs before any
   rerun. No threshold relaxation, silent retries or discarded experiments.
3. Pin the corrected release candidate and complete the remaining independent
   lab matrix. Existing [local lab evidence](RQ_LOCAL_LAB_EVIDENCE_2026_12_06.md)
   is historical and must not be relabeled as candidate evidence.
4. Audit the six RQ criteria against actual artifacts. Freeze runtime behavior
   and document supported scope, uncertainty, known limitations and installation
   and upgrade checks. Re-run candidate qualification if a relevant change
   invalidates prior evidence.
5. Only then publish a 1.0 tag/release and corresponding binaries. Do not
   replace required evidence with a version-number or changelog update.

No new product features are required for this sequence. The private
server addresses, credentials, raw traffic and logs stay outside Git.
