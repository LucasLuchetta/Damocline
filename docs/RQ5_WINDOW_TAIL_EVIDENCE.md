# RQ-5: Window latency-tail collection

Schema v41 introduces optional `windows[].latency_tail` descriptive evidence.
Each window carries separate request and completed-journey observations using
the corresponding configured p95 objective (journeys fall back to the request
objective when no distinct objective was configured). Each ledger records
threshold_ms, samples, exceedances, failures and cancelled.

Exceedance means strictly greater than the configured threshold, evaluated
using unrounded measured duration. Completed failure observations are counted
just as in the existing native percentile ledger; cancelled observations
are excluded from samples and recorded separately. No individual latencies,
identities, bodies or paths are added to the artifact. Empty windows have
zero samples, not a successful SLO.

The engine derives the counts before releasing its existing in-memory
durations. The window retains the existing completion-time assignment;
post-window drain work may be in the run totals but absent from the
observation windows. The counters do not establish delivery or success
rates for omitted or dropped work.

Offline validation requires consistent thresholds, counts and schema
provenance, and rejects partial window coverage. Historical reports and
reports with entirely absent optional evidence remain readable; absence
means unknown, not zero. Aggregate count validation cannot independently
reconstruct the original latency values or verify their authenticity.

This is descriptive instrumentation only, not a change to a capacity verdict.
Adjacent windows are not independent blocks; unequal-sized windows cannot
be silently used as equal-sized independent blocks. Any future block
analysis must specify sampling design, separation, equal sample counts,
cancellation and admission quality, and between-repetition dependence.
The experimental block-tail interval from PR #246 is deliberately not
invoked by the engine or the capacity assessor.

Validation: deterministic threshold/cancellation and tampering tests,
plus the existing late SLO breach integration fixture checking that
each emitted window has threshold-specific counts. Hosted CI is required
before calling this implementation validated.
