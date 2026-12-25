# Campaign evidence audit (offline)

This feature joins G0 evidence accounting, G2 window/drift screening and G3
interpretation without implying that an external application's user capacity
has been certified. It does **not** change the native Go load generator or
raise any traffic ceilings.

## What is replayed

`damocline audit` reads an existing bounded campaign JSON and **sends no
requests**. It rechecks the supported campaign structure, each recorded
stage's delivery classification, the observation-window drift classification,
and the measurement quality recomputed from the saved report. Stale or altered
stage labels and self-declared positive quality are flagged as
`INVALID_EVIDENCE`. Missing telemetry is not filled in or treated as zero.

Closed-loop campaign schema v15 optionally records workload source identity: source kind, exact bounded source-file SHA-256, and semantic workload fingerprint (plus logical profile name/schema where applicable). Offline validation rejects malformed source descriptors and semantic fingerprints that differ from any recorded phase. Profile verification checks whether a saved profile still has the exact bytes recorded at run time; historical campaigns report that identity as not recorded. Hashes are unkeyed and do not authenticate authorship, capture environment-backed values, or attest target state.

Schema v14 also records the objective contract before traffic: aggregate and per-workflow journey p95/error limits, minimum samples,
window coverage for journeys, steps, and configured workflows, a 100%
started-work completion ratio, and zero dropped arrivals. The offline audit checks those declarations against each required
phase and its saved window ledger. Older campaign schemas remain readable but
do not claim to carry this predeclared contract. Automatic window sizing is
recorded explicitly as `AUTO_PER_PHASE`; the realized phase window durations
remain in each run report.

The audit distinguishes:

- `OBSERVED_PASS_ONLY`: recorded required stages passed their stated SLOs,
  but this is not an endorsed capacity or generator equivalence conclusion.
- `OBSERVED_FAIL`: a configured objective was observed to fail; it is not
  proof that the application, rather than the generator, was the bottleneck.
- `INCONCLUSIVE`: incomplete phases, invalid delivery, unsupported evidence
  or unstable windows prevent a clean observed limit.
- `INVALID_EVIDENCE`: malformed or internally contradictory persisted
  evidence, including fabricated or stale stage/quality labels.

Schema-v14 campaign results retain one aggregate request p95 per completed
observation trial and summarize those repeat-level values with the median, MAD,
and a descriptive median +/- 3 MAD band. The offline audit recomputes these
fields from saved phases. The robust summary is emitted only when at least two
observation trials completed; an incomplete campaign with one completed phase
does not imply zero spread. This is an outlier/spread summary over 2–5 trials,
not a confidence interval. It does not treat requests inside a trial as
independent experiments, account for dependence between sequential trials, or
test stationarity; those statistical methods remain open work.

The terminal audit calls these repeated phases observations; it does not assert
that they are independent. With one completed observation, it prints that
single result and says the robust summary is unavailable. The offline audit
recomputes schema-v14 robust fields before checking the persisted summary, so
valid saved summaries remain `MATCHED` while altered values remain invalid.

Recomputed quality `LIMITED` remains visible *separately* from the
observational verdict. Only the separately validated loopback calibration
owns the current positive generator measurement envelope. For a specific
business-demand check, pass `--peak-users` (and optional growth and reserve
percentages) to `audit`. The combined JSON assessment contains the observed
audit and demand plan in one artifact, including the original peak/growth/reserve
inputs; `plan` remains available for a standalone demand check. `--report-out FILE.md` writes executive and technical sections from that same assessment and
records an offline replay command pinned to both each source campaign's
decoded evidence ID and exact file-byte SHA-256. You can pin an audit explicitly
with repeated `--expect-evidence-id sha256:<64-hex>` and
`--expect-campaign-file-sha256 sha256:<64-hex>` flags, one of each per
`--campaign` in argument order. Assessment schema v6 and collection schema v5
also record the auditor version and exact executable SHA-256. Generated replay
commands pass `--expect-auditor-sha256`; a different executable is rejected
before campaign files are read or outputs are written. This lets reviewers see
which implementation produced the assessment and reproduce it with the same
binary. The audit hashes the same bounded campaign byte buffer it decodes, then
stops before writing assessment outputs if any expected digest differs.
The decoded evidence ID identifies the normalized fields interpreted by this
auditor; the file hash also covers whitespace and fields unknown to this
reader. Campaign and executable hashes are unkeyed digests, not signatures,
immutable storage, or proof of who built or produced the evidence. If the exact
auditor binary is unavailable later, reviewers can still inspect the recorded
version and digest but cannot satisfy the generated exact-binary replay check.

The Markdown report body does not include the report's local output path, so
changing `--report-out` does not change its contents. Given the same source
campaign path and bytes, auditor binary, and demand inputs, replay produces
byte-identical Markdown. The source path remains in the offline replay command;
reports may contain private paths, target origins, or scenario labels and should
remain with the local evidence.

### Executive HTML report

`--html-out FILE.html` (single campaign) writes a self-contained, offline HTML
page from the same assessment for non-specialist readers (ADR 0173). It shows
requested demand against the highest approved level in modeled active users,
inline SVG charts of request p95, successful requests/s and error rate against
load and the predeclared objectives, a plain-language conclusion, the next
decision, separately labeled measured facts, hypotheses and unknowns, evidence
quality, decision blockers with remediation, limitations and the replay command
with digests. Single-campaign audits never approve a capacity level. Even a
legacy `GOAL_MET_UNDER_TESTED_CONDITIONS` label cannot authorize sizing.
INSUFFICIENT_EVIDENCE and INVALID_EVIDENCE are shown prominently; the separate
[sealed RQ-5 assessment](RQ5_SEALED_PROTOCOL.md) is required for conditional support. `--explore-file explore.json`
(optionally pinned with `--expect-explore-file-sha256`) adds exploration probes
of the same scenario and target, labeled exploratory. `--actions-per-user-minute`
adds a declared people estimate labeled as an assumption. The page has no
scripts or external resources, supports light, dark and print, is deterministic,
and is created with mode 0600 without overwriting an existing file.

```powershell
damocline audit --campaign .damocline/campaign.json --peak-users 8 --html-out .damocline/capacity.html --explore-file .damocline/explore.json
```

Each assessment includes a SHA-256 digest of the normalized, schema-decoded
campaign evidence, a separate SHA-256 digest of the exact source file bytes,
and a digest of each reviewed phase report, the workload fingerprint
recorded by each run, target, timestamps and observation durations, the sum of required phase durations,
observed levels, workflow failures visible in observation evidence, and known
unknowns. These digests identify the evidence fields interpreted by this
auditor; they do not authenticate who produced it or protect it from
replacement. Confidence
is explicitly `NOT_ESTABLISHED`: current conditional intervals assume IID
observations and do not establish dependence-aware confidence. Demand is not
extrapolated into untested workload levels.

The audit also summarizes the declared workload revision, application revision,
and environment across every non-warm-up phase. `CONSISTENT` means those saved
labels match within this campaign; `UNKNOWN` means one or more required phases
lacks a label; `CHANGED` means a label changes between phases and makes the
campaign inconclusive. These declarations are not independently authenticated.
Campaign collections require the labels to be present and match across every
level before they report an aggregate tested boundary. When that check fails,
each level's audit remains visible and the collection is `NOT_COMPARABLE`.

Open-arrival `goal` assessments apply the same declared-identity rule across
every non-warm-up phase. Missing labels remain `UNKNOWN`, and changed labels
cannot produce a positive exact-target result. The generated replay command
pins both the exact source campaign bytes and the auditor executable SHA-256;
each mismatch is rejected before output files are written. These hashes are
unkeyed change identifiers, not signatures or proof of build origin. The
auditor pin is supported for open-arrival campaign assessments, whose JSON and
Markdown output records the auditor version and executable digest. Older
campaigns without phase identity remain readable but cannot establish that
identity.

`workflow_breaches` identifies each trial, required phase, tested VU level,
workflow, breached p95/error objective, and observed values. A failure count
inside the configured error budget is not labeled a breach. These observations
describe which workflow metric crossed an SLO; they do not establish a root
cause. Invalid evidence suppresses workflow-breach details.

The Markdown report records phase-level controls, source and phase evidence
IDs, observation statistics, confidence limits and a replay command. It includes
the target origin and may contain private scenario labels, so keep it with local
reports. It does not embed the full scenario or credentials. Preserve the private
profile and use `campaign profile verify` to check its exact file-byte identity
and phase controls against the saved campaign before rerunning the workload.
Older campaigns cannot establish exact source-byte identity. The generated replay command verifies
both campaign digests before it recomputes the assessment; this catches
changes to interpreted fields and any change to source bytes, but does not
authenticate their origin.

To inspect separately recorded campaigns at multiple active-workload levels,
repeat `--campaign`:

```powershell
damocline audit --campaign reports/campaign-2-vus.json --campaign reports/campaign-4-vus.json --campaign reports/campaign-8-vus.json --peak-users 4 --out reports/level-assessment.json
```

The collection retains a full audit, semantic evidence ID, and exact source
file-byte SHA-256 for each level. It
aggregates pass/fail observations only when all campaigns have the same
non-empty workload fingerprint, target, environment and application/workload
revisions, SLOs, timing, request controls, phase schedule and repeat count;
the configured spike proportion must also match. This is a match of declared
conditions, not proof of physical host identity or actual demand equivalence.
Missing or pre-schema-v14 fingerprints/connection policy, absent workload,
application or environment revisions, or any changed control yield
`NOT_COMPARABLE`, while the individual level audits remain available. Patterns
such as `PASS_BELOW_FAIL`, `NO_FAILURE_OBSERVED`, and `NON_MONOTONIC` describe
only recorded outcomes. A pass at a higher level after a failure at a lower
level is labeled `NON_MONOTONIC`; the tool will not infer a capacity threshold.
A demand target still requires a campaign at its exact
calculated level and is never interpolated from neighboring campaigns.

The human and JSON outputs expose `scenario_identity_consistency` separately
from generator-environment consistency. `CONSISTENT` includes the shared
workload revision, application revision, and declared environment in the
collection summary; `UNKNOWN` or `CHANGED` prevents level aggregation and is
shown with the individual level evidence. This status makes the comparison
decision explicit rather than changing the declaration's trust level.

The collection also records generator-environment consistency across every
required phase and tested level. It compares the path-free runner identity
(OS, architecture, Go version and source/build identity), logical CPU count,
GOMAXPROCS, effective CPU capacity, and the source used to determine that
capacity. Missing or unavailable identity/capacity, or a change between phases
or levels, makes the collection `NOT_COMPARABLE`; each level's offline audit
remains available. These fields describe the generator process and its observed
CPU entitlement. They do not attest the physical host, host model, operating
system image, target identity, or environment authenticity.

The collection also reports the highest passing tested level and first failing
tested level as separate observations. `upper_bound_state` is
`BRACKETED_BY_TESTED_LEVELS` only for a monotonic pass-below-fail pattern;
when all tested levels pass, the upper bound remains `UNKNOWN`. A
non-monotonic pattern is labeled `NON_MONOTONIC_UNKNOWN`. These labels describe
the tested points and do not claim that every level between them was tested or
that the application has a universal capacity ceiling.

A campaign that stops at its first failing required phase can still contribute
that observed failure. The audit replays the terminal trial against the exact
planned phase prefix; unrun recovery or later phases are not filled in. An
incomplete or aborted level is inconclusive unless its saved terminal evidence
supports a specific observed SLO failure.

Collection input is bounded to 20 files, 16 MiB per campaign, and 64 MiB total.
This command is offline and never sends traffic.

The machine-readable assessment also keeps three dimensions separate:
measurement evidence (`LIMITED`, `INVALID`, or `CONTROLLED_ENVELOPE_ONLY`),
workload representativeness (`NOT_ASSESSED`, `DECLARED_UNVERIFIED`, or
`INCONSISTENT_DECLARATION`), and decision confidence (`NOT_ESTABLISHED` unless
the evidence itself is invalid). A profile-mix label is only a declaration;
it does not independently verify real demand. `CONTROLLED_ENVELOPE_ONLY` is a
measurement-envelope status, not a statistical confidence interval. It does
not make an unrepresentative workload representative or create decision
confidence.

## Stricter observation window screen

The G2 coarse screen now inspects **each** complete observation window rather
than only the first and last. For runs with named steps or weighted journeys
it also checks every named step/profile separately. A single minority
workflow can no longer conceal a large transient regression behind a stable
aggregate. Every named series needs the configured minimum number of samples
in each window for this **coarse** screen; schema v5 records that minimum and
bounds it to 20-100000, while historical campaign schemas use 20. Otherwise
the screen is `INSUFFICIENT_WINDOWS`.

A latency p95 increase over both the saved percentage and absolute thresholds,
or throughput loss over the saved percentage threshold compared with the first
window, triggers `NON_STATIONARY`. Schema-v5 policies bound the p95 percentage
to (0,100], the absolute threshold to 0-10000 ms and throughput decrease to
(0,100]. Defaults remain 20% and 5 ms for p95 and 20% for throughput. The
offline reader recomputes classifications using the saved policy. These are
provisional heuristic guardrails, not a statistical stationarity test,
confidence interval or guaranteed detection threshold. Short or uneven
workloads may become inconclusive, intentionally.

## Windows PowerShell validation

After checking out the PR branch in a separate worktree or clean checkout:

```powershell
go version
New-Item -ItemType Directory -Force .damocline | Out-Null
go test ./internal/campaign ./internal/capacityplan ./internal/cli
go test -race ./...
go vet ./...
go build -o .damocline/damocline-audit.exe ./cmd/damocline

# Local fixture only; no production traffic:
go test ./internal/campaign -run 'TestStability' -v
go test ./internal/capacityplan -run 'TestAuditCampaign' -v

# Review an existing campaign report without contacting its target:
.\.damocline\damocline-audit.exe audit --campaign .damocline\reports\campaign.json --peak-users 8 --out .damocline\reports\campaign-assessment.json
```

To preview a new bounded campaign without generating traffic:

```powershell
.\.damocline\damocline-audit.exe campaign --config examples/local-smoke.json --warmup 0s --observation 10s --recovery 10s --repeats 2 --dry-run
```

The original `examples/local-smoke.json` is intentionally tiny (2 VUs,
5 max RPS). At that rate, a 2.5-second campaign window cannot reach the
required 20 samples: `INSUFFICIENT_WINDOWS` and an early
`INCONCLUSIVE` result are **expected**, even for 51/51 successful HTTP
requests. The smoke scenario remains useful for proving the transport path.

For a local-only campaign capable of filling observation windows, use the
separate `examples/local-campaign-audit.json` scenario. It uses 8 synthetic
actors with 300ms pauses, 60 max RPS, GET-only traffic to loopback. Its actual
request count is host-dependent and **not guaranteed**; inspect the windows
if an observation is inconclusive. In two PowerShell sessions:

```powershell
# Session A: disposable localhost reference; stop with Ctrl+C.
py -m http.server 18080 --bind 127.0.0.1

# Session B: run from the repository root. No manually named .exe needed.
New-Item -ItemType Directory -Force .damocline/reports | Out-Null
go run ./cmd/damocline campaign --config examples/local-campaign-audit.json --warmup 0s --observation 10s --recovery 10s --repeats 2 --authorized --out .damocline/reports/campaign.json
go run ./cmd/damocline audit --campaign .damocline/reports/campaign.json --out .damocline/reports/audit.json
```

The report's `PASS_OBSERVED` and the audit's `OBSERVED_PASS_ONLY`
describe synthetic localhost observations, **not** verified application
capacity. `LIMITED` remains the expected measurement-quality level for
ordinary runs. If the server has limited capacity or a Windows security tool
interferes, the audit may still be inconclusive.

The local scenario example is a **preview**, not a validated sustained test.
For an actual campaign, use a disposable or staging application that you own,
confirm the read-only routes, set up realistic independent identities, observe
the generator and the server separately, and explicitly pass `--authorized`.
Do not use production as the initial target.

See [G0 status](G0_STATUS.md), [roadmap](ROADMAP.md),
[measurement model](METRICS.md), and [scientific foundations](SCIENTIFIC_FOUNDATIONS.md).
