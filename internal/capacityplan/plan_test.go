package capacityplan

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/appmetrics"
	"github.com/LucasLuchetta/Damocline/internal/calibration"
	"github.com/LucasLuchetta/Damocline/internal/campaign"
	"github.com/LucasLuchetta/Damocline/internal/capacitygoal"
	"github.com/LucasLuchetta/Damocline/internal/config"
	"github.com/LucasLuchetta/Damocline/internal/generatorhealth"
	"github.com/LucasLuchetta/Damocline/internal/report"
)

func TestReadCampaignRejectsDuplicateJSONKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "campaign.json")
	data := []byte(`{"schema_version":1,"schema_\u0076ersion":1}`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCampaign(path); err == nil {
		t.Fatal("campaign with duplicate JSON keys was accepted")
	}
}

func TestReadCampaignRequiresPersistedTopLevelEvidence(t *testing.T) {
	valid, err := json.Marshal(auditFixture())
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(valid, &root); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"started_at", "warmup", "trials", "execution_state", "cooldown"} {
		t.Run("missing_"+field, func(t *testing.T) {
			candidate := make(map[string]json.RawMessage, len(root))
			for key, value := range root {
				candidate[key] = value
			}
			delete(candidate, field)
			writeCampaignAndAssertRejected(t, candidate)
		})
	}
	for _, value := range []string{`null`, `"not-a-timestamp"`, `""`} {
		t.Run("invalid_started_at_"+strings.Trim(value, `"`), func(t *testing.T) {
			candidate := make(map[string]json.RawMessage, len(root))
			for key, raw := range root {
				candidate[key] = raw
			}
			candidate["started_at"] = json.RawMessage(value)
			writeCampaignAndAssertRejected(t, candidate)
		})
	}
	t.Run("null_execution_state", func(t *testing.T) {
		root["execution_state"] = json.RawMessage("null")
		writeCampaignAndAssertRejected(t, root)
	})
}

func TestReadCampaignRequiresValidStartTimestampFromSchemaV5(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "campaigns", "schema-v4.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	root["schema_version"] = json.RawMessage(`5`)
	for name, timestamp := range map[string]string{"empty": `""`, "invalid": `"yesterday"`, "null": `null`} {
		t.Run(name, func(t *testing.T) {
			candidate := make(map[string]json.RawMessage, len(root))
			for key, value := range root {
				candidate[key] = value
			}
			candidate["started_at"] = json.RawMessage(timestamp)
			writeCampaignAndAssertRejected(t, candidate)
		})
	}
	root["started_at"] = json.RawMessage(`"2026-01-02T03:04:05Z"`)
	writeCampaignAndAssertAccepted(t, root)
}

func TestReadCampaignRequiresPersistedNestedTrialAndPhaseEvidence(t *testing.T) {
	valid, err := json.Marshal(auditFixture())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(map[string]json.RawMessage) error
	}{
		{name: "trial_number", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignTrial(root, func(trial map[string]json.RawMessage) { delete(trial, "number") })
		}},
		{name: "trial_run_id", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignTrial(root, func(trial map[string]json.RawMessage) { delete(trial, "run_id") })
		}},
		{name: "trial_run_id_null", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignTrial(root, func(trial map[string]json.RawMessage) { trial["run_id"] = json.RawMessage("null") })
		}},
		{name: "trial_phases", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignTrial(root, func(trial map[string]json.RawMessage) { delete(trial, "phases") })
		}},
		{name: "trial_phases_null", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignTrial(root, func(trial map[string]json.RawMessage) { trial["phases"] = json.RawMessage(`null`) })
		}},
		{name: "trial_outcome", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignTrial(root, func(trial map[string]json.RawMessage) { delete(trial, "outcome") })
		}},
		{name: "phase_name", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignPhase(root, func(phase map[string]json.RawMessage) { delete(phase, "name") })
		}},
		{name: "phase_evidence_state", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignPhase(root, func(phase map[string]json.RawMessage) { delete(phase, "evidence_state") })
		}},
		{name: "phase_evidence_state_null", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignPhase(root, func(phase map[string]json.RawMessage) { phase["evidence_state"] = json.RawMessage("null") })
		}},
		{name: "phase_run", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignPhase(root, func(phase map[string]json.RawMessage) { delete(phase, "run") })
		}},
		{name: "phase_run_null", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignPhase(root, func(phase map[string]json.RawMessage) { phase["run"] = json.RawMessage(`null`) })
		}},
		{name: "embedded_run_schema", mutate: func(root map[string]json.RawMessage) error {
			return mutateCampaignPhaseRun(root, func(run map[string]json.RawMessage) { delete(run, "schema_version") })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var root map[string]json.RawMessage
			if err := json.Unmarshal(valid, &root); err != nil {
				t.Fatal(err)
			}
			if err := tc.mutate(root); err != nil {
				t.Fatal(err)
			}
			writeCampaignAndAssertRejected(t, root)
		})
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(valid, &root); err != nil {
		t.Fatal(err)
	}
	var trials []json.RawMessage
	if err := json.Unmarshal(root["trials"], &trials); err != nil {
		t.Fatal(err)
	}
	var pending map[string]json.RawMessage
	if err := json.Unmarshal(trials[0], &pending); err != nil {
		t.Fatal(err)
	}
	var phases []json.RawMessage
	if err := json.Unmarshal(pending["phases"], &phases); err != nil {
		t.Fatal(err)
	}
	var phase map[string]json.RawMessage
	if err := json.Unmarshal(phases[0], &phase); err != nil {
		t.Fatal(err)
	}
	delete(phase, "run")
	phases[0], _ = json.Marshal(phase)
	pending["phases"], _ = json.Marshal(phases)
	root["pending_trial"], _ = json.Marshal(pending)
	writeCampaignAndAssertRejected(t, root)
}

func mutateCampaignTrial(root map[string]json.RawMessage, mutate func(map[string]json.RawMessage)) error {
	var trials []json.RawMessage
	if err := json.Unmarshal(root["trials"], &trials); err != nil {
		return err
	}
	var trial map[string]json.RawMessage
	if err := json.Unmarshal(trials[0], &trial); err != nil {
		return err
	}
	mutate(trial)
	trials[0], _ = json.Marshal(trial)
	root["trials"], _ = json.Marshal(trials)
	return nil
}

func mutateCampaignPhase(root map[string]json.RawMessage, mutate func(map[string]json.RawMessage)) error {
	return mutateCampaignTrial(root, func(trial map[string]json.RawMessage) {
		var phases []json.RawMessage
		if err := json.Unmarshal(trial["phases"], &phases); err != nil {
			return
		}
		var phase map[string]json.RawMessage
		if err := json.Unmarshal(phases[0], &phase); err != nil {
			return
		}
		mutate(phase)
		phases[0], _ = json.Marshal(phase)
		trial["phases"], _ = json.Marshal(phases)
	})
}

func mutateCampaignPhaseRun(root map[string]json.RawMessage, mutate func(map[string]json.RawMessage)) error {
	return mutateCampaignPhase(root, func(phase map[string]json.RawMessage) {
		var run map[string]json.RawMessage
		if err := json.Unmarshal(phase["run"], &run); err != nil {
			return
		}
		mutate(run)
		phase["run"], _ = json.Marshal(run)
	})
}

func writeCampaignAndAssertRejected(t *testing.T, fields map[string]json.RawMessage) {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "campaign.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCampaign(path); err == nil {
		t.Fatal("campaign with missing or malformed required evidence was accepted")
	}
}

func writeCampaignAndAssertAccepted(t *testing.T, fields map[string]json.RawMessage) {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "campaign.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCampaign(path); err != nil {
		t.Fatalf("campaign with valid required evidence was rejected: %v", err)
	}
}

func TestReadCampaignRejectsMissingEmbeddedRunCounters(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "campaigns", "schema-v4.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	trials := root["trials"].([]any)
	trial := trials[0].(map[string]any)
	phases := trial["phases"].([]any)
	phase := phases[0].(map[string]any)
	run := phase["run"].(map[string]any)
	metrics := run["metrics"].(map[string]any)
	delete(metrics, "total")
	encoded, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "missing-run-counter.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCampaign(path); err == nil || !strings.Contains(err.Error(), "absence cannot be interpreted as zero") {
		t.Fatalf("missing embedded run counter was not rejected as unknown: %v", err)
	}
}

func TestHistoricalCampaignFixturesRemainReadableAndAuditable(t *testing.T) {
	for _, version := range []int{2, 4} {
		t.Run(fmt.Sprintf("schema_v%d", version), func(t *testing.T) {
			path := filepath.Join("testdata", "campaigns", fmt.Sprintf("schema-v%d.json", version))
			evidence, digest, err := ReadCampaignWithFileSHA256(path)
			if err != nil {
				t.Fatalf("read historical fixture: %v", err)
			}
			if evidence.SchemaVersion != version {
				t.Fatalf("fixture schema = %d, want %d", evidence.SchemaVersion, version)
			}
			if !strings.HasPrefix(digest, "sha256:") || len(digest) != len("sha256:")+64 {
				t.Fatalf("invalid exact source digest %q", digest)
			}
			if err := ValidateSavedCampaign(evidence); err != nil {
				t.Fatalf("historical campaign no longer validates: %v", err)
			}
			audit := AuditCampaign(evidence)
			wantSpread := "MATCHED"
			if version == 2 {
				wantSpread = "NOT_RECORDED"
			}
			if audit.State != "INCONCLUSIVE" || audit.SpreadConsistency != wantSpread {
				t.Fatalf("historical campaign audit changed: state=%s spread=%s findings=%v", audit.State, audit.SpreadConsistency, audit.Findings)
			}
			if audit.ObservationSpread == nil || audit.ObservationSpread.Runs != 2 {
				t.Fatalf("observation evidence was not recomputed: %+v", audit.ObservationSpread)
			}
			for _, altered := range []string{"UNKNOWN", "NON_STATIONARY"} {
				candidate := evidence
				candidate.Trials = append([]campaign.Trial(nil), evidence.Trials...)
				candidate.Trials[0].Phases = append([]campaign.Phase(nil), evidence.Trials[0].Phases...)
				candidate.Trials[0].Phases[0].Stability = altered
				if err := ValidateSavedCampaign(candidate); err == nil {
					t.Fatalf("historical PASS accepted altered observation stability %q", altered)
				}
			}
			if version == 2 {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var artifact map[string]json.RawMessage
				if err := json.Unmarshal(data, &artifact); err != nil {
					t.Fatal(err)
				}
				var spread map[string]json.RawMessage
				if err := json.Unmarshal(artifact["observation_variability"], &spread); err != nil {
					t.Fatal(err)
				}
				delete(spread, "successful_journeys_min_per_second")
				delete(spread, "successful_journeys_max_per_second")
				artifact["observation_variability"], err = json.Marshal(spread)
				if err != nil {
					t.Fatal(err)
				}
				missingPath := filepath.Join(t.TempDir(), "schema-v2-missing-journey-throughput.json")
				missingData, err := json.Marshal(artifact)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(missingPath, missingData, 0o600); err != nil {
					t.Fatal(err)
				}
				missing, err := ReadCampaign(missingPath)
				if err != nil {
					t.Fatal(err)
				}
				missingAudit := AuditCampaign(missing)
				if missingAudit.State != "INCONCLUSIVE" || missingAudit.SpreadConsistency != "NOT_RECORDED" {
					t.Fatalf("missing legacy throughput was inferred as zero: state=%s spread=%s", missingAudit.State, missingAudit.SpreadConsistency)
				}
			}
		})
	}
}

func TestHistoricalPartialFailureFixturesRemainReadableAndAuditable(t *testing.T) {
	for _, version := range []int{2, 4} {
		t.Run(fmt.Sprintf("schema_v%d", version), func(t *testing.T) {
			path := filepath.Join("testdata", "campaigns", fmt.Sprintf("schema-v%d.json", version))
			evidence, err := ReadCampaign(path)
			if err != nil {
				t.Fatalf("read historical fixture: %v", err)
			}
			evidence.Outcome = "FAIL"
			last := &evidence.Trials[len(evidence.Trials)-1]
			last.Outcome = "FAIL"
			last.Phases = append([]campaign.Phase(nil), last.Phases[:1]...)
			last.Phases[0].Run.Outcome = "FAIL"
			last.Phases[0].EvidenceState = "FAIL_OBSERVED"
			evidence.ObservationVariability = nil

			if err := ValidateSavedCampaign(evidence); err != nil {
				t.Fatalf("valid historical partial failure rejected: %v", err)
			}
			audit := AuditCampaign(evidence)
			if audit.State == "INVALID_EVIDENCE" {
				t.Fatalf("historical partial failure became invalid evidence: %v", audit.Findings)
			}
		})
	}
}

func TestCampaignAuditValidatesAndCapsAttachedApplicationMetrics(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	finish := time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC).Format(time.RFC3339Nano)
	metrics := make([]appmetrics.Sample, appmetricsMaxTestMetrics)
	for i := range metrics {
		metrics[i] = appmetrics.Sample{Name: strings.Repeat("m", 120) + fmt.Sprintf("%08d", i), Value: 1}
	}
	makeTimeline := func() appmetrics.Timeline {
		samples := make([]appmetrics.TimedSample, 220)
		for i := range samples {
			samples[i] = appmetrics.TimedSample{StartedAt: start, FinishedAt: start, Samples: metrics}
		}
		return appmetrics.Timeline{SchemaVersion: appmetrics.TimelineSchemaVersion, Source: "http://127.0.0.1", Interval: "10s",
			StartedAt: start, FinishedAt: finish, Samples: samples, Note: "test"}
	}
	evidence := campaign.Result{Trials: []campaign.Trial{{Phases: []campaign.Phase{{Name: "observation", Run: report.Result{
		SchemaVersion: report.CurrentSchemaVersion, GeneratorIdentity: report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: strings.Repeat("a", 40)}, ApplicationMetrics: func() *appmetrics.Timeline { x := makeTimeline(); return &x }(),
	}}, {Name: "recovery", Run: report.Result{
		SchemaVersion: report.CurrentSchemaVersion, GeneratorIdentity: report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: strings.Repeat("a", 40)}, ApplicationMetrics: func() *appmetrics.Timeline { x := makeTimeline(); return &x }(),
	}}}}}}
	if err := validateApplicationMetrics(evidence); err == nil || !strings.Contains(err.Error(), "exceed 4194304 bytes") {
		t.Fatalf("campaign-wide metric sample budget was not enforced: %v", err)
	}
	evidence.Trials[0].Phases[0].Run.ApplicationMetrics = nil
	evidence.Trials[0].Phases[1].Run.ApplicationMetrics = nil
	if err := validateApplicationMetrics(evidence); err != nil {
		t.Fatalf("campaign without attached application metrics was rejected: %v", err)
	}
}

const appmetricsMaxTestMetrics = 64

func TestFirstObservedFailureSurvivesPersistenceAndCannotBeHiddenByLaterPass(t *testing.T) {
	base, err := config.Parse(config.Scenario{
		Name: "synthetic", BaseURL: "http://127.0.0.1:18080", Users: 2, Duration: "10s", Timeout: "1s",
		MaxRPS: 40, P95LimitMS: 1000, MaxErrorRate: 0.1, WindowDuration: "2.5s",
		Steps: []config.Step{{Name: "request", Method: "GET", Path: "/"}},
	}, config.Options{Authorized: true})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	evidence, err := campaign.WithRunner(context.Background(), base, campaign.Options{
		Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2,
	}, func(_ context.Context, v config.Validated) report.Result {
		calls++
		run := auditFixture().Trials[0].Phases[0].Run
		run.Target = v.Base.Scheme + "://" + v.Base.Host
		run.Config.Users = v.Scenario.Users
		run.Config.Duration = v.Duration.String()
		run.Config.WindowDuration = v.Window.String()
		if calls == 1 {
			run.Outcome = "FAIL"
		}
		return run
	})
	if err != nil || calls != 1 || evidence.Outcome != "FAIL" || len(evidence.Trials) != 1 || len(evidence.Trials[0].Phases) != 1 {
		t.Fatalf("first observed failure was not terminal and retained: calls=%d evidence=%+v err=%v", calls, evidence, err)
	}

	path := filepath.Join(t.TempDir(), "failed-campaign.json")
	if err := report.WriteAnyJSON(path, evidence); err != nil {
		t.Fatal(err)
	}
	reloaded, err := ReadCampaign(path)
	if err != nil {
		t.Fatal(err)
	}
	audit := AuditCampaign(reloaded)
	if audit.State != "OBSERVED_FAIL" || len(reloaded.Trials) != 1 || len(reloaded.Trials[0].Phases) != 1 ||
		audit.RequiredPhases != 1 || len(audit.PassingLevels) != 0 ||
		len(audit.FailingLevels) != 1 || audit.FailingLevels[0] != evidence.BaseUsers {
		t.Fatalf("the first observed failure was lost or summarized as a pass: audit=%+v evidence=%+v", audit, reloaded)
	}

	forged := evidence
	forged.Outcome = "PASS"
	forged.Trials = append(append([]campaign.Trial(nil), evidence.Trials...), auditFixture().Trials[1])
	forged.Trials[1].Number = 2
	forged.Trials[1].Outcome = "PASS"
	forged.ObservationVariability = validVariability()
	forgedAudit := AuditCampaign(forged)
	if forgedAudit.State != "INVALID_EVIDENCE" {
		t.Fatalf("a later passing trial hid the earlier failure: %+v", forgedAudit)
	}

	duplicateIDs := auditFixture()
	duplicateIDs.Trials[1].RunID = duplicateIDs.Trials[0].RunID
	if audit := AuditCampaign(duplicateIDs); audit.State != "INVALID_EVIDENCE" {
		t.Fatalf("duplicate trial run IDs were accepted: %+v", audit)
	}
}

func TestCampaignRunGuardrailsMustMatchOfflinePolicy(t *testing.T) {
	policy := generatorhealth.Guardrails{MaxProcessRSSBytes: 512 * 1024 * 1024, ConsecutiveSamples: 3}
	evidence := campaign.Result{SchemaVersion: 7, GeneratorGuardrails: &policy}
	run := report.Result{Generator: &generatorhealth.Summary{Guardrails: &policy}}
	if !campaignRunGuardrailsMatch(evidence, run) {
		t.Fatal("matching campaign and phase guardrails were rejected")
	}
	run.Generator.Guardrails = nil
	if campaignRunGuardrailsMatch(evidence, run) {
		t.Fatal("missing phase guardrails were accepted")
	}
}

func TestEvaluateRequiresExactSustainedEvidence(t *testing.T) {
	goal := capacitygoal.Goal{PeakUsers: 100, GrowthPercent: 20, ReservePercent: 25}
	passing := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 100, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
	result, err := evaluateWithDeclaredTestQuality(passing, goal)
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || result.TargetUsers != 150 {
		t.Fatalf("unexpected: %+v %v", result, err)
	}
	passing.BaseUsers = 150
	result, err = evaluateWithDeclaredTestQuality(passing, goal)
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "Legacy campaign reports lack") {
		t.Fatalf("legacy campaign gained a positive demand conclusion: %+v %v", result, err)
	}
	passing.BaseUsers = 200
	result, err = evaluateWithDeclaredTestQuality(passing, goal)
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" {
		t.Fatalf("different workload level must not be interpolated: %+v %v", result, err)
	}
}

func TestEvaluateRequiresPerStepEvidenceForEveryObservationWindow(t *testing.T) {
	evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
	evidence.Trials[0].Phases[0].Run.Windows[0].Steps = nil
	result, err := evaluateWithDeclaredTestQuality(evidence, capacitygoal.Goal{PeakUsers: 10})
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "per-step SLO-window evidence") {
		t.Fatalf("aggregate windows cannot hide missing per-step evidence: %+v %v", result, err)
	}
}

func TestEvaluateRequiresValidDataQualityForEveryRequiredPhase(t *testing.T) {
	goal := capacitygoal.Goal{PeakUsers: 10}
	evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
	evidence.Trials[1].Phases[0].Run.Quality = &report.Quality{State: report.QualityLimited}
	result, err := evaluateWithDeclaredTestQuality(evidence, goal)
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "LIMITED measurement quality") {
		t.Fatalf("limited phase quality must block a positive demand result: %+v %v", result, err)
	}

	evidence.Trials[1].Phases[0].Run.Quality = nil
	result, err = evaluateWithDeclaredTestQuality(evidence, goal)
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "missing explicit data-quality evidence") {
		t.Fatalf("missing phase quality must block a positive demand result: %+v %v", result, err)
	}

	evidence.Trials[1].Phases[0].Run.Quality = &report.Quality{State: "UNRECOGNIZED"}
	result, err = evaluateWithDeclaredTestQuality(evidence, goal)
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "unknown measurement quality") {
		t.Fatalf("unknown phase quality must block a positive demand result: %+v %v", result, err)
	}

	evidence.Trials[1].Phases[0].Run.Quality = &report.Quality{State: report.QualityValid}
	invalidRun := &evidence.Trials[0].Phases[1].Run
	invalidRun.Metrics.Total = -1
	invalidRun.Quality = report.AssessQuality(*invalidRun)
	result, err = evaluateWithDeclaredTestQuality(evidence, goal)
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "INVALID measurement quality") {
		t.Fatalf("invalid recovery quality must block a positive demand result: %+v %v", result, err)
	}

	// Warm-up establishes workload state but does not participate in approval.
	invalidRun.Metrics.Total = 300
	invalidRun.Quality = &report.Quality{State: report.QualityValid}
	evidence.Trials[0].Phases = append([]campaign.Phase{{Name: "warmup", Run: report.Result{Outcome: "PASS"}}}, evidence.Trials[0].Phases...)
	evidence.Trials[0].Phases[2].Run.Quality = &report.Quality{State: report.QualityValid}
	evidence.Trials[0].Phases[1].Run.Quality = &report.Quality{State: report.QualityValid}
	result, err = evaluateWithDeclaredTestQuality(evidence, goal)
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "Legacy campaign reports lack") {
		t.Fatalf("legacy campaign must remain insufficient after warm-up is excluded: %+v %v", result, err)
	}
}

func TestEvaluateRecomputesClaimedValidQuality(t *testing.T) {
	evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
	result, err := Evaluate(evidence, capacitygoal.Goal{PeakUsers: 10})
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "claims VALID_WITHIN_ENVELOPE measurement quality but its report fields recompute as") {
		t.Fatalf("a self-declared valid state without supporting phase evidence must be rejected: %+v %v", result, err)
	}
}

func TestEvaluateRequiresAdequateConditionalStatisticalEvidence(t *testing.T) {
	goal := capacitygoal.Goal{PeakUsers: 10}
	t.Run("zero of fifty cannot establish one percent error budget", func(t *testing.T) {
		evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
		for trialIndex := range evidence.Trials {
			for phaseIndex := range evidence.Trials[trialIndex].Phases {
				run := &evidence.Trials[trialIndex].Phases[phaseIndex].Run
				run.Metrics.Total, run.Metrics.Success = 50, 50
			}
		}
		result, err := evaluateWithDeclaredTestQuality(evidence, goal)
		if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "conditional binomial bound") {
			t.Fatalf("0/50 must not establish a 1%% error budget: %+v %v", result, err)
		}
	})
	t.Run("missing percentile interval blocks", func(t *testing.T) {
		evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
		evidence.Trials[0].Phases[0].Run.Steps[0].Metrics.P95IID95Exact = false
		result, err := evaluateWithDeclaredTestQuality(evidence, goal)
		if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "per-step lacks an adequate p95 rank interval") {
			t.Fatalf("missing per-step percentile interval must block: %+v %v", result, err)
		}
	})
	t.Run("missing windows block", func(t *testing.T) {
		evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
		evidence.Trials[1].Phases[0].Run.Windows = nil
		result, err := evaluateWithDeclaredTestQuality(evidence, goal)
		if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "complete, configured SLO-window evidence") {
			t.Fatalf("missing window metrics must block: %+v %v", result, err)
		}
	})
	t.Run("degraded SLO window blocks", func(t *testing.T) {
		evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
		evidence.Trials[0].Phases[0].Run.Windows[0].Metrics.P95IID95UpperMS = 101
		result, err := evaluateWithDeclaredTestQuality(evidence, goal)
		if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "phase window lacks an adequate p95 rank interval") {
			t.Fatalf("a degraded window must not be hidden by aggregate metrics: %+v %v", result, err)
		}
	})
	t.Run("gapped window coverage blocks", func(t *testing.T) {
		evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
		evidence.Trials[0].Phases[0].Run.Windows[0].StartSeconds = 1
		result, err := evaluateWithDeclaredTestQuality(evidence, goal)
		if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "missing, overlapping, or out-of-range SLO windows") {
			t.Fatalf("gapped window coverage must block: %+v %v", result, err)
		}
	})
	t.Run("missing repeat variability blocks", func(t *testing.T) {
		evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials()}
		result, err := evaluateWithDeclaredTestQuality(evidence, goal)
		if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "variability is not recorded") {
			t.Fatalf("missing variability must block: %+v %v", result, err)
		}
	})
}

func TestEvaluateRejectsIncompletePassingCampaign(t *testing.T) {
	result, err := Evaluate(campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 20, Repeats: 2}, capacitygoal.Goal{PeakUsers: 20})
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" {
		t.Fatalf("unexpected: %+v %v", result, err)
	}
}

func TestSchemaThreeRequiresExactStageSequenceAndClassification(t *testing.T) {
	makeEvidence := func() campaign.Result {
		evidence := campaign.Result{
			SchemaVersion: 3, Scenario: "synthetic", Target: "http://127.0.0.1", Outcome: "PASS",
			BaseUsers: 10, Repeats: 2, Warmup: "0s", Observation: "10s", SpikeDuration: "0s", Recovery: "10s", Budget: "2m20s",
			Trials: passingTrials(), ObservationVariability: validVariability(),
		}
		for trialIndex := range evidence.Trials {
			for phaseIndex := range evidence.Trials[trialIndex].Phases {
				phase := &evidence.Trials[trialIndex].Phases[phaseIndex]
				phase.Run.Config.Users = 10
				phase.Run.Config.Duration = "10s"
				phase.Run.Config.WindowDuration = "2.5s"
				phase.Run.Target = evidence.Target
				phase.Run.SchemaVersion = report.CurrentSchemaVersion
				phase.Run.StatisticalMethods = report.CurrentStatisticalMethods()
				phase.Run.GeneratorIdentity = report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
				phase.EvidenceState = "PASS_OBSERVED"
				phase.Run.Metrics.Total, phase.Run.Metrics.Success = 1200, 1200
				phase.Run.Steps[0].Metrics.Total, phase.Run.Steps[0].Metrics.Success = 1200, 1200
				phase.Run.Journeys.Total, phase.Run.Journeys.Success = 1200, 1200
				phase.Run.Windows = nil
				for windowIndex := 0; windowIndex < 4; windowIndex++ {
					metrics := validStatisticalRun().Metrics
					metrics.Total, metrics.Success = 300, 300
					journeys := metrics
					journeys.Total, journeys.Success = 300, 300
					phase.Run.Windows = append(phase.Run.Windows, report.WindowResult{StartSeconds: float64(windowIndex) * 2.5, EndSeconds: float64(windowIndex+1) * 2.5, Metrics: metrics, Journeys: journeys, Steps: []report.WindowMetric{{Name: "step", Metrics: metrics}}})
				}
				if phase.Name == "observation" {
					phase.Stability = "NO_LARGE_DRIFT_DETECTED"
				}
			}
		}
		return evidence
	}
	if err := validateEvidence(makeEvidence()); err != nil {
		t.Fatalf("valid staged evidence rejected: %v", err)
	}
	path := filepath.Join(t.TempDir(), "campaign.json")
	if err := report.WriteAnyJSON(path, makeEvidence()); err != nil {
		t.Fatal(err)
	}
	restored, err := ReadCampaign(path)
	if err != nil || validateEvidence(restored) != nil {
		t.Fatalf("schema-v3 report did not round-trip: %v", err)
	}
	positive, err := evaluateWithDeclaredTestQuality(makeEvidence(), capacitygoal.Goal{PeakUsers: 10})
	if err != nil || positive.State != "INSUFFICIENT_EVIDENCE" || positive.ObservedState != "OBSERVED_EXACT_TARGET_PASS" {
		t.Fatalf("complete schema-v3 fixture was not usable: %+v %v", positive, err)
	}
	legacyV2 := makeEvidence()
	legacyV2.SchemaVersion = 2
	legacyPositive, err := evaluateWithDeclaredTestQuality(legacyV2, capacitygoal.Goal{PeakUsers: 10})
	if err != nil || legacyPositive.State != "INSUFFICIENT_EVIDENCE" || legacyPositive.ObservedState != "OBSERVED_EXACT_TARGET_PASS" {
		t.Fatalf("schema-v2 staged campaign compatibility failed: %+v %v", legacyPositive, err)
	}
	v3 := makeEvidence()
	v3.SchemaVersion = 3
	v3.ObservationVariability.SuccessfulJourneysMinPerSec = 4
	v3.ObservationVariability.SuccessfulJourneysMaxPerSec = 5
	currentPositive, err := evaluateWithDeclaredTestQuality(v3, capacitygoal.Goal{PeakUsers: 10})
	if err != nil || currentPositive.State != "INSUFFICIENT_EVIDENCE" || currentPositive.ObservedState != "OBSERVED_EXACT_TARGET_PASS" {
		t.Fatalf("complete schema-v3 evidence rejected: %+v %v", currentPositive, err)
	}
	v3.ObservationVariability.SuccessfulJourneysMinPerSec = math.NaN()
	malformed, err := evaluateWithDeclaredTestQuality(v3, capacitygoal.Goal{PeakUsers: 10})
	if err != nil || malformed.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(malformed.Findings, "journey throughput spread is missing or malformed") {
		t.Fatalf("malformed schema-v3 journey throughput accepted: %+v %v", malformed, err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*campaign.Result)
	}{
		{"duplicate phase", func(r *campaign.Result) { r.Trials[0].Phases[1].Name = "observation" }},
		{"wrong load", func(r *campaign.Result) { r.Trials[0].Phases[0].Run.Config.Users = 11 }},
		{"wrong duration", func(r *campaign.Result) { r.Trials[0].Phases[0].Run.Config.Duration = "9s" }},
		{"wrong target", func(r *campaign.Result) { r.Trials[0].Phases[0].Run.Target = "http://127.0.0.2" }},
		{"false classification", func(r *campaign.Result) { r.Trials[0].Phases[0].EvidenceState = "FAIL_OBSERVED" }},
		{"false stability", func(r *campaign.Result) { r.Trials[0].Phases[0].Run.Windows[3].Metrics.P95MS = 40 }},
		{"missing drain budget", func(r *campaign.Result) { r.Budget = "10s" }},
		{"wrong trial number", func(r *campaign.Result) { r.Trials[1].Number = 1 }},
		{"aborted warmup", func(r *campaign.Result) {
			r.Warmup = "10s"
			r.Trials[0].Phases = append([]campaign.Phase{{Name: "warmup", EvidenceState: "INSUFFICIENT_EVIDENCE", Run: report.Result{Outcome: "ABORTED", Config: report.RunConfig{Users: 10, Duration: "10s"}, Target: r.Target}}}, r.Trials[0].Phases...)
			r.Trials[1].Phases = append([]campaign.Phase{{Name: "warmup", EvidenceState: "INSUFFICIENT_EVIDENCE", Run: report.Result{Outcome: "ABORTED", Config: report.RunConfig{Users: 10, Duration: "10s"}, Target: r.Target}}}, r.Trials[1].Phases...)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := makeEvidence()
			tc.mutate(&evidence)
			if err := validateEvidence(evidence); err == nil {
				t.Fatal("malformed campaign accepted")
			}
		})
	}
}

func TestSchemaFourRequiresFinalSoakEvidence(t *testing.T) {
	evidence := campaign.Result{SchemaVersion: 4, Scenario: "synthetic", Target: "http://127.0.0.1", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Warmup: "0s", Observation: "10s", SpikeDuration: "0s", Recovery: "10s", Soak: "10s", Budget: "3m20s", Trials: passingTrials(), ObservationVariability: validVariability()}
	for i := range evidence.Trials {
		for j := range evidence.Trials[i].Phases {
			p := &evidence.Trials[i].Phases[j]
			p.Run.Config.Users, p.Run.Config.Duration, p.Run.Config.WindowDuration = 10, "10s", "2.5s"
			p.Run.Target = evidence.Target
			p.Run.SchemaVersion = report.CurrentSchemaVersion
			p.Run.StatisticalMethods = report.CurrentStatisticalMethods()
			p.Run.GeneratorIdentity = report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
			p.Run.Outcome = "PASS"
			p.EvidenceState = "PASS_OBSERVED"
			p.Run.Metrics, p.Run.Journeys = validStatisticalRun().Metrics, validStatisticalRun().Metrics
			p.Run.Steps = []report.StepResult{{Name: "step", Metrics: validStatisticalRun().Metrics}}
			p.Run.Windows = nil
			for k := 0; k < 4; k++ {
				m := validStatisticalRun().Metrics
				m.Total, m.Success = 300, 300
				p.Run.Windows = append(p.Run.Windows, report.WindowResult{StartSeconds: float64(k) * 2.5, EndSeconds: float64(k+1) * 2.5, Metrics: m, Journeys: m, Steps: []report.WindowMetric{{Name: "step", Metrics: m}}})
			}
			if p.Name == "observation" || p.Name == "soak" {
				p.Stability = "NO_LARGE_DRIFT_DETECTED"
			}
		}
	}
	soak := campaign.Phase{Name: "soak", EvidenceState: "PASS_OBSERVED", Stability: "NO_LARGE_DRIFT_DETECTED", Run: evidence.Trials[1].Phases[0].Run}
	soak.Run.Config.Duration = "10s"
	evidence.Trials[1].Phases = append(evidence.Trials[1].Phases, soak)
	if err := validateEvidence(evidence); err != nil {
		t.Fatalf("valid schema-v4 soak evidence rejected: %v", err)
	}
	missing := evidence
	missing.Trials = append([]campaign.Trial(nil), evidence.Trials...)
	missing.Trials[1].Phases = append([]campaign.Phase(nil), evidence.Trials[1].Phases[:2]...)
	if err := validateEvidence(missing); err == nil {
		t.Fatal("passing schema-v4 campaign without final soak accepted")
	}
}

func TestSchemaFiveRecomputesPersistedStabilityPolicy(t *testing.T) {
	evidence := auditFixture()
	observation := &evidence.Trials[0].Phases[0]
	observation.Run.Windows[3].Metrics.P95MS = 115
	if err := validateEvidence(evidence); err != nil {
		t.Fatalf("default policy evidence should remain stable at this drift: %v", err)
	}
	evidence.StabilityPolicy.MaxP95IncreasePercent = 10
	if err := validateEvidence(evidence); err == nil {
		t.Fatal("campaign with drift under its saved stricter policy was accepted")
	}
	defaultPolicy := campaign.DefaultStabilityPolicy()
	evidence.StabilityPolicy = &defaultPolicy
	evidence.StabilityPolicy.MinimumSamplesPerWindow = 21
	if err := validateEvidence(evidence); err == nil {
		t.Fatal("schema-v5 campaign with invalid saved window threshold was accepted")
	}
}

func TestSchemaTwelveAcceptsConsistentClosedLoopCalibrationAndRejectsMismatch(t *testing.T) {
	evidence := auditFixtureAtUsers(2)
	evidence.SchemaVersion = campaign.CurrentSchemaVersion
	evidence.CalibrationRequired = true
	evidence.CalibrationSource = "reference.json"
	evidence.Calibration = &calibration.ClosedLoopEnvelope{Status: "READY", Levels: []calibration.ClosedLoopAssessment{{
		Users: 2, Status: "READY", Reason: "exact local profile", Dimensions: []calibration.Dimension{{Name: "exact_profile", Status: "MATCHED", Reason: "exact tested tuple"}},
	}}}
	if err := validateEvidence(evidence); err != nil {
		t.Fatalf("consistent READY calibration was rejected by offline audit: %v", err)
	}
	for name, mutate := range map[string]func(*campaign.Result){
		"level differs from tested users": func(e *campaign.Result) { e.Calibration.Levels[0].Users = 4 },
		"ready level contains blocker":    func(e *campaign.Result) { e.Calibration.Levels[0].Dimensions[0].Status = "OUTSIDE_REFERENCE" },
		"required policy has blocked envelope": func(e *campaign.Result) {
			e.Calibration.Status = "BLOCKED"
			e.Calibration.Levels[0].Status = "BLOCKED"
			e.Calibration.Levels[0].Dimensions[0].Status = "OUTSIDE_REFERENCE"
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate := evidence
			copyEnvelope := *evidence.Calibration
			copyEnvelope.Levels = append([]calibration.ClosedLoopAssessment(nil), evidence.Calibration.Levels...)
			copyEnvelope.Levels[0].Dimensions = append([]calibration.Dimension(nil), evidence.Calibration.Levels[0].Dimensions...)
			candidate.Calibration = &copyEnvelope
			mutate(&candidate)
			if err := validateEvidence(candidate); err == nil {
				t.Fatal("inconsistent persisted calibration was trusted")
			}
		})
	}
}

func TestWeightedProfilesRequirePerWindowJourneyEvidence(t *testing.T) {
	evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
	for trialIndex := range evidence.Trials {
		for phaseIndex := range evidence.Trials[trialIndex].Phases {
			run := &evidence.Trials[trialIndex].Phases[phaseIndex].Run
			run.Config.Profiles = []report.ProfileConfig{{Name: "minority"}}
		}
	}
	result, err := evaluateWithDeclaredTestQuality(evidence, capacitygoal.Goal{PeakUsers: 10})
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "per-profile journey-window evidence") {
		t.Fatalf("missing weighted-profile window evidence must block positive demand: %+v %v", result, err)
	}
}

func TestCompletedJourneyLatencyCanBlockOtherwiseHealthyRequestMetrics(t *testing.T) {
	evidence := campaign.Result{SchemaVersion: 1, Scenario: "synthetic", Outcome: "PASS", BaseUsers: 10, Repeats: 2, Trials: passingTrials(), ObservationVariability: validVariability()}
	for trialIndex := range evidence.Trials {
		for phaseIndex := range evidence.Trials[trialIndex].Phases {
			run := &evidence.Trials[trialIndex].Phases[phaseIndex].Run
			run.Journeys.P95IID95UpperMS = 150
		}
	}
	result, err := evaluateWithDeclaredTestQuality(evidence, capacitygoal.Goal{PeakUsers: 10})
	if err != nil || result.State != "INSUFFICIENT_EVIDENCE" || !containsFinding(result.Findings, "completed journeys") {
		t.Fatalf("slow completed journey must block an otherwise passing request report: %+v %v", result, err)
	}
}

func passingTrials() []campaign.Trial {
	passed := validStatisticalRun()
	return []campaign.Trial{
		{Number: 1, Outcome: "PASS", Phases: []campaign.Phase{{Name: "observation", Run: passed}, {Name: "recovery", Run: passed}}},
		{Number: 2, Outcome: "PASS", Phases: []campaign.Phase{{Name: "observation", Run: passed}, {Name: "recovery", Run: passed}}},
	}
}

func TestSummarizeGeneratorEnvironmentsDetectsUnknownAndChangedState(t *testing.T) {
	legacy := campaign.Result{Trials: []campaign.Trial{{Number: 1, Phases: []campaign.Phase{{Name: "observation", Run: report.Result{SchemaVersion: 30}}}}}}
	_, runtimeStatus, capacityStatus := summarizeGeneratorEnvironments(legacy)
	if runtimeStatus != "UNKNOWN" || capacityStatus != "UNKNOWN" {
		t.Fatalf("legacy evidence should have unknown provenance: runtime=%s capacity=%s", runtimeStatus, capacityStatus)
	}
	run := validStatisticalRun()
	run.GeneratorIdentity = report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: strings.Repeat("a", 40)}
	run.Generator = &generatorhealth.Summary{LogicalCPUs: 4, GOMAXPROCS: 2, CPUCapacityKnown: true, CPUCapacityCores: 1.5, CPUCapacitySource: "cgroup_cpu_quota"}
	trial := campaign.Trial{Number: 1, Phases: []campaign.Phase{{Name: "observation", Run: run}, {Name: "recovery", Run: run}}}
	_, runtimeStatus, capacityStatus = summarizeGeneratorEnvironments(campaign.Result{Trials: []campaign.Trial{trial}})
	if runtimeStatus != "CONSISTENT" || capacityStatus != "CONSISTENT" {
		t.Fatalf("identical phase environment was not consistent: runtime=%s capacity=%s", runtimeStatus, capacityStatus)
	}
	changed := trial.Phases[1].Run
	changed.GeneratorIdentity.RunnerIdentity = strings.Repeat("b", 40)
	changedCapacity := *changed.Generator
	changedCapacity.CPUCapacityCores = 1
	changed.Generator = &changedCapacity
	trial.Phases[1].Run = changed
	_, runtimeStatus, capacityStatus = summarizeGeneratorEnvironments(campaign.Result{Trials: []campaign.Trial{trial}})
	if runtimeStatus != "CHANGED" || capacityStatus != "CHANGED" {
		t.Fatalf("changed phase environment was not detected: runtime=%s capacity=%s", runtimeStatus, capacityStatus)
	}
}

func validStatisticalRun() report.Result {
	metrics := report.MetricSet{
		Total: 300, Success: 300, P95MS: 30,
		P95IID95LowerMS: 20, P95IID95UpperMS: 50, P95IID95Exact: true,
	}
	return report.Result{
		Outcome: "PASS", ObservationSeconds: 10, StatisticalMethods: report.CurrentStatisticalMethods(),
		GeneratorIdentity: report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: strings.Repeat("a", 40)},
		Config:            report.RunConfig{P95LimitMS: 100, MaxErrorRate: 0.01, MinSamplesPerStep: 1, WindowDuration: "10s", MaxRPS: 1000},
		Metrics:           metrics, Steps: []report.StepResult{{Name: "step", Metrics: metrics}},
		Windows: []report.WindowResult{{StartSeconds: 0, EndSeconds: 10, Metrics: metrics,
			Journeys: metrics, Steps: []report.WindowMetric{{Name: "step", Metrics: metrics}}}},
		SchemaVersion: report.CurrentSchemaVersion,
		Journeys:      metrics,
		Generator: &generatorhealth.Summary{Samples: 4, GoCPUValid: true, ProcessSamples: 4, ProcessCPUValid: true,
			PeakProcessRSSBytes: 1024, LogicalCPUs: 4, GOMAXPROCS: 2, CPUCapacityCores: 1.5, CPUCapacitySource: "cgroup_cpu_quota", CPUCapacityKnown: true},
		Quality: &report.Quality{State: report.QualityValid},
	}
}

func validVariability() *campaign.Variability {
	return &campaign.Variability{Runs: 2, P95MinMS: 20, P95MaxMS: 30, ErrorRateMin: 0, ErrorRateMax: 0, ThroughputMinRPS: 20, ThroughputMaxRPS: 30}
}

func evaluateWithDeclaredTestQuality(evidence campaign.Result, goal capacitygoal.Goal) (Result, error) {
	return evaluateWithQuality(evidence, goal, func(run report.Result) *report.Quality {
		return run.Quality
	})
}

func containsFinding(findings []string, part string) bool {
	for _, finding := range findings {
		if strings.Contains(finding, part) {
			return true
		}
	}
	return false
}
