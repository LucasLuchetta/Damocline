# CI stability and flake ledger

CI must separate a real regression from an intermittent test. A red run on
`master` is treated as a regression until a ledger entry below explains it.

## Rules

- A timing-sensitive test must not fail because a loaded host ran it slowly.
  Use controlled delays with margin, fake clocks or sleeps through test
  hooks, statistical tolerances justified by the sample size, and fixed seeds.
- Fixing a flake never weakens what the test verifies and never changes a
  production threshold. When the root cause is a product bug, fix the product.
- Retrying a failed test is not a fix. The only accepted retry is the
  documented hosted-Windows calibration retry in `ci.yml` (ADR 0152), which
  keeps both artifacts.

## Repeated runs

`.github/workflows/flake-hunt.yml` runs nightly and on demand
(`workflow_dispatch`, input `count`, default 5). It repeats
`internal/engine`, `internal/campaign`, `internal/arrivalcampaign`,
`internal/cli` and `internal/generatorhealth` with `-count=N` on Linux and
Windows and uploads the logs of any failing package as an artifact.

For the full RQ-1 race criterion, manually dispatch
`.github/workflows/rq1-race-qualification.yml` on the intended master revision.
The workflow also starts when its definition changes on `master`, so the
merged revision is qualified once without a manual dispatch. Subsequent
candidate revisions still require an exact-commit manual run.
It runs `go test -race -count=3 -timeout=100m -json ./...` on Linux and Windows
with fail-fast disabled. The artifacts retain the exact commit, Go version,
CGO/OS/architecture and JSON test event stream even on failure. No retry or
partial green run qualifies the criterion. This workflow is separate from the
nightly focused flake hunt and does not replace the twenty consecutive full
master CI runs or establish representative application capacity.

Locally:

```sh
for i in 1 2 3 4 5; do go test ./... -count=1 || echo "run $i failed"; done
```

## Flake ledger

| Test | Seen | Root cause | Fix | PR |
| --- | --- | --- | --- | --- |
| `internal/cli` `TestCapacityRecoveryGateWaitsForBaseline` | CI master, 1 run | The gate added real `time.Since` around a faked probe to the reported wait, so `Waited` was `1m0.000000901s` instead of `1m0s` on a slow runner. | Clock injected through the `capacityRecoveryNow` test hook; tests freeze it. Production behaviour unchanged. | this PR |
| `internal/campaign` `TestClosedAndOpenCampaignsMeasureSpikeAndRecoveryAgainstControlledServer/open-arrival` | CI master, 9 runs | A 450 ms saturated delay with 30 workers left little headroom; host stalls exhausted the pool, so the spike ended `INCONCLUSIVE` instead of an observed `FAIL`. | 300 ms delay (still 2.5x the SLO) and 50 workers; 2.5 s windows. | `80583ff`, `63d141f` (before this PR) |
| `internal/campaign` `TestNativeEngineCampaignRecordsStableLoopbackWindows` | CI master, 2 runs | One-second windows held too few samples on a loaded host, so a window fell under the stability minimum and the campaign ended `INCONCLUSIVE`. | Wider windows and stall tolerance. | `63d141f` (before this PR) |
| `internal/cli` `TestExtendedCampaignGuardrailStopIsGeneratorLimitedAndAuditable` | CI master, 2 runs | Product bug: a generator guardrail abort that also had invalid delivery lost its `GENERATOR_LIMITED` abort reason. | Product fix preserving the guardrail abort. | `cf6ae75` (before this PR) |
| `internal/cli` `TestAuditConsumesSelfCalibratedCampaign` | Local full suite under load, 1 run | The second trial ended `NON_STATIONARY`: with 4 closed-loop users, a host stall in one window trips the default drift screen (most likely the 20% throughput-drop limit; the p95 screen already had a 100 ms floor). The test checks that audit consumes the calibration, not drift detection. | Campaign in the test sets `--stability-max-throughput-drop-percent 60`; drift detection stays covered in `internal/campaign`. | this PR |
| `internal/engine` `TestNativeEngineMatchesReferenceWorkloadProfileMatrix`, `TestArrivalProfilesFollowConfiguredWeights` | Suspected | Not reproduced: 25 repetitions each with `-race` while a full `go test ./...` ran in parallel all passed; no failure in the recent master history. | None; watched by the nightly flake hunt. | - |
| `internal/campaign` `TestStartupTransientFailsShortWarmupButSettlesWithWindowedWarmup/settled warm-up` | Hosted Windows #610 failed once; #617 passed | Root cause not confirmed. The test runs three real-time campaigns in parallel, and failure output previously logged only trial 1, hiding later settling assessments. | The hosted retry showed the second trial's request p95 at 65.427 ms but a journey p95 window at 130.956 ms, exceeding the fixture's same 120 ms journey limit. That unrelated journey objective caused the observation failure. Keep the request p95 limit at 120 ms to catch the transient, set a separate 250 ms journey limit for this one-step fixture, run subtests serially, and log per-phase metrics/windows. The original #610 root cause remains unconfirmed. | pending |
| `internal/capacitye2e` `TestCapacityExtendedProtocolFindsKnownCapacityEndToEnd`; `internal/cli` `TestRequireSelfCalibrationBlocksMismatchedWorkloadAndLevel` | Local, 1 of 7 full runs | Not explained yet. Both failed in the one local run during which the worktree was rebased, so source files changed under the running suite; audit ended `INSUFFICIENT_EVIDENCE` and a self-calibration level failed. Neither failed in 6 other full runs (including 2 run in parallel with another suite). | Open; watched by the nightly flake hunt. | - |

| `internal/campaign` `TestStartupTransientFailsShortWarmupButSettlesWithWindowedWarmup/settled warm-up` | Hosted Windows #649 and the subsequent #248 run | Root cause remains unconfirmed. The latter run passed request objectives but its four 2.5s windows completed 183, 185, 109 and 166 requests; the 41.1% trough triggered non-stationarity. | Run regular Windows CI package tests serially (`-p=1 -count=1`) without retries or threshold changes; this removes concurrent test-package contention as one possible contributor. The separate full parallel RQ-1 race qualification is unchanged; new CI and race results are required. | #248 |

Not flakes: one master failure was a formatting check (`go fmt` diff), and
cancelled runs were superseded pushes.

## 2026-12-06 baseline verification

Master `1352edc88af8e02b2216c57fe3a396399640ac2f` passed all six jobs in [CI run 47701389667](https://github.com/LucasLuchetta/Damocline/actions/runs/47701389667). The operator reported 40/40 packages and 9/9 Local CI stages on Windows. This is conventional CI evidence, not closure of the repeated-race or flake qualification criteria. The RQ-5/RQ-6 candidate requires its own exact-revision validation.
