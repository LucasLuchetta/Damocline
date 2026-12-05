# Session Replay and Watchers — proposed post-core design

**Status:** proposed, not implemented. No evidence-level promotion. The
[Reliability Qualification milestone](RELIABILITY_QUALIFICATION.md) remains
the prerequisite for unrelated runtime feature work (ADR 0181). This proposal
extends roadmap A-01 through A-03 and A-08 through A-14; it does not close them.

## Product intent

Turn an authorized, recorded browser journey into a reviewable native HTTP
workload, establish a comparable baseline from saved evidence, and detect
regressions over time. The native Go engine remains the sole HTTP load
scheduler and measurement authority. Browser capture, visual replay and
synthetic HTTP execution are separate capabilities with different units.
Neither one recorded session nor one successful probe proves a population
mix, browser experience at scale or sustainable capacity.

## Delivery sequence

| Slice | Roadmap | Deliverable |
| --- | --- | --- |
| 1 | A-01, A-08 | Explicit local recording of one synthetic journey and a sanitized scenario draft |
| 2 | A-02, A-03 | Separate browser UX evidence and offline visual timeline |
| 3 | A-09 | Offline baseline creation from comparable, validated reports |
| 4 | A-10 | Deterministic offline regression evaluation |
| 5 | A-11 | Opt-in bounded scheduled journey checks |
| 6 | A-12, A-13 | Deploy-linked evidence and optional telemetry/investigation |
| 7 | A-14 | Integrated local dashboard and acceptance lab |

Once RQ permits implementation, start with a thin, tested recording-to-draft
slice, or the independent offline baseline/evaluation slice. No scheduler,
browser dependency, collector or hosted service is required for the offline
slice. Each slice has its own review and validation; no automatic migration
of existing scenarios or report semantics.

## Session recording and replay

The first capture is an explicit operator-driven recording in a temporary
browser context against a declared authorized origin. It is not an SDK
installed in production and does not silently record actual customers.
A future opt-in real-user capture would require a separate privacy, consent,
security, retention and overhead review.

- Collect bounded method, allowlisted/sanitized route templates, relative
  request and interaction timestamps, outcome metadata and event order.
  Exclude cross-origin assets by default; record excluded/unsupported events
  as coverage gaps. Do not persist raw HAR, bodies, query values, cookies,
  auth headers, storage state, form values or arbitrary DOM/text by default.
  Redact before persistence, including on error/cancellation; use explicit
  field allowlists rather than relying on a denylist or heuristic alone.
- Create an immutable local, versioned capture artifact with a capture ID,
  bounds, source and completeness summary. Apply restricted local storage,
  bounded retention, explicit deletion/export, strict input decoding and
  size checks. Never commit private captures.
- Compile a selected journey into a **draft** scenario v1 using the existing
  workflow validator. Distinguish sequential business steps from concurrent
  browser requests, retries, background polling and assets; do not flatten
  unsupported concurrency into a misleading timing model. Report unresolved
  dependencies and omitted events. Allow operator selection, assertions,
  think-time review, explicit provenance and independent identity setup.
- Reuse bounded response extraction, environment-backed credentials and
  synthetic identifiers. Block unresolved dynamic values, unsafe origins
  and writes by default. A fresh execution authorization, dry-run and the
  existing engine limits are required; importing or viewing sends no traffic.
  One browser session must never be cloned across VUs as authentication.
- Separate visual replay: use a sanitized local event timeline and optional
  masked snapshots, with no live navigation, script execution, raw HTML or
  network fetch on playback. Disable snapshots unless masking can be
  verified. Show gaps rather than reconstructing imaginary events.
  Browser timings and protocol-level measurements remain separately labeled.

Proposed CLI names (not implemented):
`session record`, `session list`, `session show`, `session replay`,
`session compile`, `session delete`. A compiled draft is never
automatically executed.

## Watchers

Begin with an offline evaluator over existing validated run/campaign evidence.
Do not implement always-on traffic or a new agent runtime first.

- A versioned watcher policy references an approved scenario/profile,
  baseline artifact digests, workload and environment descriptors, metric
  units, observation windows, minimum evidence, thresholds and repeat
  requirements. Use existing strict report readers and evidence-quality
  gates rather than trusting a stored PASS or an aggregate alone.
- Baselines use multiple independent comparable repetitions, explicit
  environment and target identity evidence, matching workload controls,
  load level, SLOs, observation boundaries and metric definitions. Record
  revision as a comparison dimension; an intended before/after revision
  change does not permit unrelated uncontrolled environment changes.
  Missing equivalence, stale evidence or insufficient repetitions is
  inconclusive. Store baseline revisions explicitly; never silently
  learn a degradation as the new normal.
- Evaluate request and completed-journey latency separately, error rate,
  useful journey throughput and optional recovery/resource observations.
  Capacity regression requires comparable capacity campaigns at matching
  tested levels, not a low-rate probe or extrapolation. A binding rate cap,
  generator saturation, missing telemetry or network degradation cannot be
  mislabeled as application capacity loss.
- Initial classifications: `NO_REGRESSION_DETECTED`, `REGRESSION_DETECTED`,
  `INSUFFICIENT_EVIDENCE`, `NOT_COMPARABLE`. Persist the policy, exact
  source artifact IDs, observed values, thresholds, quality exclusions and
  reasons; recompute offline. A screen is not a proof of stationarity or
  sustainable capacity. Predeclare repeat/alert thresholds and use
  repetition/block-level evidence where inference is claimed.
- Only after offline validation: opt-in scheduled read-only journey checks
  with per-target budgets, minimum interval, no overlapping runs, explicit
  authorization scope/expiry, timeouts, cancellation, backoff, kill switch
  and bounded local history. Restart is inert unless a valid explicit
  schedule and authorization are restored. No automatic stress tests,
  write traffic, deployment rollback or infrastructure changes.
- Deploy/revision metadata and optional host/application telemetry may
  correlate observations, not prove causality. Alert deduplication and
  recovery/hysteresis are explicit. Future optional AI explanations must
  reference evidence, label hypotheses and have no authority to generate
  traffic, modify code or approve capacity.

Proposed CLI names (not implemented):
`baseline create`, `baseline show`, `watcher evaluate`,
`watcher run`, `watcher status`, `watcher stop`. The evaluator and
dashboard remain local-first; scheduling and external notification are
optional. Reuse existing safety, scenario, report and campaign contracts.

## Acceptance evidence

| Controlled fixture | Required observation |
| --- | --- |
| Recorded synthetic navigation with auth, dynamic IDs and background requests | Draft maps reviewed business steps; excluded/unresolved events visible; independent server ledger reconciles execution |
| Secret markers in headers, queries, DOM, bodies, inputs and error paths | No marker in capture, draft, logs, export, screenshots or crash recovery artifacts; unsupported fields fail closed |
| Capture cancellation, oversized input and malformed event stream | Bounded resources, explicit incomplete outcome, no executable partial draft |
| Offline visual replay of untrusted content | No script execution, external fetch or live navigation |
| Stable repeated reports vs injected sustained latency/errors | Policy yields expected descriptive outcomes; repeat-based uncertainty and false alerts documented |
| Generator saturation, changed load/mix/host or insufficient repetitions | Not comparable or insufficient evidence; no target-capacity conclusion |
| Scheduled authorized loopback check and cancellation/expiry/restart | No overlap, writes, hidden traffic, or traffic outside valid scope; bounded history |
| Changed revision with known independent delay fixture | Evidence links revision and symptom without unsupported causal claims |

Run deterministic unit and integration fixtures, race/vet/build checks and
Windows/Linux validation where applicable. For higher evidence levels use
the RQ independent-reference, repetition and falsification protocol.
Production traffic, capture SDKs, distributed browser load, autonomous
remediation and hosted telemetry are explicitly outside this proposal.
