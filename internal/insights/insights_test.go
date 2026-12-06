package insights

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/calibration"
	"github.com/LucasLuchetta/Damocline/internal/generatorhealth"
	"github.com/LucasLuchetta/Damocline/internal/hostmon"
	"github.com/LucasLuchetta/Damocline/internal/report"
)

func synthetic() report.Result {
	return report.Result{
		SchemaVersion: 11, Name: "Synthetic example", Target: "https://app.example.com", StartedAt: "2026-10-01T12:00:00Z", ElapsedSeconds: 30,
		Config:  report.RunConfig{WorkloadRevision: "workload-v1", ApplicationRevision: "app-build-1", WorkloadFingerprint: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Environment: "staging-small", Users: 1, Duration: "30s", ThinkTime: "1s", MaxRPS: 20, P95LimitMS: 1500, MaxErrorRate: 0.01, Mode: "closed", MinSamplesPerStep: 5},
		Metrics: report.MetricSet{Total: 21, Success: 21, P50MS: 178, P95MS: 412, P99MS: 4804}, Journeys: report.MetricSet{Total: 20, Success: 20, P95MS: 1550},
		Steps:   []report.StepResult{{Name: "Dashboard", Path: "/dashboard", Method: "GET", Metrics: report.MetricSet{Total: 21, Success: 21, P95MS: 412}}},
		Outcome: "PASS", IterationsCompleted: 20,
	}
}

func currentGeneratorIdentity() report.GeneratorIdentity {
	return report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: strings.Repeat("a", 40)}
}
func TestReportCallsOutSingleVUAndTailNotServerUpgrade(t *testing.T) {
	r := synthetic()
	r.ObservationSeconds = 30
	r.Journeys = report.MetricSet{Total: 20, Success: 18, Failures: 2, Cancelled: 3}
	a := Evaluate(r, nil)
	if a.Performance != "OBJECTIVES MET IN THIS RUN" || a.Capacity != "NOT DETERMINED" || a.Infrastructure != "NOT MEASURED" {
		t.Fatalf("unexpected verdict: %+v", a)
	}
	var b bytes.Buffer
	Write(&b, r, nil, nil)
	for _, part := range []string{"SERVER UPGRADE: NOT JUSTIFIED", "Only one virtual user", "Long-tail latency", "max_rps setting", "Complete journey p95", "Successful configured journey throughput: 0.60/s", "cancelled before completion"} {
		if !strings.Contains(b.String(), part) {
			t.Fatalf("expected %q in output: %s", part, b.String())
		}
	}
}

func TestReportExplainsArrivalSchedulerLagDistribution(t *testing.T) {
	r := synthetic()
	r.Config.Mode = "arrival"
	r.SchedulerLagSamples = 4
	r.SchedulerLagP50MS = 1
	r.SchedulerLagP95MS = 2
	r.SchedulerLagMaxMS = 3
	var output bytes.Buffer
	Write(&output, r, nil, nil)
	for _, expected := range []string{
		"over 4 planned arrivals", "p50 1.0 ms", "p95 2.0 ms", "max 3.0 ms",
		"monotonic slot-to-admission", "not a calibrated clock-accuracy bound",
	} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("report is missing %q: %s", expected, output.String())
		}
	}
}

func TestReportShowsSchedulerAdmissionsSeparatelyFromWorkerStarts(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = 17
	admitted := int64(9)
	r.ArrivalsAdmitted = &admitted
	cancelled := int64(0)
	r.ArrivalsCancelledBeforeAdmission = &cancelled
	r.IterationsStarted = 8
	var output bytes.Buffer
	Write(&output, r, nil, nil)
	if !strings.Contains(output.String(), "Scheduler-admitted arrivals do not reconcile with worker-started iterations.") {
		t.Fatalf("report did not expose the scheduler-to-worker mismatch: %s", output.String())
	}
}

func TestReportExplainsResponseBodySizesWithoutBodyContent(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = 12
	r.Steps[0].Metrics.ResponseBody = report.ResponseBodyDiagnostics{
		CompleteObservations:   8,
		IncompleteObservations: 1,
		OversizedObservations:  2,
		MinBytes:               16,
		MaxBytes:               4096,
		TotalBytes:             12000,
	}
	r.Calibration = &report.CalibrationEvidence{Coverage: calibration.Coverage{
		Status:     "INCONCLUSIVE",
		Dimensions: []calibration.Dimension{{Name: "observed_response_size", Status: "MATCHED", Reason: "every step matched"}},
	}}
	r.Quality = &report.Quality{State: report.QualityLimited, Findings: []string{"fixture identity remains unverified"}}
	var output bytes.Buffer
	Write(&output, r, nil, nil)
	for _, expected := range []string{
		"8 complete bodies (16-4096 bytes; 12000 bytes total)",
		"1 interrupted reads", "2 oversized bodies", "do not establish expected-workload equivalence",
		"observed_response_size: MATCHED — every step matched", "Measurement quality: LIMITED",
	} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("report is missing %q: %s", expected, output.String())
		}
	}
}
func TestFailureAndDroppedArrivals(t *testing.T) {
	r := synthetic()
	r.Outcome = "FAIL"
	r.Metrics.Failures = 2
	r.Metrics.Success = 19
	r.ArrivalsDropped = 3
	r.Config.Users = 15
	a := Evaluate(r, nil)
	if a.Performance != "OBJECTIVES NOT MET" {
		t.Fatal(a.Performance)
	}
	var b bytes.Buffer
	Write(&b, r, nil, nil)
	if !strings.Contains(b.String(), "3 scheduled journey starts were dropped") {
		t.Fatal(b.String())
	}
	if !strings.Contains(b.String(), "independent authenticated sessions were not verified") {
		t.Fatal(b.String())
	}
}
func TestHostAlignedAndNoProofOfRootCause(t *testing.T) {
	r := synthetic()
	h := &hostmon.Result{SchemaVersion: 1, Source: "linux:/proc"}
	start, _ := time.Parse(time.RFC3339, r.StartedAt)
	for i := 0; i < 4; i++ {
		h.Samples = append(h.Samples, hostmon.Sample{At: start.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339), CPUPercent: 95, MemoryUsedBytes: 900, MemoryTotalBytes: 1000})
	}
	a := Evaluate(r, h)
	if a.Infrastructure != "HOST OBSERVED (CPU/RAM ONLY)" {
		t.Fatal(a.Infrastructure)
	}
	var b bytes.Buffer
	Write(&b, r, h, nil)
	if !strings.Contains(b.String(), "Possible host resource pressure") || !strings.Contains(b.String(), "before upgrading") {
		t.Fatal(b.String())
	}
}
func TestHostWithoutOverlap(t *testing.T) {
	r := synthetic()
	h := &hostmon.Result{SchemaVersion: 1, Source: "linux:/proc", Samples: []hostmon.Sample{{At: "2026-10-02T12:00:00Z"}}}
	if got := Evaluate(r, h).Infrastructure; got != "HOST DATA NOT ALIGNED" {
		t.Fatal(got)
	}
}
func TestComparisonExplainsDifferentRPSCaps(t *testing.T) {
	prev := synthetic()
	prev.Config.MaxRPS = 5
	prev.ObservationSeconds = 30
	prev.Journeys = report.MetricSet{Total: 24, Success: 20, Failures: 4, Cancelled: 5}
	now := synthetic()
	now.Metrics.Total = 50
	now.Metrics.Success = 50
	now.ElapsedSeconds = 60
	now.Config.Duration = "60s"
	now.Metrics.P95MS = 368
	now.ObservationSeconds = 60
	now.Journeys = report.MetricSet{Total: 36, Success: 30, Failures: 6, Cancelled: 3}
	var b bytes.Buffer
	Write(&b, now, nil, &prev)
	for _, x := range []string{"max_rps ceilings differ", "Test durations differ", "HTTP p95: 412 -> 368 ms", "Achieved throughput", "Successful configured journey throughput: 0.67 -> 0.50 journeys/s", "cancelled/incomplete: 5 -> 3"} {
		if !strings.Contains(b.String(), x) {
			t.Fatalf("missing %q in %s", x, b.String())
		}
	}
}

func TestComparisonRequiresRevisionAndRecordsEnvironment(t *testing.T) {
	prev := synthetic()
	now := synthetic()
	prev.Config.WorkloadRevision = "checkout-v4"
	now.Config.WorkloadRevision = "checkout-v4"
	prev.Config.Environment = "staging-small"
	now.Config.Environment = "staging-large"
	var b bytes.Buffer
	Write(&b, now, nil, &prev)
	if !strings.Contains(b.String(), "Comparison eligibility: NOT_COMPARABLE") {
		t.Fatalf("different environment labels must not be treated as comparable: %s", b.String())
	}
	if !strings.Contains(b.String(), "Environment: staging-small -> staging-large") || !strings.Contains(b.String(), "not proof of cause") || !strings.Contains(b.String(), "NOT_COMPARABLE") {
		t.Fatalf("environment comparison missing limitation: %s", b.String())
	}
}

func TestComparisonRequiresMatchingWorkloadFingerprint(t *testing.T) {
	prev, current := synthetic(), synthetic()
	current.Config.WorkloadFingerprint = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	var out strings.Builder
	writeComparison(&out, prev, current)
	if !strings.Contains(out.String(), "Comparison eligibility: NOT_COMPARABLE") || !strings.Contains(out.String(), "Workload fingerprint") {
		t.Fatalf("different workload fingerprints must block controlled comparison: %s", out.String())
	}
}

func TestComparisonOnlyMatchesDeclaredWorkload(t *testing.T) {
	prev, current := synthetic(), synthetic()
	prev.SchemaVersion, current.SchemaVersion = report.CurrentSchemaVersion, report.CurrentSchemaVersion
	prev.Config.ConnectionPolicy, current.Config.ConnectionPolicy = "reuse", "reuse"
	var out strings.Builder
	writeComparison(&out, prev, current)
	if !strings.Contains(out.String(), "MATCHED_DECLARED_WORKLOAD") || !strings.Contains(out.String(), "do not embed loopback preflight/calibration evidence") || strings.Contains(out.String(), "MATCHED_DECLARED_CONDITIONS") {
		t.Fatalf("matching declared workload was overstated as controlled evidence: %s", out.String())
	}
}

func TestComparisonRejectsDifferentConnectionPolicy(t *testing.T) {
	prev, current := synthetic(), synthetic()
	prev.SchemaVersion, current.SchemaVersion = report.CurrentSchemaVersion, report.CurrentSchemaVersion
	prev.Config.ConnectionPolicy, current.Config.ConnectionPolicy = "reuse", "new_per_request"
	var out strings.Builder
	writeComparison(&out, prev, current)
	if !strings.Contains(out.String(), "Comparison eligibility: NOT_COMPARABLE") {
		t.Fatalf("different connection policies must block comparison: %s", out.String())
	}
}

func TestComparisonRejectsLegacyReportsWithUnknownConnectionPolicy(t *testing.T) {
	prev, current := synthetic(), synthetic()
	prev.SchemaVersion, current.SchemaVersion = 13, report.CurrentSchemaVersion
	current.Config.ConnectionPolicy = "reuse"
	var out strings.Builder
	writeComparison(&out, prev, current)
	if !strings.Contains(out.String(), "NOT_COMPARABLE") || !strings.Contains(out.String(), "Older report schemas do not record connection policy") {
		t.Fatalf("legacy connection-policy absence must block comparison explicitly: %s", out.String())
	}
}

func TestComparisonReportsApplicationRevisionAsTreatment(t *testing.T) {
	prev, current := synthetic(), synthetic()
	current.Config.ApplicationRevision = "app-build-2"
	var out strings.Builder
	writeComparison(&out, prev, current)
	if !strings.Contains(out.String(), "Application revision: app-build-1 -> app-build-2") || !strings.Contains(out.String(), "does not establish its causal effect") {
		t.Fatalf("application revision change was not recorded as an unproven treatment: %s", out.String())
	}
}

func TestComparisonWarnsWhenApplicationRevisionIsMissing(t *testing.T) {
	prev, current := synthetic(), synthetic()
	current.Config.ApplicationRevision = ""
	var out strings.Builder
	writeComparison(&out, prev, current)
	if !strings.Contains(out.String(), "Application revision is missing") {
		t.Fatalf("missing application revision was not made explicit: %s", out.String())
	}
}

func TestComparisonRequiresSchemaElevenFingerprint(t *testing.T) {
	prev, current := synthetic(), synthetic()
	prev.SchemaVersion = 10
	current.SchemaVersion = 10
	var out strings.Builder
	writeComparison(&out, prev, current)
	if !strings.Contains(out.String(), "Comparison eligibility: NOT_COMPARABLE") {
		t.Fatalf("pre-fingerprint reports must not be treated as controlled comparisons: %s", out.String())
	}
}
func TestReadRunRejectsBrokenInput(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "broken.json")
	if err := os.WriteFile(p, []byte(`{"schema_version":2,"name":"x","metrics":{"total":1,"success":9}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(p); err == nil {
		t.Fatal("invalid report accepted")
	}
}

func TestReadRunRejectsDuplicateJSONKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "duplicate.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"schema_\u0076ersion":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(path); err == nil || !strings.Contains(err.Error(), "ambiguous JSON") {
		t.Fatalf("duplicate report schema key was not rejected clearly: %v", err)
	}
}

func TestReadRunRejectsMissingAggregateCountersAcrossSupportedSchemas(t *testing.T) {
	for version := 1; version <= report.CurrentSchemaVersion; version++ {
		t.Run(fmt.Sprintf("schema_%d", version), func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "reports", fmt.Sprintf("schema-v%d.json", version)))
			if err != nil {
				t.Fatal(err)
			}
			var root map[string]json.RawMessage
			if err := json.Unmarshal(data, &root); err != nil {
				t.Fatal(err)
			}
			var metrics map[string]json.RawMessage
			if err := json.Unmarshal(root["metrics"], &metrics); err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"total", "success", "failures"} {
				t.Run("missing_"+field, func(t *testing.T) {
					candidate := make(map[string]json.RawMessage, len(metrics))
					candidateRoot := make(map[string]json.RawMessage, len(root))
					for key, value := range root {
						candidateRoot[key] = value
					}
					for key, value := range metrics {
						candidate[key] = value
					}
					delete(candidate, field)
					encodedMetrics, err := json.Marshal(candidate)
					if err != nil {
						t.Fatal(err)
					}
					candidateRoot["metrics"] = encodedMetrics
					encoded, err := json.Marshal(candidateRoot)
					if err != nil {
						t.Fatal(err)
					}
					path := filepath.Join(t.TempDir(), "missing-counter.json")
					if err := os.WriteFile(path, encoded, 0o600); err != nil {
						t.Fatal(err)
					}
					if _, err := ReadRun(path); err == nil || !strings.Contains(err.Error(), "absence cannot be interpreted as zero") {
						t.Fatalf("missing %s counter was not rejected as unknown: %v", field, err)
					}
				})
			}
		})
	}
}

func TestReadRunRejectsMissingTargetAcrossSupportedSchemas(t *testing.T) {
	for version := 1; version <= report.CurrentSchemaVersion; version++ {
		t.Run(fmt.Sprintf("schema_%d", version), func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "reports", fmt.Sprintf("schema-v%d.json", version)))
			if err != nil {
				t.Fatal(err)
			}
			var root map[string]json.RawMessage
			if err := json.Unmarshal(data, &root); err != nil {
				t.Fatal(err)
			}
			delete(root, "target")
			encoded, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "missing-target.json")
			if err := os.WriteFile(path, encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadRun(path); err == nil || !strings.Contains(err.Error(), "target identity") {
				t.Fatalf("schema-v%d report without target identity was accepted: %v", version, err)
			}
		})
	}
}

func TestValidateRunReportRequiresHTTPOriginTarget(t *testing.T) {
	for _, target := range []string{"", "app.example.com", "file://app.example.com", "https://user:secret@app.example.com", "https://app.example.com/path", "https://app.example.com?tenant=private", "https://app.example.com#section"} {
		t.Run(target, func(t *testing.T) {
			r := synthetic()
			r.Target = target
			if err := ValidateRunReport(r); err == nil || !strings.Contains(err.Error(), "target identity") {
				t.Fatalf("invalid target identity %q was accepted: %v", target, err)
			}
		})
	}
	for _, target := range []string{"http://127.0.0.1", "https://app.example.com", "http://[::1]:8080"} {
		t.Run("valid_"+target, func(t *testing.T) {
			r := synthetic()
			r.Target = target
			r.ObservationSeconds = 30
			if err := ValidateRunReport(r); err != nil {
				t.Fatalf("valid HTTP origin %q was rejected: %v", target, err)
			}
		})
	}
}

func TestReadRunAcceptsSchemaThreeGeneratorHealth(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = 3
	r.Generator = &generatorhealth.Summary{ProcessSamples: 4, ProcessCPUSamples: 3,
		PeakProcessRSSBytes: 1 << 20, PeakProcessCPUUtilizationRatio: 0.1, ProcessCPUValid: true}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "schema-v3.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 3 || got.Generator == nil || !got.Generator.ProcessCPUValid {
		t.Fatalf("schema-v3 generator health not readable: %+v err=%v", got, err)
	}
}

func TestReadRunAcceptsSchemaFourObservationWindow(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = 4
	r.ElapsedSeconds = 31
	r.ObservationSeconds = 30
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "schema-v4.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 4 || got.WindowSeconds() != 30 {
		t.Fatalf("schema-v4 workload window not readable: %+v err=%v", got, err)
	}
	got.ObservationSeconds = 0
	bad, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(path); err == nil {
		t.Fatal("schema-v4 report without observation window was accepted")
	}
}

func TestReadRunAcceptsSchemaFiveProfiles(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = 5
	r.ElapsedSeconds = 31
	r.ObservationSeconds = 30
	r.Config.Profiles = []report.ProfileConfig{{Name: "browse", Weight: 3, ThinkTime: "200ms"}, {Name: "search", Weight: 1, ThinkTime: "0s"}}
	r.Profiles = []report.ProfileResult{{Name: "browse", Weight: 3, AssignedVUs: 3}, {Name: "search", Weight: 1, AssignedVUs: 1}}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "schema-v5.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 5 || len(got.Profiles) != 2 || got.Profiles[0].Name != "browse" {
		t.Fatalf("schema-v5 profiles not readable: %+v err=%v", got, err)
	}
}

func TestReadRunAcceptsSchemaSixP95RankInterval(t *testing.T) {
	r := report.Result{
		SchemaVersion: 6, Name: "Synthetic example", Target: "https://app.example.com", StartedAt: "2026-10-01T12:00:00Z",
		ElapsedSeconds: 30, ObservationSeconds: 30, Config: report.RunConfig{Users: 1},
		Metrics: report.MetricSet{Total: 1, Success: 1, P95IID95Approximation: true, P95IID95LowerMS: 10, P95IID95UpperMS: 20},
	}
	path := filepath.Join(t.TempDir(), "schema-v6.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 6 || !got.Metrics.P95IID95Approximation {
		t.Fatalf("schema-v6 report not readable: %+v err=%v", got, err)
	}
}

func TestReadRunAcceptsSchemaSevenHTTPTrace(t *testing.T) {
	r := report.Result{SchemaVersion: 7, Name: "Synthetic example", Target: "https://app.example.com", StartedAt: "2026-10-01T12:00:00Z", ElapsedSeconds: 30, ObservationSeconds: 30, Config: report.RunConfig{Users: 1}, Steps: []report.StepResult{{Name: "page", HTTPTrace: report.HTTPTrace{RequestAttemptCount: 1, CompleteCount: 1, RateWaitCount: 1}}}}
	path := filepath.Join(t.TempDir(), "schema-v7.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 7 || len(got.Steps) != 1 || got.Steps[0].HTTPTrace.RequestAttemptCount != 1 {
		t.Fatalf("schema-v7 timing report not readable: %+v err=%v", got, err)
	}
}

func TestReadRunAcceptsSchemaEightHTTPDiagnostics(t *testing.T) {
	r := report.Result{SchemaVersion: 8, Name: "Synthetic example", Target: "https://app.example.com", StartedAt: "2026-10-01T12:00:00Z", ElapsedSeconds: 30, ObservationSeconds: 30, Config: report.RunConfig{Users: 1}, Metrics: report.MetricSet{HTTP: report.HTTPDiagnostics{StatusCodes: map[int]int{302: 1}, Status3xx: 1, RedirectResponses: 1}}}
	path := filepath.Join(t.TempDir(), "schema-v8.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 8 || got.Metrics.HTTP.RedirectResponses != 1 {
		t.Fatalf("schema-v8 HTTP diagnostics report not readable: %+v err=%v", got, err)
	}
}

func TestReadRunAcceptsSchemaNineMixProvenance(t *testing.T) {
	r := report.Result{SchemaVersion: 9, Name: "Synthetic example", Target: "https://app.example.com", StartedAt: "2026-10-01T12:00:00Z", ElapsedSeconds: 30, ObservationSeconds: 30, Config: report.RunConfig{Users: 1, ProfileMixBasis: "sanitized_analytics", ProfileMixReference: "weekly-summary-v2"}}
	path := filepath.Join(t.TempDir(), "schema-v9.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.Config.ProfileMixBasis != "sanitized_analytics" || got.Config.ProfileMixReference != "weekly-summary-v2" {
		t.Fatalf("schema-v9 provenance report not readable: %+v err=%v", got, err)
	}
}

func TestReadRunAcceptsSchemaTenSamplerEvidence(t *testing.T) {
	r := report.Result{SchemaVersion: 10, Name: "Synthetic example", Target: "https://app.example.com", StartedAt: "2026-10-01T12:00:00Z", ElapsedSeconds: 30, ObservationSeconds: 30, Config: report.RunConfig{Users: 1}, Generator: &generatorhealth.Summary{Samples: 5, SamplingIntervalMS: 250, MaxSampleGapMS: 251, SampleCollectionTotalMS: 1.2, SampleCollectionMaxMS: 0.4}}
	path := filepath.Join(t.TempDir(), "schema-v10.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 10 || got.Generator.MaxSampleGapMS != 251 {
		t.Fatalf("schema-v10 sampler report not readable: %+v err=%v", got, err)
	}
}

func TestReadRunRequiresValidFingerprintForSchemaEleven(t *testing.T) {
	r := synthetic()
	r.ObservationSeconds = 30
	r.Config.WorkloadFingerprint = "invalid"
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "schema-v11-invalid-fingerprint.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(path); err == nil {
		t.Fatal("schema-v11 report without a valid workload fingerprint was accepted")
	}
}

func TestReadRunAcceptsSchemaElevenWorkloadFingerprint(t *testing.T) {
	r := synthetic()
	r.ObservationSeconds = 30
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "schema-v11-workload-fingerprint.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"response_body"`)) {
		t.Fatal("schema-v11 report must not imply response-body shape was measured")
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 11 || got.Config.WorkloadFingerprint != r.Config.WorkloadFingerprint {
		t.Fatalf("schema-v11 workload fingerprint report not readable: %+v err=%v", got, err)
	}
}

func TestReadRunAcceptsSchemaTwelveResponseBodyMeasurements(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = 12
	r.ObservationSeconds = 30
	r.Steps[0].Metrics.ResponseBody = report.ResponseBodyDiagnostics{
		CompleteObservations: 4,
		MinBytes:             0,
		MaxBytes:             2048,
		TotalBytes:           4096,
	}
	path := filepath.Join(t.TempDir(), "schema-v12-response-body.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != 12 || got.Steps[0].Metrics.ResponseBody.TotalBytes != 4096 {
		t.Fatalf("schema-v12 response-body report not readable: %+v err=%v", got, err)
	}
}

func TestReadRunAcceptsCurrentSchemaFourteenConnectionPolicyAndWindowLedgers(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = report.CurrentSchemaVersion
	r.GeneratorIdentity = currentGeneratorIdentity()
	r.StatisticalMethods = report.CurrentStatisticalMethods()
	r.Config.ConnectionPolicy = "reuse"
	zeroCancelledBeforeAdmission := int64(0)
	r.ArrivalsCancelledBeforeAdmission = &zeroCancelledBeforeAdmission
	zeroAdmitted := int64(0)
	r.ArrivalsAdmitted = &zeroAdmitted
	r.ObservationSeconds = 30
	r.Config.WindowDuration = "1s"
	r.Windows = []report.WindowResult{{StartSeconds: 0, EndSeconds: 1,
		Metrics: r.Steps[0].Metrics,
		Steps:   []report.WindowMetric{{Name: r.Steps[0].Name, Metrics: r.Steps[0].Metrics}},
	}}
	markSchema20FailureClassification(&r)
	path := filepath.Join(t.TempDir(), "schema-v14-windows.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil || got.SchemaVersion != report.CurrentSchemaVersion || len(got.Windows) != 1 || len(got.Windows[0].Steps) != 1 || got.Windows[0].Journeys.Total != r.Windows[0].Journeys.Total {
		t.Fatalf("current-schema window report not readable: %+v err=%v", got, err)
	}
}

func TestReadRunRejectsUnknownCurrentConnectionPolicy(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = report.CurrentSchemaVersion
	r.GeneratorIdentity = currentGeneratorIdentity()
	r.StatisticalMethods = report.CurrentStatisticalMethods()
	r.Config.ConnectionPolicy = "unknown"
	zero := int64(0)
	r.ArrivalsCancelledBeforeAdmission = &zero
	r.ArrivalsAdmitted = &zero
	path := filepath.Join(t.TempDir(), "unknown-connection-policy.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(path); err == nil {
		t.Fatal("current report with unknown connection policy was accepted")
	}
}

func TestReadRunRejectsUnknownFutureSchema(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = report.CurrentSchemaVersion + 1
	path := filepath.Join(t.TempDir(), "future-schema.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(path); err == nil {
		t.Fatal("report with an unknown future schema was accepted")
	}
}

func TestReadRunRequiresSchema20FailureClassificationMarker(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = 20
	r.Config.ConnectionPolicy = "reuse"
	r.ObservationSeconds = 30
	r.ArrivalsAdmitted = int64Pointer(0)
	r.ArrivalsCancelledBeforeAdmission = int64Pointer(0)
	markSchema20FailureClassification(&r)
	path := filepath.Join(t.TempDir(), "schema-v20.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(path); err != nil {
		t.Fatalf("valid schema-20 failure-classification marker was rejected: %v", err)
	}

	r.Metrics.HTTP.FailureClassificationVersion = 0
	path = filepath.Join(t.TempDir(), "schema-v20-missing-classification.json")
	if err := report.WriteJSON(path, r); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(path); err == nil {
		t.Fatal("schema-20 report without failure-classification evidence was accepted")
	}
}

func int64Pointer(value int64) *int64 { return &value }

func markSchema20FailureClassification(r *report.Result) {
	mark := func(metrics *report.MetricSet) {
		metrics.HTTP.FailureClassificationVersion = 1
	}
	mark(&r.Metrics)
	for i := range r.Steps {
		mark(&r.Steps[i].Metrics)
	}
	for i := range r.Windows {
		mark(&r.Windows[i].Metrics)
		for j := range r.Windows[i].Steps {
			mark(&r.Windows[i].Steps[j].Metrics)
		}
	}
}

func TestSupportedReportSchemaGoldensRoundTrip(t *testing.T) {
	for version := 1; version <= report.CurrentSchemaVersion; version++ {
		t.Run("schema-v"+strconv.Itoa(version), func(t *testing.T) {
			path := filepath.Join("testdata", "reports", "schema-v"+strconv.Itoa(version)+".json")
			got, err := ReadRun(path)
			if err != nil {
				t.Fatalf("read supported report fixture: %v", err)
			}
			if got.SchemaVersion != version {
				t.Fatalf("fixture schema changed: got %d want %d", got.SchemaVersion, version)
			}
			data, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var roundTrip report.Result
			if err := json.Unmarshal(data, &roundTrip); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, roundTrip) {
				t.Fatalf("schema-v%d report changed across JSON round-trip:\n got: %#v\n want: %#v", version, roundTrip, got)
			}
			switch version {
			case 3:
				if got.Generator == nil || got.Generator.Samples != 3 {
					t.Fatal("schema-v3 generator observations were not preserved")
				}
			case 4:
				if got.ObservationSeconds != 1 || got.Generator == nil || got.Generator.ProcessSamples != 2 {
					t.Fatal("schema-v4 observation or process fields were not preserved")
				}
			case 5:
				if len(got.Profiles) != 1 || got.Profiles[0].Name != "browse" {
					t.Fatal("schema-v5 profile ledger was not preserved")
				}
			case 6:
				if !got.Metrics.P95IID95Approximation || got.Metrics.P95IID95UpperMS != 2 {
					t.Fatal("schema-v6 percentile interval was not preserved")
				}
			case 7:
				if len(got.Steps) != 1 || got.Steps[0].HTTPTrace.RequestAttemptCount != 1 {
					t.Fatal("schema-v7 phase trace was not preserved")
				}
			case 8:
				if got.Metrics.HTTP.StatusCodes[200] != 1 {
					t.Fatal("schema-v8 status ledger was not preserved")
				}
			case 9:
				if got.Config.ProfileMixReference != "synthetic-v1" {
					t.Fatal("schema-v9 provenance was not preserved")
				}
			case 10:
				if got.Generator == nil || got.Generator.SamplingIntervalMS != 250 {
					t.Fatal("schema-v10 sampler cadence was not preserved")
				}
			case 11:
				if got.Config.WorkloadFingerprint == "" {
					t.Fatal("schema-v11 workload fingerprint was not preserved")
				}
			case 12:
				if got.Steps[0].Metrics.ResponseBody.CompleteObservations != 1 || got.Steps[0].Metrics.ResponseBody.MinBytes != 0 {
					t.Fatal("schema-v12 complete zero-byte body observation was not preserved")
				}
			case 13:
				if len(got.Windows) != 1 || len(got.Windows[0].Steps) != 1 {
					t.Fatal("schema-v13 named window ledger was not preserved")
				}
			case 14:
				if got.Config.ConnectionPolicy != "reuse" {
					t.Fatal("schema-v14 connection policy was not preserved")
				}
			case 15:
				if got.Config.ConnectionPolicy != "reuse" {
					t.Fatal("schema-v15 connection policy was not preserved")
				}
			case 16:
				if got.ArrivalsCancelledBeforeAdmission == nil || *got.ArrivalsCancelledBeforeAdmission != 2 {
					t.Fatal("schema-v16 cancelled-arrival counter was not preserved")
				}
			case 17:
				if got.ArrivalsAdmitted == nil || *got.ArrivalsAdmitted != 0 {
					t.Fatal("schema-v17 admitted-arrival counter was not preserved")
				}
			case 21:
				if got.Config.WorkloadSeed != 42 || got.Config.ThinkTimeRange == nil || got.Config.ThinkTimeRange.Max != "30ms" || len(got.Config.Profiles[1].ThinkTimeSamples) != 3 {
					t.Fatal("schema-v21 timing provenance was not preserved")
				}
			case 22:
				if len(got.Windows) != 1 || got.Windows[0].Journeys.Total != 0 {
					t.Fatal("schema-v22 journey-window ledger was not preserved")
				}
			case 25:
				if got.ApplicationMetrics == nil || got.ApplicationMetrics.State() != "COLLECTED" || got.ApplicationMetrics.Samples[0].Samples[0].Name != "queue_depth" {
					t.Fatal("schema-v25 application-metrics timeline was not preserved")
				}
			case 28:
				if got.Config.MaxConnectionsPerHost != 1 {
					t.Fatal("schema-v28 per-host connection limit was not preserved")
				}
			case 29:
				if got.Metrics.RequestConstructionFailures != 1 || got.Steps[0].Metrics.RequestConstructionFailures != 1 {
					t.Fatal("schema-v29 local request rejection counts were not preserved")
				}
			case 30:
				if got.StatisticalMethods != report.StatisticalMethodsV30() {
					t.Fatal("schema-v30 percentile and confidence methods were not preserved")
				}
			case 31:
				if !report.HasValidGeneratorIdentity(got) || got.GeneratorIdentity.RunnerIdentity == "" {
					t.Fatal("schema-v31 generator identity was not preserved")
				}
			case 32:
				if got.StatisticalMethods != report.CurrentStatisticalMethods() || got.Metrics.P99RankIntervalState() != report.P99IntervalInsufficient {
					t.Fatal("schema-v32 p99 method or low-sample state was not preserved")
				}
			case 33:
				if got.Generator == nil || got.Generator.GoCPUValid || !got.Generator.ProcessCPUValid || got.Generator.MeanProcessCPUUtilizationRatio != .25 {
					t.Fatal("schema-v33 measured process CPU and unavailable runtime estimate were not preserved")
				}
			case 34:
				if got.Metrics.HTTP.FailureSubtypes == nil || got.Steps[0].Metrics.HTTP.FailureSubtypes == nil || *got.Metrics.HTTP.FailureSubtypes != (report.FailureSubtypes{}) {
					t.Fatal("schema-v34 explicit zero failure subtypes were not preserved")
				}
			case 35:
				if got.Config.JourneyP95LimitMS != 8000 || got.Config.JourneyLatencyLimitMS() != 8000 {
					t.Fatal("schema-v35 journey p95 limit was not preserved")
				}
			case 41:
				if len(got.Windows) != 1 || got.Windows[0].LatencyTail == nil ||
					got.Windows[0].LatencyTail.Requests.Exceedances != 1 ||
					got.Windows[0].LatencyTail.Journeys.Exceedances != 0 ||
					got.Windows[0].LatencyTail.Journeys.ThresholdMS != 8000 {
					t.Fatal("schema-v41 threshold-specific window evidence was not preserved")
				}
			}
		})
	}
}

func TestReadRunRejectsInvalidApplicationMetricsTimeline(t *testing.T) {
	run, err := ReadRun(filepath.Join("testdata", "reports", "schema-v25.json"))
	if err != nil {
		t.Fatal(err)
	}
	run.ApplicationMetrics.Samples[0].DurationMS = -1
	path := filepath.Join(t.TempDir(), "invalid-metrics.json")
	if err := report.WriteJSON(path, run); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(path); err == nil {
		t.Fatal("negative application-metrics duration was accepted")
	}
}

func TestWriteLabelsP99SampleAdequacyAndConditionalAssumption(t *testing.T) {
	r := report.Result{SchemaVersion: 32, StatisticalMethods: report.CurrentStatisticalMethods(), Metrics: report.MetricSet{Total: 42, P99MS: 150}}
	var output bytes.Buffer
	Write(&output, r, nil, nil)
	for _, expected := range []string{"P99 REQUEST INTERVAL: INSUFFICIENT_SAMPLES (n=42; minimum 1000", "does not establish independence or a p99 objective"} {
		if !strings.Contains(output.String(), expected) {
			t.Errorf("insights omitted %q: %s", expected, output.String())
		}
	}
}

func TestReadRunRejectsInvalidThinkTimeProvenance(t *testing.T) {
	base, err := ReadRun(filepath.Join("testdata", "reports", "schema-v21.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*report.Result)
	}{
		{name: "missing seed", mutate: func(r *report.Result) { r.Config.WorkloadSeed = 0 }},
		{name: "reversed range", mutate: func(r *report.Result) { r.Config.ThinkTimeRange.Min = "40ms" }},
		{name: "fixed conflict", mutate: func(r *report.Result) { r.Config.ThinkTime = "5ms" }},
		{name: "profile fixed conflict", mutate: func(r *report.Result) { r.Config.Profiles[0].ThinkTime = "5ms" }},
		{name: "samples and fixed conflict", mutate: func(r *report.Result) { r.Config.Profiles[1].ThinkTime = "5ms" }},
		{name: "sample count", mutate: func(r *report.Result) { r.Config.Profiles[1].ThinkTimeSamples = []string{"5ms"} }},
		{name: "sample duration", mutate: func(r *report.Result) { r.Config.Profiles[1].ThinkTimeSamples = []string{"5ms", "31s"} }},
		{name: "legacy field", mutate: func(r *report.Result) { r.SchemaVersion = 20 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			r.Config.ThinkTimeRange = &report.ThinkTimeRange{Min: base.Config.ThinkTimeRange.Min, Max: base.Config.ThinkTimeRange.Max}
			r.Config.Profiles = append([]report.ProfileConfig(nil), base.Config.Profiles...)
			tc.mutate(&r)
			path := filepath.Join(t.TempDir(), "report.json")
			if err := report.WriteJSON(path, r); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadRun(path); err == nil {
				t.Fatal("invalid timing provenance was accepted")
			}
		})
	}
}

func TestReadRunRequiresSchema16CancellationEvidence(t *testing.T) {
	zero := int64(0)
	for _, tc := range []struct {
		name         string
		version      int
		cancellation *int64
	}{
		{name: "current missing", version: 16},
		{name: "legacy unexpected", version: 15, cancellation: &zero},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := synthetic()
			r.SchemaVersion = tc.version
			r.ArrivalsCancelledBeforeAdmission = tc.cancellation
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "report.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadRun(path); err == nil {
				t.Fatal("report with schema-incompatible arrival cancellation evidence was accepted")
			}
		})
	}
}

func TestReadRunRequiresSchema17AdmissionEvidence(t *testing.T) {
	zero := int64(0)
	for _, tc := range []struct {
		name     string
		version  int
		admitted *int64
	}{
		{name: "current missing", version: 17},
		{name: "legacy unexpected", version: 16, admitted: &zero},
		{name: "current negative", version: 17, admitted: func() *int64 { n := int64(-1); return &n }()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := synthetic()
			r.SchemaVersion = tc.version
			r.ArrivalsCancelledBeforeAdmission = &zero
			r.ArrivalsAdmitted = tc.admitted
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "report.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadRun(path); err == nil {
				t.Fatal("report with schema-incompatible admitted-arrival evidence was accepted")
			}
		})
	}
}

func TestComparisonRequiresMatchingMixProvenance(t *testing.T) {
	old, current := synthetic(), synthetic()
	old.Config.WorkloadRevision, current.Config.WorkloadRevision = "rev-1", "rev-1"
	old.Config.ProfileMixBasis, current.Config.ProfileMixBasis = "sanitized_analytics", "business_estimate"
	old.Config.ProfileMixReference, current.Config.ProfileMixReference = "usage-v1", "planning-v1"
	var out strings.Builder
	writeComparison(&out, old, current)
	if !strings.Contains(out.String(), "NOT a controlled comparison") {
		t.Fatalf("comparison did not reject changed provenance: %s", out.String())
	}
}
func TestNoPrivateTargetInFixture(t *testing.T) {
	r := synthetic()
	if !strings.Contains(r.Target, "example.com") {
		t.Fatal("fixture must use reserved documentation domain")
	}
}

func TestGeneratorHealthReportedWithoutAssumingServerBottleneck(t *testing.T) {
	r := synthetic()
	r.SchemaVersion = 10
	r.Generator = &generatorhealth.Summary{
		Samples: 6, ObservedSeconds: 2, SamplingIntervalMS: 250, MaxSampleGapMS: 251, SampleCollectionTotalMS: 2.4, SampleCollectionMaxMS: 0.5, PeakHeapAllocBytes: 32 << 20,
		PeakGoroutines: 21, GCCycles: 1, GoCPUValid: true,
		GoCPUUtilizationRatio: 0.96, ProcessSamples: 6, ProcessCPUSamples: 5, ProcessCPUValid: true,
		PeakProcessRSSBytes: 64 << 20, PeakProcessCPUUtilizationRatio: 0.95,
	}
	var output bytes.Buffer
	Write(&output, r, nil, nil)
	for _, phrase := range []string{"Load-generator runtime", "Generator sampler", "maximum sample gap", "Go runtime CPU activity", "Validate generator headroom", "Load-generator OS process", "Peak sampled generator process CPU", "SERVER UPGRADE: NOT JUSTIFIED"} {
		if !strings.Contains(output.String(), phrase) {
			t.Fatalf("missing %q in output: %s", phrase, output.String())
		}
	}
}

func TestErrorUncertaintyDoesNotMisrepresentSmallPassingSample(t *testing.T) {
	r := synthetic() // 21 requests, zero failures, configured 1% error budget.
	var output bytes.Buffer
	Write(&output, r, nil, nil)
	if !strings.Contains(output.String(), "one-sided 95% upper bound") ||
		!strings.Contains(output.String(), "NOT statistically established") ||
		!strings.Contains(output.String(), "299 independent error-free operations") {
		t.Fatalf("missing conservative error-rate interpretation: %s", output.String())
	}
	if r.Outcome != "PASS" {
		t.Fatal("observed threshold PASS must not be silently recast as statistical certification")
	}
}

func TestErrorUncertaintyReportsStatisticalAssumptions(t *testing.T) {
	r := synthetic()
	r.Metrics.Total = 1000
	r.Metrics.Success = 1000
	var output bytes.Buffer
	Write(&output, r, nil, nil)
	if !strings.Contains(output.String(), "independence and stationarity") ||
		!strings.Contains(output.String(), "does not validate sustained capacity") {
		t.Fatalf("statistical assumptions absent: %s", output.String())
	}
}
