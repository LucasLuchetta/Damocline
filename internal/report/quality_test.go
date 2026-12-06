package report

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/calibration"
	"github.com/LucasLuchetta/Damocline/internal/generatorhealth"
)

func validSyntheticQualityRun() Result {
	testRuntime := qualityTestRuntime()
	return Result{
		ElapsedSeconds: 10, ObservationSeconds: 10,
		Config: RunConfig{Users: 10, MaxRPS: 100, Mode: "arrival", ArrivalRate: 10, Duration: "10s"},
		Metrics: MetricSet{
			Total: 100, Success: 100,
			HTTP: HTTPDiagnostics{FailureClassificationVersion: 1},
		},
		Journeys:          MetricSet{Total: 100, Success: 100},
		IterationsStarted: 100, IterationsCompleted: 100, ArrivalsScheduled: 100,
		Generator: &generatorhealth.Summary{Samples: 10, GoCPUValid: true, ProcessSamples: 10, ProcessCPUValid: true,
			LogicalCPUs: testRuntime.LogicalCPUs, GOMAXPROCS: testRuntime.GOMAXPROCS,
			CPUCapacityCores: testRuntime.CPUCapacityCores, CPUCapacitySource: testRuntime.CPUCapacitySource,
			CPUCapacityKnown: testRuntime.CPUCapacityKnown},
		Outcome: "PASS",
	}
}

func validGeneratorIdentity() GeneratorIdentity {
	return GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: strings.Repeat("a", 40)}
}

func TestGeneratorGuardrailTriggerRequiresMatchingPolicyAndConsecutiveSamples(t *testing.T) {
	policy := generatorhealth.Guardrails{MaxProcessCPUPercent: 75, MaxProcessRSSBytes: 512 * 1024 * 1024, ConsecutiveSamples: 3}
	cpu := generatorhealth.GuardrailTrigger{Resource: "generator_process_cpu", ObservedCPUPercent: 80, LimitCPUPercent: 75, ConsecutiveSamples: 3, SampleNumber: 5, ElapsedMS: 1000}
	rss := generatorhealth.GuardrailTrigger{Resource: "generator_process_rss", ObservedRSSBytes: policy.MaxProcessRSSBytes + 1, LimitRSSBytes: policy.MaxProcessRSSBytes, ConsecutiveSamples: 3, SampleNumber: 5, ElapsedMS: 1000}
	for _, trigger := range []generatorhealth.GuardrailTrigger{cpu, rss} {
		if !validGuardrailTrigger(policy, trigger) {
			t.Fatalf("valid trigger rejected: %+v", trigger)
		}
	}
	bad := cpu
	bad.ConsecutiveSamples = 2
	if validGuardrailTrigger(policy, bad) {
		t.Fatal("trigger with a different consecutive sample count was accepted")
	}
	bad = rss
	bad.ObservedRSSBytes = bad.LimitRSSBytes
	if validGuardrailTrigger(policy, bad) {
		t.Fatal("trigger at, rather than above, the RSS limit was accepted")
	}
}

func TestSchema24CleanupEvidenceRequiresDELETE(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 24
	r.Steps = []StepResult{{Name: "cleanup", Method: "GET", Cleanup: true}}
	q := AssessQuality(r)
	if q.State != QualityInvalid || !containsFinding(q.Findings, "Cleanup steps must use DELETE.") {
		t.Fatalf("non-DELETE cleanup evidence was accepted: %+v", q)
	}
	r.Steps[0].Method = http.MethodDelete
	q = AssessQuality(r)
	if containsFinding(q.Findings, "Cleanup steps must use DELETE.") {
		t.Fatalf("DELETE cleanup evidence was rejected: %+v", q)
	}
}

func containsFinding(findings []string, want string) bool {
	for _, finding := range findings {
		if finding == want {
			return true
		}
	}
	return false
}

func qualityTestRuntime() calibration.Runtime {
	runtime := calibration.CurrentRuntime()
	if runtime.LogicalCPUs < 1 {
		runtime.LogicalCPUs = 1
	}
	if runtime.GOMAXPROCS < 1 {
		runtime.GOMAXPROCS = 1
	}
	runtime.CPUCapacityCores = float64(min(runtime.LogicalCPUs, runtime.GOMAXPROCS))
	runtime.CPUCapacitySource = "test_fixture_runtime_capacity"
	runtime.CPUCapacityKnown = true
	return runtime
}

func generatorFromRuntime(runtime calibration.Runtime) calibration.Generator {
	return calibration.Generator{
		OS: runtime.OS, Arch: runtime.Arch, LogicalCPUs: runtime.LogicalCPUs,
		GOMAXPROCS: runtime.GOMAXPROCS, CPUCapacityCores: runtime.CPUCapacityCores,
		CPUCapacitySource: runtime.CPUCapacitySource, CPUCapacityKnown: runtime.CPUCapacityKnown,
		GoVersion: runtime.GoVersion, RunnerVersion: runtime.RunnerVersion,
	}
}

func TestQualityKeepsAttachedCalibrationLimitedWhileTargetEvidenceIsUnknown(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 10
	local := qualityTestRuntime()
	r.Generator.GOMAXPROCS = local.GOMAXPROCS
	r.Generator.ObservedSeconds = 10
	r.Generator.SamplingIntervalMS = 250
	r.Generator.SampleCollectionTotalMS = 1
	r.Generator.SampleCollectionMaxMS = 0.5
	r.Generator.MaxSampleGapMS = 250
	r.Generator.ProcessCPUSamples = r.Generator.ProcessSamples
	r.Generator.PeakProcessRSSBytes = 4096
	r.Generator.GoCPUCapacitySeconds = 10
	r.Generator.PeakHeapAllocBytes = 1024
	r.Generator.PeakGoroutines = 2
	rec, err := calibration.NewRecord(time.Now().Add(-time.Minute), time.Now(),
		generatorFromRuntime(local),
		calibration.Fixture{NetworkMode: "loopback_same_host_separate_process", WorkloadModel: "open_loop_journey_arrivals", Method: "GET", HealthyResponseBytes: 4096, HealthyDelay: "20ms", StageDuration: "5s", SoakDuration: "30s", StageUsers: 10, MaximumRPS: 100, Repeats: 1, HealthyRates: []int{2, 5, 10}},
		[]calibration.Stage{{ArrivalRate: 2, Scheduled: 10, Started: 10, Completed: 10, Outcome: "PASS"}, {ArrivalRate: 5, Scheduled: 25, Started: 25, Completed: 25, Outcome: "PASS"}, {ArrivalRate: 10, Scheduled: 50, Started: 50, Completed: 50, Outcome: "PASS"}}, "REFERENCE_SMOKE_PASSED")
	if err != nil {
		t.Fatal(err)
	}
	referenceWorkloadFingerprint, err := calibration.ReferenceWorkloadFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	r.Config.WorkloadFingerprint = referenceWorkloadFingerprint
	r.Steps = []StepResult{{Profile: "default", Name: "work", Method: "GET", Path: "/work", Metrics: MetricSet{Total: 100, Success: 100}, HTTPTrace: HTTPTrace{RateWaitCount: 100}}}
	r.ArrivalsScheduled = 100
	r.SchedulerLagSamples = 100
	r.SchedulerLagMethod = "monotonic_slot_to_admission"
	r.Calibration = &CalibrationEvidence{Record: rec, Coverage: calibration.Coverage{Status: "INCONCLUSIVE", Dimensions: []calibration.Dimension{
		{Name: "response_shape", Status: "UNVERIFIED", Reason: "unknown"}, {Name: "fixture_identity", Status: "UNVERIFIED", Reason: "unknown"},
	}}}
	q := AssessQuality(r)
	if q.State != QualityLimited || !strings.Contains(strings.Join(q.Findings, " "), "response shape and controlled fixture identity") {
		t.Fatalf("attached fixed-fixture calibration cannot upgrade unknown target evidence: %+v", q)
	}
	r.SchemaVersion = 12
	if got := AssessDeclaredWorkloadShape(r, rec); got.Status != "UNVERIFIED" {
		t.Fatalf("legacy report cannot prove connection policy: %+v", got)
	}
	r.SchemaVersion = 14
	r.Config.ConnectionPolicy = "reuse"
	if got := AssessDeclaredWorkloadShape(r, rec); got.Status != "MATCHED" {
		t.Fatalf("reconstructed reference step should match: %+v", got)
	}
	r.Config.ConnectionPolicy = "new_per_request"
	if got := AssessDeclaredWorkloadShape(r, rec); got.Status != "OUTSIDE_REFERENCE" {
		t.Fatalf("new connection policy must be outside the reuse-only fixture: %+v", got)
	}
	r.Config.ConnectionPolicy = "reuse"
	r.Steps[0].Path = "/changed"
	if got := AssessDeclaredWorkloadShape(r, rec); got.Status != "OUTSIDE_REFERENCE" {
		t.Fatalf("changed saved path must fail closed: %+v", got)
	}
	r.Steps[0].Path = "/work"
	observedSize := AssessObservedResponseSize(r, int64(rec.Fixture.HealthyResponseBytes))
	observedLatency := AssessObservedResponseLatency(r)
	workloadShape := AssessDeclaredWorkloadShape(r, rec)
	r.Calibration.Coverage.Dimensions = append(r.Calibration.Coverage.Dimensions, observedSize, observedLatency, workloadShape)
	q = AssessQuality(r)
	if q.State != QualityLimited || !strings.Contains(strings.Join(q.Findings, " "), "complete per-step evidence is insufficient") {
		t.Fatalf("missing observed body sizes must remain limited: %+v", q)
	}
	observedIndex := -1
	for i := range r.Calibration.Coverage.Dimensions {
		if r.Calibration.Coverage.Dimensions[i].Name == "observed_response_size" {
			observedIndex = i
			break
		}
	}
	if observedIndex < 0 {
		t.Fatal("observed response-size dimension missing")
	}
	r.Calibration.Coverage.Dimensions[observedIndex].Status = "MATCHED"
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("persisted response-size MATCHED status must be recomputed: %+v", q)
	}
	body := ResponseBodyDiagnostics{CompleteObservations: 100, MinBytes: 4096, MaxBytes: 4096, TotalBytes: 409600}
	http := HTTPDiagnostics{StatusCodes: map[int]int{200: 100}, Status2xx: 100}
	step := StepResult{Profile: "default", Name: "work", Method: "GET", Path: "/work",
		Metrics:   MetricSet{Total: 100, Success: 100, P50MS: 20, P95MS: 30, HTTP: http, ResponseBody: body},
		HTTPTrace: HTTPTrace{RequestAttemptCount: 100, WriteCount: 100, RateWaitCount: 100, FirstByteCount: 100, FirstByteMS: 2000, BodyCount: 100, CompleteCount: 100},
	}
	r.Metrics.HTTP = http
	r.Metrics.ResponseBody = body
	r.Steps = []StepResult{step}
	r.Metrics.Total, r.Metrics.Success, r.Metrics.Failures = 100, 100, 0
	r.Calibration.Coverage.Dimensions[observedIndex] = AssessObservedResponseSize(r, int64(rec.Fixture.HealthyResponseBytes))
	for i := range r.Calibration.Coverage.Dimensions {
		if r.Calibration.Coverage.Dimensions[i].Name == "observed_response_latency" {
			r.Calibration.Coverage.Dimensions[i] = AssessObservedResponseLatency(r)
		}
	}
	q = AssessQuality(r)
	if q.State != QualityLimited || !strings.Contains(strings.Join(q.Findings, " "), "response timing distribution and endpoint identity remain unverified") {
		t.Fatalf("matching fixed body size cannot certify the broader response envelope: %+v", q)
	}
	for i := range r.Calibration.Coverage.Dimensions {
		if r.Calibration.Coverage.Dimensions[i].Name == "observed_response_latency" {
			r.Calibration.Coverage.Dimensions[i].Status = "OUTSIDE_REFERENCE"
		}
	}
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("persisted response-latency status must be recomputed: %+v", q)
	}
	for i := range r.Calibration.Coverage.Dimensions {
		if r.Calibration.Coverage.Dimensions[i].Name == "observed_response_latency" {
			r.Calibration.Coverage.Dimensions[i] = AssessObservedResponseLatency(r)
		}
	}
	r.Calibration.Coverage.Dimensions[observedIndex].Status = "OUTSIDE_REFERENCE"
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("persisted response-size mismatch must be recomputed: %+v", q)
	}
	r.Calibration.Coverage.Dimensions = []calibration.Dimension{{Name: "arrival_rate", Status: "MATCHED", Reason: "matched"}}
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("missing mandatory unknowns should invalidate calibration coverage: %+v", q)
	}
}

func TestQualityLimitsMaterialSamplerCollectionWallTime(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 10
	r.Generator = &generatorhealth.Summary{
		Samples: 10, ObservedSeconds: 10, SamplingIntervalMS: 1000,
		SampleCollectionTotalMS: 500, SampleCollectionMaxMS: 100,
		MaxSampleGapMS: 1000, GOMAXPROCS: 1, GoCPUCapacitySeconds: 10,
		GoCPUValid: true, ProcessSamples: 10, ProcessCPUSamples: 9,
		ProcessCPUValid: true, PeakProcessRSSBytes: 4096,
		PeakHeapAllocBytes: 1024, PeakGoroutines: 2,
	}
	q := AssessQuality(r)
	if q.State != QualityLimited || !strings.Contains(strings.Join(q.Findings, " "), "occupied at least 5% of the observation window") {
		t.Fatalf("material sampler collection time should limit quality: %+v", q)
	}
	r.Generator.SampleCollectionTotalMS = 499.9
	q = AssessQuality(r)
	if strings.Contains(strings.Join(q.Findings, " "), "occupied at least 5% of the observation window") {
		t.Fatalf("collection time below the declared screen should not trigger it: %+v", q)
	}
}

func TestControlledReferenceClaimWithoutCalibrationCannotUpgradeQuality(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 15
	r.Target = "http://127.0.0.1"
	r.Config.ConnectionPolicy = "reuse"
	r.ReferenceEvidence = &ControlledReferenceEvidence{
		Kind:               "calibrator_child_process_loopback_soak_v1",
		FixtureFingerprint: strings.Repeat("a", 64),
		ServerReceived:     100, ServerCompleted: 100, ServerSuccess: 100,
	}
	q := AssessQuality(r)
	if q.State == QualityValid {
		t.Fatalf("unattached controlled evidence must not produce a positive state: %+v", q)
	}
}

func TestControlledReferenceEvidenceRejectsAlteredFixtureFingerprint(t *testing.T) {
	now := time.Now().UTC()
	local := qualityTestRuntime()
	rec, err := calibration.NewRecord(now.Add(-time.Minute), now,
		generatorFromRuntime(local),
		calibration.Fixture{NetworkMode: "loopback_same_host_separate_process", WorkloadModel: "open_loop_journey_arrivals", Method: "GET", HealthyResponseBytes: 4096, HealthyDelay: "20ms", StageDuration: "5s", SoakDuration: "30s", StageUsers: 10, MaximumRPS: 100, Repeats: 1, HealthyRates: []int{2, 5, 10}},
		[]calibration.Stage{{ArrivalRate: 2, Scheduled: 10, Started: 10, Completed: 10, Outcome: "PASS"}, {ArrivalRate: 5, Scheduled: 25, Started: 25, Completed: 25, Outcome: "PASS"}, {ArrivalRate: 10, Scheduled: 50, Started: 50, Completed: 50, Outcome: "PASS"}}, "REFERENCE_SMOKE_PASSED")
	if err != nil {
		t.Fatal(err)
	}
	r := validSyntheticQualityRun()
	r.SchemaVersion = 15
	r.Target = "http://127.0.0.1"
	r.Calibration = &CalibrationEvidence{Record: rec}
	r.ReferenceEvidence = &ControlledReferenceEvidence{Kind: "calibrator_child_process_loopback_soak_v1", FixtureFingerprint: strings.Repeat("a", 64)}
	if controlledReferenceEvidenceValid(r) {
		t.Fatal("altered controlled-fixture fingerprint was accepted")
	}
}

func TestControlledReferenceSchedulerLagRequiresCompleteSamplesAndFixtureBounds(t *testing.T) {
	base := validSyntheticQualityRun()
	base.ArrivalsScheduled = 300
	base.SchedulerLagSamples = 300
	base.SchedulerLagMethod = calibration.SchedulerDispatchLagMethod
	base.SchedulerLagP95MS = calibration.ReferenceSoakSchedulerLagP95LimitMS
	base.SchedulerLagMaxMS = calibration.ReferenceSoakSchedulerLagMaxLimitMS - 0.001
	if !controlledReferenceSchedulerLagValid(base) {
		t.Fatal("complete scheduler observations on the inclusive p95 bound should pass")
	}
	cases := []struct {
		name   string
		mutate func(*Result)
	}{
		{name: "missing sample", mutate: func(r *Result) { r.SchedulerLagSamples-- }},
		{name: "unknown method", mutate: func(r *Result) { r.SchedulerLagMethod = "unknown" }},
		{name: "p95 outside", mutate: func(r *Result) { r.SchedulerLagP95MS = calibration.ReferenceSoakSchedulerLagP95LimitMS + 0.001 }},
		{name: "maximum boundary", mutate: func(r *Result) { r.SchedulerLagMaxMS = calibration.ReferenceSoakSchedulerLagMaxLimitMS }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := base
			tc.mutate(&got)
			if controlledReferenceSchedulerLagValid(got) {
				t.Fatal("unqualified scheduler lag evidence was accepted")
			}
		})
	}
}

func TestDeclaredWorkloadShapeDoesNotTrustFingerprintForUnpersistedShape(t *testing.T) {
	r := Result{SchemaVersion: 13, Config: RunConfig{WorkloadFingerprint: "sha256:" + strings.Repeat("a", 64)}}
	runtimeInfo := qualityTestRuntime()
	rec, err := calibration.NewRecord(time.Now().Add(-time.Minute), time.Now(), generatorFromRuntime(runtimeInfo),
		calibration.Fixture{NetworkMode: "loopback_same_host_separate_process", WorkloadModel: "open_loop_journey_arrivals", Method: "GET", HealthyResponseBytes: 4096, HealthyDelay: "20ms", StageDuration: "5s", SoakDuration: "30s", StageUsers: 10, MaximumRPS: 100, Repeats: 1, HealthyRates: []int{2, 5, 10}},
		[]calibration.Stage{{ArrivalRate: 2, Scheduled: 10, Started: 10, Completed: 10, Outcome: "PASS"}, {ArrivalRate: 5, Scheduled: 25, Started: 25, Completed: 25, Outcome: "PASS"}, {ArrivalRate: 10, Scheduled: 50, Started: 50, Completed: 50, Outcome: "PASS"}}, "REFERENCE_SMOKE_PASSED")
	if err != nil {
		t.Fatal(err)
	}
	if got := AssessDeclaredWorkloadShape(r, rec); got.Status != "UNVERIFIED" {
		t.Fatalf("missing persisted steps cannot be inferred from a digest: %+v", got)
	}
}

func TestSchemaThirteenRequiresReconciledNamedWindowLedgers(t *testing.T) {
	http := HTTPDiagnostics{StatusCodes: map[int]int{200: 1}, Status2xx: 1}
	body := ResponseBodyDiagnostics{CompleteObservations: 1, MinBytes: 1, MaxBytes: 1, TotalBytes: 1}
	metrics := MetricSet{Total: 1, Success: 1, P50MS: 10, P95MS: 10, P99MS: 10, HTTP: http, ResponseBody: body}
	r := validSyntheticQualityRun()
	r.SchemaVersion = 13
	r.Config.Mode = "closed"
	r.Generator = nil
	r.Metrics = metrics
	trace := HTTPTrace{RateWaitCount: 1, RequestAttemptCount: 1, CompleteCount: 1, FirstByteCount: 1, BodyCount: 1}
	r.Steps = []StepResult{{Name: "read", Metrics: metrics, HTTPTrace: trace}}
	r.Windows = []WindowResult{{StartSeconds: 0, EndSeconds: 1, Metrics: metrics,
		Steps: []WindowMetric{{Name: "read", Metrics: metrics}}}}
	if q := AssessQuality(r); q.State == QualityInvalid {
		t.Fatalf("consistent named window ledgers were rejected: %+v", q)
	}
	r.Windows[0].Steps = nil
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("missing per-step window ledger was trusted: %+v", q)
	}
	r.Windows[0].Steps = []WindowMetric{{Name: "read", Metrics: metrics}}
	r.Windows[0].Steps[0].Metrics.P95MS = math.NaN()
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("non-finite window latency was trusted: %+v", q)
	}
}

func TestSchemaTwentyTwoRequiresReconciledWindowJourneyLedger(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = CurrentSchemaVersion
	r.GeneratorIdentity = validGeneratorIdentity()
	r.StatisticalMethods = CurrentStatisticalMethods()
	r.Config.WindowDuration = "1s"
	r.Config.Mode = "arrival"
	r.Config.ArrivalRate = 2
	r.Config.ConnectionPolicy = "reuse"
	r.Config.MaxErrorRate = 0.01
	r.Config.Users, r.Config.MaxRPS, r.Config.P95LimitMS = 2, 10, 100
	r.Config.MinSamplesPerStep = 1
	r.Config.WindowDuration = "1s"
	r.Config.Duration = "1s"
	r.ObservationSeconds, r.ElapsedSeconds = 1, 1
	admitted := int64(2)
	cancelledBeforeAdmission := int64(0)
	r.ArrivalsAdmitted, r.ArrivalsCancelledBeforeAdmission = &admitted, &cancelledBeforeAdmission
	r.ArrivalsScheduled = 2
	r.SchedulerLagSamples, r.SchedulerLagMethod = 2, "scheduled_start_to_dispatch"
	r.Generator = &generatorhealth.Summary{Samples: 10, ObservedSeconds: 1, SamplingIntervalMS: 250, MaxSampleGapMS: 250,
		LogicalCPUs: 1, GOMAXPROCS: 1, CPUCapacityCores: 1, CPUCapacitySource: "test", CPUCapacityKnown: true,
		PeakHeapAllocBytes: 1, PeakGoroutines: 1, GoCPUValid: true, GoCPUCapacitySeconds: 1,
		ProcessSamples: 10, ProcessCPUSamples: 10, PeakProcessRSSBytes: 1, ProcessCPUValid: true}
	r.IterationsStarted, r.IterationsCompleted = 2, 2
	r.Metrics = MetricSet{Total: 2, Success: 2, HTTP: HTTPDiagnostics{FailureClassificationVersion: 1}}
	trace := HTTPTrace{RateWaitCount: 2, RequestAttemptCount: 2, CompleteCount: 2, FirstByteCount: 2, BodyCount: 2, WriteCount: 2}
	r.Steps = []StepResult{{Name: "step", Method: "GET", Path: "/", Metrics: r.Metrics, HTTPTrace: trace}}
	r.Journeys = MetricSet{Total: 2, Success: 2}
	r.Windows = []WindowResult{{StartSeconds: 0, EndSeconds: 1, Metrics: r.Metrics, Steps: []WindowMetric{{Name: "step", Metrics: r.Metrics}}, Journeys: MetricSet{Total: 2, Success: 2}}}
	if q := AssessQuality(r); q.State == QualityInvalid {
		t.Fatalf("reconciled journey-window ledger was rejected: %+v", q)
	}
	r.Windows[0].Journeys = MetricSet{}
	if q := AssessQuality(r); q.State == QualityInvalid {
		t.Fatalf("empty journey-window ledger should represent zero observations: %+v", q)
	}
	r.Windows[0].Journeys = MetricSet{Total: 2, Success: 2}
	r.Windows[0].Profiles = []WindowMetric{{Name: "default", Metrics: MetricSet{Total: 2, Success: 2}}}
	r.Journeys = MetricSet{Total: 3, Success: 3}
	r.Profiles = []ProfileResult{{Name: "default", Weight: 1, SelectedStarts: 3, ActorsObserved: 1, Journeys: MetricSet{Total: 3, Success: 3}}}
	r.Config.Profiles = []ProfileConfig{{Name: "default", Weight: 1, DataVariability: DataVariabilityFixed}}
	r.Config.ProfileSelection = "per_journey_start"
	r.Windows[0].Profiles[0].Metrics = MetricSet{Total: 1, Success: 1}
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("profile and aggregate window journeys must reconcile: %+v", q)
	}
	r.Profiles[0].Journeys.Total, r.Profiles[0].Journeys.Success = 2, 2
	r.Profiles[0].SelectedStarts = 2
	r.Journeys.Total, r.Journeys.Success = 2, 2
	r.Windows[0].Profiles[0].Metrics = MetricSet{Total: 2, Success: 2}
	r.ProfileMix = ComputeProfileMix(r)
	if q := AssessQuality(r); q.State == QualityInvalid {
		t.Fatalf("reconciled profile and aggregate journey ledgers were rejected: %+v", q)
	}
	r.Windows[0].Journeys = MetricSet{Total: 3, Success: 3}
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("journey-window totals above run totals were trusted: %+v", q)
	}
	r.Windows[0].Journeys = MetricSet{Total: 2, Success: 2}
	r.Profiles[0].Name = "unconfigured"
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("schema-v26 workflow name not present in configuration was trusted: %+v", q)
	}
}

func TestSchemaThirteenAllowsOnlyFinalWindowToEndAtObservationHorizon(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 13
	r.ObservationSeconds = 1.3
	r.ElapsedSeconds = 1.3
	r.Config.WindowDuration = "1s"
	r.Windows = []WindowResult{{StartSeconds: 0, EndSeconds: 1}, {StartSeconds: 1, EndSeconds: 1.3}}
	if !validObservationWindowBounds(r) {
		t.Fatal("final observation window should end at the exact observation horizon")
	}
	r.Windows[1].EndSeconds = 2
	if validObservationWindowBounds(r) {
		t.Fatal("final observation window extending beyond the observation horizon was accepted")
	}
}

func TestSchemaTwentySevenValidatesProfileSessionScopes(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 27
	r.Config.Profiles = []ProfileConfig{{Name: "browse", Weight: 1}, {Name: "edit", Weight: 1}}
	r.Config.ProfileSelection = "per_journey_start"
	r.Config.ProfileSessionScopes = []string{"browse"}
	if q := AssessQuality(r); strings.Contains(strings.Join(q.Findings, " "), "Profile session scope") {
		t.Fatalf("valid workflow session scope failed its schema check: %+v", q)
	}
	r.Config.ProfileSessionScopes = []string{"browse", "browse"}
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("duplicate workflow session scope was trusted: %+v", q)
	}
	r.Config.ProfileSessionScopes = []string{"unknown"}
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("unknown workflow session scope was trusted: %+v", q)
	}
	r.SchemaVersion = 26
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("legacy report with unsupported workflow session scopes was trusted: %+v", q)
	}
}

func TestSchemaThirteenRejectsProfileWindowTotalsAboveRunLedger(t *testing.T) {
	r := Result{
		Config:   RunConfig{Profiles: []ProfileConfig{{Name: "browse"}}},
		Profiles: []ProfileResult{{Name: "browse", Journeys: MetricSet{Total: 2}}},
		Windows:  []WindowResult{{Profiles: []WindowMetric{{Name: "browse", Metrics: MetricSet{Total: 3}}}}},
	}
	if validWindowProfileTotals(r) {
		t.Fatal("profile journey windows cannot exceed the saved run-level profile ledger")
	}
	r.Windows[0].Profiles[0].Metrics.Total = 2
	if !validWindowProfileTotals(r) {
		t.Fatal("reconciled profile journey windows were rejected")
	}
}

func TestQualityNoLocalCapacityCertificateEvenForPerfectDelivery(t *testing.T) {
	r := validSyntheticQualityRun()
	q := AssessQuality(r)
	if q.State != QualityLimited || len(q.Findings) == 0 {
		t.Fatalf("apparently healthy but uncalibrated observation must be LIMITED: %+v", q)
	}
	data, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "VALID_WITHIN_ENVELOPE") {
		t.Fatal("cannot claim validated capacity")
	}
}

func TestSchemaEighteenRequiresVerifiedEffectiveCPUCapacity(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = CurrentSchemaVersion
	r.GeneratorIdentity = validGeneratorIdentity()
	r.StatisticalMethods = CurrentStatisticalMethods()
	r.Generator.GOMAXPROCS = 12
	r.Generator.CPUCapacityCores = 12
	r.Generator.CPUCapacitySource = "cgroup_cpu_limit_unavailable"
	r.Generator.CPUCapacityKnown = false
	if q := AssessQuality(r); q.State == QualityValid || !strings.Contains(strings.Join(q.Findings, " "), "Effective generator CPU capacity could not be established") {
		t.Fatalf("unknown CPU entitlement must limit measurement quality: %+v", q)
	}
	r.Generator.CPUCapacityKnown = true
	r.Generator.CPUCapacityCores = 13
	if q := AssessQuality(r); !strings.Contains(strings.Join(q.Findings, " "), "CPU capacity evidence is inconsistent") {
		t.Fatalf("capacity greater than GOMAXPROCS must be invalid: %+v", q)
	}
}

func TestSchemaNineteenRequiresLogicalCPUCapacityEvidence(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 19
	r.Generator.LogicalCPUs = 0
	if quality := AssessQuality(r); quality.State != QualityInvalid {
		t.Fatalf("missing logical CPU evidence must be invalid for schema 19: %+v", quality)
	}
	r = validSyntheticQualityRun()
	r.SchemaVersion = 19
	r.Generator.LogicalCPUs = 2
	r.Generator.CPUCapacityCores = 4
	if quality := AssessQuality(r); quality.State != QualityInvalid {
		t.Fatalf("capacity above logical CPUs must be invalid: %+v", quality)
	}
}

func TestQualityReconcilesResponseBodyShapeWithoutCertifyingIt(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 12
	r.Generator = &generatorhealth.Summary{
		Samples: 10, ObservedSeconds: 10, SamplingIntervalMS: 250,
		SampleCollectionTotalMS: 1, SampleCollectionMaxMS: 0.5, MaxSampleGapMS: 250,
		GOMAXPROCS: 1, PeakHeapAllocBytes: 1024, PeakGoroutines: 2,
		GoCPUCapacitySeconds: 10, GoCPUValid: true,
		ProcessSamples: 10, ProcessCPUSamples: 10, PeakProcessRSSBytes: 4096, ProcessCPUValid: true,
	}
	r.SchedulerLagSamples = r.ArrivalsScheduled
	r.SchedulerLagMethod = "synthetic deterministic fixture"
	r.Metrics.HTTP = HTTPDiagnostics{
		StatusCodes: map[int]int{200: 3},
		Status2xx:   3,
	}
	r.Metrics.ResponseBody = ResponseBodyDiagnostics{
		CompleteObservations: 3,
		MinBytes:             1,
		MaxBytes:             4,
		TotalBytes:           6,
	}
	if q := AssessQuality(r); q.State != QualityLimited {
		t.Fatalf("well-formed size observations alone cannot certify the envelope: %+v", q)
	}
	for name, mutate := range map[string]func(*Result){
		"response count mismatch": func(result *Result) {
			result.Metrics.ResponseBody.CompleteObservations = 2
		},
		"impossible byte total": func(result *Result) {
			result.Metrics.ResponseBody.TotalBytes = 2
		},
		"oversized count mismatch": func(result *Result) {
			result.Metrics.ResponseBody.OversizedObservations = 1
		},
	} {
		t.Run(name, func(t *testing.T) {
			invalid := r
			mutate(&invalid)
			if q := AssessQuality(invalid); q.State != QualityInvalid {
				t.Fatalf("inconsistent response-size evidence must be INVALID: %+v", q)
			}
		})
	}
}

func TestObservedResponseSizeCoverageUsesEveryStepAndConservativeStates(t *testing.T) {
	makeStep := func(complete, incomplete int64, minimum, maximum int64) StepResult {
		return StepResult{Metrics: MetricSet{
			HTTP: HTTPDiagnostics{StatusCodes: map[int]int{200: int(complete + incomplete)}, Status2xx: int(complete + incomplete)},
			ResponseBody: ResponseBodyDiagnostics{
				CompleteObservations:   complete,
				IncompleteObservations: incomplete,
				MinBytes:               minimum,
				MaxBytes:               maximum,
				TotalBytes:             complete * minimum,
			},
		}}
	}
	r := Result{SchemaVersion: 12, Steps: []StepResult{makeStep(3, 0, 4096, 4096)}}
	if got := AssessObservedResponseSize(r, 4096); got.Status != "MATCHED" {
		t.Fatalf("complete exact-size observations should match only the fixed size dimension: %+v", got)
	}
	r.Steps = append(r.Steps, makeStep(0, 0, 0, 0))
	if got := AssessObservedResponseSize(r, 4096); got.Status != "UNVERIFIED" {
		t.Fatalf("every named step needs complete evidence: %+v", got)
	}
	r.Steps[1] = makeStep(2, 0, 1024, 4096)
	if got := AssessObservedResponseSize(r, 4096); got.Status != "OUTSIDE_REFERENCE" {
		t.Fatalf("a variable size outside the exact fixture response should not match: %+v", got)
	}
	r.Steps = []StepResult{makeStep(1, 1, 4096, 4096)}
	if got := AssessObservedResponseSize(r, 4096); got.Status != "UNVERIFIED" {
		t.Fatalf("interrupted response reads cannot establish a complete size envelope: %+v", got)
	}
}

func TestLegacyMissingResponseBodyIsUnknownRatherThanZeroBytes(t *testing.T) {
	r := Result{SchemaVersion: 11, Steps: []StepResult{{Name: "read", Metrics: MetricSet{Total: 1, Success: 1}}}}
	if got := AssessObservedResponseSize(r, 0); got.Status != "UNVERIFIED" {
		t.Fatalf("a legacy report without body measurements must not be treated as a measured empty body: %+v", got)
	}
	r.SchemaVersion = 12
	r.Steps[0].Metrics.HTTP = HTTPDiagnostics{StatusCodes: map[int]int{200: 1}, Status2xx: 1}
	r.Steps[0].Metrics.ResponseBody = ResponseBodyDiagnostics{CompleteObservations: 1}
	if got := AssessObservedResponseSize(r, 0); got.Status != "MATCHED" {
		t.Fatalf("a recorded complete zero-byte body must remain distinct from a missing legacy value: %+v", got)
	}
}

func TestAssessObservedResponseLatencyRequiresSamplesAndChecksEveryStep(t *testing.T) {
	r := Result{SchemaVersion: 12, Steps: []StepResult{{Metrics: MetricSet{Total: 99, Success: 99, P50MS: 20, P95MS: 30}}}}
	if got := AssessObservedResponseLatency(r); got.Status != "UNVERIFIED" {
		t.Fatalf("sub-floor latency sample must be unverified: %+v", got)
	}
	r.Steps[0].Metrics = MetricSet{Total: 100, Success: 100, P50MS: 20, P95MS: 30}
	if got := AssessObservedResponseLatency(r); got.Status != "MATCHED" {
		t.Fatalf("well-sampled descriptive percentiles inside the fixture guardrail should match: %+v", got)
	}
	r.Steps = append(r.Steps, StepResult{Metrics: MetricSet{Total: 100, Success: 100, P50MS: 20, P95MS: 151}})
	if got := AssessObservedResponseLatency(r); got.Status != "OUTSIDE_REFERENCE" {
		t.Fatalf("an out-of-guardrail step must not be hidden by another step: %+v", got)
	}
}

func TestQualityLimitsStaleGeneratorSamplingAndRejectsMalformedSampling(t *testing.T) {
	base := validSyntheticQualityRun()
	base.SchemaVersion = 10
	base.Generator.ObservedSeconds = 10
	base.Generator.GOMAXPROCS = 1
	base.Generator.SamplingIntervalMS = 250
	base.Generator.SampleCollectionTotalMS = 2
	base.Generator.SampleCollectionMaxMS = 0.5
	base.Generator.MaxSampleGapMS = 250
	base.Generator.ProcessSamples = base.Generator.Samples
	base.Generator.ProcessCPUSamples = base.Generator.ProcessSamples - 1
	base.Generator.PeakProcessRSSBytes = 4096
	base.Generator.GoCPUCapacitySeconds = 10
	base.Generator.PeakHeapAllocBytes = 1024
	base.Generator.PeakGoroutines = 2
	if q := AssessQuality(base); q.State != QualityLimited {
		t.Fatalf("valid bounded sampler should preserve the existing limited envelope: %+v", q)
	}
	stale := base
	staleGenerator := *base.Generator
	staleGenerator.MaxSampleGapMS = 501
	stale.Generator = &staleGenerator
	q := AssessQuality(stale)
	if q.State != QualityLimited || !strings.Contains(strings.Join(q.Findings, " "), "sampling has a gap") {
		t.Fatalf("stale sampling gap was not exposed: %+v", q)
	}
	zero := base
	zeroGenerator := *base.Generator
	zeroGenerator.PeakProcessRSSBytes = 0
	zero.Generator = &zeroGenerator
	if q := AssessQuality(zero); q.State != QualityLimited || !strings.Contains(strings.Join(q.Findings, " "), "no resident-memory value") {
		t.Fatalf("zero process RSS was not exposed as limited evidence: %+v", q)
	}
	for name, mutate := range map[string]func(*generatorhealth.Summary){
		"non-finite interval":               func(g *generatorhealth.Summary) { g.SamplingIntervalMS = math.NaN() },
		"sample counts exceed observations": func(g *generatorhealth.Summary) { g.ProcessSamples = g.Samples + 1 },
		"collection peak exceeds total":     func(g *generatorhealth.Summary) { g.SampleCollectionMaxMS = g.SampleCollectionTotalMS + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			r := base
			copy := *base.Generator
			mutate(&copy)
			r.Generator = &copy
			if q := AssessQuality(r); q.State != QualityInvalid {
				t.Fatalf("malformed sampler evidence was not INVALID: %+v", q)
			}
		})
	}
}

func TestQualityLimitsExcludedInvalidProcessSamples(t *testing.T) {
	r := validSyntheticQualityRun()
	r.Generator.InvalidProcessSamples = 1
	q := AssessQuality(r)
	if q.State != QualityLimited || !strings.Contains(strings.Join(q.Findings, " "), "process samples were zero or implausible and were excluded") {
		t.Fatalf("excluded invalid generator samples must limit evidence: %+v", q)
	}
	r.Generator.InvalidProcessSamples = -1
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("negative invalid-sample count must invalidate evidence: %+v", q)
	}
}

func TestQualityLimitsHighProcessCPUWithoutCallingItMalformed(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 10
	g := *r.Generator
	g.GOMAXPROCS = 1
	g.ObservedSeconds = 10
	g.SamplingIntervalMS = 250
	g.SampleCollectionTotalMS = 2
	g.SampleCollectionMaxMS = 0.5
	g.MaxSampleGapMS = 250
	g.ProcessSamples = g.Samples
	g.ProcessCPUSamples = g.ProcessSamples - 1
	g.ProcessCPUValid = true
	g.PeakProcessCPUUtilizationRatio = 1.3
	g.MeanProcessCPUUtilizationRatio = 1.3
	g.PeakProcessRSSBytes = 4096
	g.GoCPUCapacitySeconds = 10
	g.PeakHeapAllocBytes = 1024
	g.PeakGoroutines = 2
	r.Generator = &g
	q := AssessQuality(r)
	if q.State != QualityLimited || !strings.Contains(strings.Join(q.Findings, " "), "Mean generator process CPU reached at least 90%") {
		t.Fatalf("high process CPU should limit generator-quality evidence without being called invalid: %+v", q)
	}
}

func TestQualityUsesWindowMeanInsteadOfIsolatedProcessCPUPeak(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = 10
	g := *r.Generator
	g.GOMAXPROCS = 1
	g.ObservedSeconds = 10
	g.SamplingIntervalMS = 250
	g.SampleCollectionTotalMS = 2
	g.SampleCollectionMaxMS = 0.5
	g.MaxSampleGapMS = 250
	g.ProcessSamples = g.Samples
	g.ProcessCPUSamples = g.ProcessSamples - 1
	g.ProcessCPUValid = true
	g.PeakProcessRSSBytes = 4096
	g.PeakProcessCPUUtilizationRatio = 1.3
	g.MeanProcessCPUUtilizationRatio = 0.08
	g.GoCPUCapacitySeconds = 10
	g.PeakHeapAllocBytes = 1024
	g.PeakGoroutines = 2
	r.Generator = &g
	q := AssessQuality(r)
	if strings.Contains(strings.Join(q.Findings, " "), "sustained generator headroom") {
		t.Fatalf("an isolated interval peak should not be called sustained process CPU saturation: %+v", q)
	}
}

func TestGeneratorEvidenceIssueUsesMeanProcessCPU(t *testing.T) {
	r := validSyntheticQualityRun()
	g := *r.Generator
	g.PeakProcessRSSBytes = 4096
	g.PeakProcessCPUUtilizationRatio = 1.2
	g.MeanProcessCPUUtilizationRatio = 0.1
	r.Generator = &g
	if reason := GeneratorEvidenceIssue(r); reason != "" {
		t.Fatalf("transient process CPU peak rejected adequate mean headroom: %s", reason)
	}
	g.MeanProcessCPUUtilizationRatio = GeneratorUtilizationGuard
	r.Generator = &g
	if reason := GeneratorEvidenceIssue(r); reason == "" || !strings.Contains(reason, "CPU") {
		t.Fatalf("sustained process CPU guardrail not enforced: %s", reason)
	}
}

func TestQualityRejectsCorruptedAccounting(t *testing.T) {
	for _, mutate := range []func(*Result){
		func(r *Result) { r.Metrics.Success++ },
		func(r *Result) { r.Journeys.Failures++ },
		func(r *Result) { r.IterationsCompleted = 101 },
		func(r *Result) { r.ArrivalsDropped = 5 },
		func(r *Result) { r.ArrivalsDroppedLate = 1 },
		func(r *Result) { r.ObservationSeconds = -1 },
		func(r *Result) { r.Config.Users = 0 },
		func(r *Result) {
			r.Steps = []StepResult{{Name: "secret-route", Metrics: MetricSet{Total: 4, Success: 5}}}
		},
	} {
		r := validSyntheticQualityRun()
		mutate(&r)
		q := AssessQuality(r)
		if q.State != QualityInvalid {
			t.Fatalf("corrupted evidence not invalid: %+v %#v", q, r)
		}
		serial, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(serial), "secret-route") {
			t.Fatal("data quality output leaked a step name")
		}
	}
}

func TestQualityReconcilesCurrentIterationAndJourneyLedgers(t *testing.T) {
	for name, mutate := range map[string]func(*Result){
		"completed journey mismatch": func(r *Result) {
			r.Journeys.Total--
			r.Journeys.Success--
		},
		"unaccounted interrupted journey": func(r *Result) {
			r.IterationsCompleted--
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := validSyntheticQualityRun()
			r.SchemaVersion = CurrentSchemaVersion
			r.StatisticalMethods = CurrentStatisticalMethods()
			r.Config.ConnectionPolicy = "reuse"
			r.Generator = nil
			admitted := r.IterationsStarted
			r.ArrivalsAdmitted = &admitted
			zeroCancelledBeforeAdmission := int64(0)
			r.ArrivalsCancelledBeforeAdmission = &zeroCancelledBeforeAdmission
			mutate(&r)
			if q := AssessQuality(r); q.State != QualityInvalid {
				t.Fatalf("inconsistent iteration and journey ledgers must be INVALID: %+v", q)
			}
		})
	}

	r := validSyntheticQualityRun()
	r.SchemaVersion = CurrentSchemaVersion
	r.GeneratorIdentity = validGeneratorIdentity()
	r.StatisticalMethods = CurrentStatisticalMethods()
	r.Config.ConnectionPolicy = "reuse"
	r.Generator = nil
	admitted := r.IterationsStarted
	r.ArrivalsAdmitted = &admitted
	zeroCancelledBeforeAdmission := int64(0)
	r.ArrivalsCancelledBeforeAdmission = &zeroCancelledBeforeAdmission
	r.IterationsCompleted--
	r.Journeys.Total--
	r.Journeys.Success--
	r.Journeys.Cancelled++
	if q := AssessQuality(r); q.State == QualityInvalid {
		t.Fatalf("an explicitly accounted cancelled journey must remain arithmetically valid: %+v", q)
	}
}

func TestQualityReconcilesSchema17ArrivalBreakdown(t *testing.T) {
	r := validSyntheticQualityRun()
	r.SchemaVersion = CurrentSchemaVersion
	r.GeneratorIdentity = validGeneratorIdentity()
	r.StatisticalMethods = CurrentStatisticalMethods()
	r.Config.ConnectionPolicy = "reuse"
	r.Generator = nil
	r.ArrivalsScheduled = 100
	r.IterationsStarted = 90
	r.IterationsCompleted = 90
	admitted := int64(90)
	r.ArrivalsAdmitted = &admitted
	r.ArrivalsDropped = 10
	r.ArrivalsDroppedLate = 2
	r.ArrivalsDroppedBusy = 3
	cancelledBeforeAdmission := int64(5)
	r.ArrivalsCancelledBeforeAdmission = &cancelledBeforeAdmission
	r.Journeys = MetricSet{Total: 90, Success: 90}
	if q := AssessQuality(r); q.State == QualityInvalid {
		t.Fatalf("a conserved external-cancellation breakdown must remain arithmetically valid: %+v", q)
	}

	r.ArrivalsCancelledBeforeAdmission = nil
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("schema-v16 missing cancellation evidence must be INVALID: %+v", q)
	}
	r.ArrivalsCancelledBeforeAdmission = &cancelledBeforeAdmission
	r.ArrivalsAdmitted = nil
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("schema-v17 missing admission evidence must be INVALID: %+v", q)
	}
	negativeAdmission := int64(-1)
	r.ArrivalsAdmitted = &negativeAdmission
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("schema-v17 negative admission evidence must be INVALID: %+v", q)
	}
	r.ArrivalsAdmitted = &admitted
	cancelledBeforeAdmission = 4
	r.ArrivalsCancelledBeforeAdmission = &cancelledBeforeAdmission
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("nonconservative cancellation breakdown must be INVALID: %+v", q)
	}
	admitted = 89
	r.ArrivalsAdmitted = &admitted
	cancelledBeforeAdmission = 5
	r.ArrivalsCancelledBeforeAdmission = &cancelledBeforeAdmission
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("admitted starts must reconcile with worker-started iterations: %+v", q)
	}
	cancelledBeforeAdmission = 0
	r.Config.Mode = "closed"
	r.ArrivalsDropped = 0
	r.ArrivalsDroppedLate = 0
	r.ArrivalsDroppedBusy = 0
	r.ArrivalsScheduled = 0
	r.IterationsStarted = 90
	admitted = 0
	r.ArrivalsAdmitted = &admitted
	r.ArrivalsCancelledBeforeAdmission = &cancelledBeforeAdmission
	if q := AssessQuality(r); q.State == QualityInvalid {
		t.Fatalf("zero arrival cancellation evidence must be valid for a closed workload: %+v", q)
	}
	cancelledBeforeAdmission = 1
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("arrival cancellation evidence must be invalid for a closed workload: %+v", q)
	}
}

func TestQualitySeparatesMissingGeneratorAndSLOFailure(t *testing.T) {
	r := validSyntheticQualityRun()
	r.Outcome = "FAIL"
	r.Generator = nil
	r.Journeys.Cancelled = 2
	q := AssessQuality(r)
	if q.State != QualityLimited {
		t.Fatalf("failure need not imply corrupt measurement: %+v", q)
	}
	got := strings.Join(q.Findings, " ")
	if !strings.Contains(got, "Generator") || !strings.Contains(got, "cancelled") {
		t.Fatalf("missing limited evidence warning: %+v", q)
	}
}

func TestQualityRejectsInconsistentHTTPTraceCountsAndTotals(t *testing.T) {
	base := Result{SchemaVersion: 7, Metrics: MetricSet{Total: 1, Success: 1}, Journeys: MetricSet{Total: 1, Success: 1}, Outcome: "PASS", ElapsedSeconds: 1, ObservationSeconds: 1, Config: RunConfig{Users: 1, MaxRPS: 10}, IterationsStarted: 1, IterationsCompleted: 1}
	base.Steps = []StepResult{{Metrics: MetricSet{Total: 1, Success: 1}, HTTPTrace: HTTPTrace{RequestAttemptCount: 1, RateWaitCount: 1, CompleteCount: 1, WriteCount: 1, FirstByteCount: 1, BodyCount: 1}}}
	if quality := AssessQuality(base); quality.State == QualityInvalid {
		t.Fatalf("positive phase counts with zero duration sums can be valid below clock resolution: %+v", quality)
	}
	for name, mutate := range map[string]func(*HTTPTrace){
		"negative phase count":           func(t *HTTPTrace) { t.DNSCount = -1 },
		"non-finite duration":            func(t *HTTPTrace) { t.CompleteMS = math.NaN() },
		"negative connection wait count": func(t *HTTPTrace) { t.ConnectionWaitCount = -1 },
		"wait without reused connection": func(t *HTTPTrace) { t.ConnectionWaitCount = 1 },
		"missing rate wait":              func(t *HTTPTrace) { t.RateWaitCount = 0 },
		"body count exceeds first byte":  func(t *HTTPTrace) { t.BodyCount = 2 },
	} {
		r := base
		r.Steps = append([]StepResult(nil), base.Steps...)
		mutate(&r.Steps[0].HTTPTrace)
		if q := AssessQuality(r); q.State != QualityInvalid {
			t.Errorf("%s: expected INVALID, got %+v", name, q)
		}
	}
}

func TestQualityTreatsPreTraceSchemaAsUnknown(t *testing.T) {
	r := Result{SchemaVersion: 6, Metrics: MetricSet{Total: 1, Success: 1}, Journeys: MetricSet{Total: 1, Success: 1}, Outcome: "PASS", ElapsedSeconds: 1, ObservationSeconds: 1, Config: RunConfig{Users: 1, MaxRPS: 10}, IterationsStarted: 1, IterationsCompleted: 1, Steps: []StepResult{{Metrics: MetricSet{Total: 1, Success: 1}}}}
	if q := AssessQuality(r); q.State == QualityInvalid {
		t.Fatalf("historical report without HTTP phase fields must remain unknown, not invalid: %+v", q)
	}
}

func TestQualityRejectsInvalidObservedThinkTime(t *testing.T) {
	r := Result{SchemaVersion: 7, ElapsedSeconds: 1, ObservationSeconds: 1, Config: RunConfig{Users: 1, MaxRPS: 1}, ObservedThinkTimeMS: math.Inf(1), ThinkTimeObservations: 1}
	if q := AssessQuality(r); q.State != QualityInvalid {
		t.Fatalf("non-finite think time must invalidate v7 evidence: %+v", q)
	}
}

func TestQualityRejectsInconsistentHTTPDiagnostics(t *testing.T) {
	base := Result{SchemaVersion: 8, ElapsedSeconds: 1, ObservationSeconds: 1, Config: RunConfig{Users: 1, MaxRPS: 10}, Metrics: MetricSet{Total: 1, Success: 1}, Journeys: MetricSet{Total: 1, Success: 1}}
	for name, diagnostics := range map[string]HTTPDiagnostics{
		"status family mismatch":  {StatusCodes: map[int]int{302: 1}, Status2xx: 1},
		"invalid status code":     {StatusCodes: map[int]int{99: 1}},
		"negative classification": {NetworkTimeouts: -1},
	} {
		r := base
		r.Metrics.HTTP = diagnostics
		if q := AssessQuality(r); q.State != QualityInvalid {
			t.Errorf("%s: expected INVALID, got %+v", name, q)
		}
	}
}

func TestSchema20RequiresVersionedFailureClassificationEvidence(t *testing.T) {
	base := validSyntheticQualityRun()
	base.SchemaVersion = CurrentSchemaVersion
	base.GeneratorIdentity = validGeneratorIdentity()
	base.StatisticalMethods = CurrentStatisticalMethods()
	base.Config.ConnectionPolicy = "reuse"
	base.Generator = nil
	admitted := base.IterationsStarted
	base.ArrivalsAdmitted = &admitted
	zeroCancelledBeforeAdmission := int64(0)
	base.ArrivalsCancelledBeforeAdmission = &zeroCancelledBeforeAdmission
	if quality := AssessQuality(base); quality.State == QualityInvalid {
		t.Fatalf("valid schema-20 zero-failure evidence should remain arithmetically valid: %+v", quality)
	}

	missingVersion := base
	missingVersion.Metrics.HTTP.FailureClassificationVersion = 0
	if quality := AssessQuality(missingVersion); quality.State != QualityInvalid {
		t.Fatalf("schema-20 report without an explicit classification version must be INVALID: %+v", quality)
	}

	inconsistentCounters := base
	inconsistentCounters.Metrics.HTTP.DNSFailures = 1
	inconsistentCounters.Metrics.HTTP.TransportFailures = 1
	if quality := AssessQuality(inconsistentCounters); quality.State != QualityInvalid {
		t.Fatalf("DNS counter without matching classified failure evidence must be INVALID: %+v", quality)
	}

	legacy := base
	legacy.SchemaVersion = 19
	legacy.StatisticalMethods = StatisticalMethods{}
	legacy.Metrics.HTTP.FailureClassificationVersion = 0
	if quality := AssessQuality(legacy); quality.State == QualityInvalid {
		t.Fatalf("schema-19 report without v20-only classification fields must remain readable: %+v", quality)
	}
}

func TestHTTPDiagnosticsClassifiesBodyReadFailureAsTransportFailure(t *testing.T) {
	var diagnostics HTTPDiagnostics
	diagnostics.Record(http.StatusOK, "body_read", false, false, "")
	if diagnostics.Status2xx != 1 || diagnostics.StatusCodes[http.StatusOK] != 1 ||
		diagnostics.TransportFailures != 1 || diagnostics.NetworkTimeouts != 0 || diagnostics.TLSFailures != 0 {
		t.Fatalf("truncated successful-status response was not categorized consistently: %+v", diagnostics)
	}
}

func TestHTTPTraceTransportRetryInvariants(t *testing.T) {
	// One attempt whose reused connection failed and was retried once.
	retried := HTTPTrace{RequestAttemptCount: 1, RateWaitCount: 1, CompleteCount: 1, WriteCount: 2, FirstByteCount: 1, BodyCount: 1,
		ConnectionAcquireCount: 2, ConnectionReusedCount: 1, ConnectStartCount: 1, ConnectCount: 1, TransportRetryCount: 1}
	if !validHTTPTrace(retried, 36) {
		t.Fatal("v36 trace with one transparent retry must be valid")
	}
	unexplained := retried
	unexplained.TransportRetryCount = 0
	if validHTTPTrace(unexplained, 36) || validHTTPTrace(unexplained, 35) {
		t.Fatal("extra write without a recorded retry must stay invalid")
	}
	if validHTTPTrace(retried, 35) {
		t.Fatal("pre-v36 reports must not carry transport_retry_count")
	}
	for name, mutate := range map[string]func(*HTTPTrace){
		"retry without reused connection": func(t *HTTPTrace) { t.ConnectionReusedCount = 0 },
		"acquisitions beyond retries":     func(t *HTTPTrace) { t.ConnectionAcquireCount = 3; t.ConnectionReusedCount = 2 },
		"writes beyond retries":           func(t *HTTPTrace) { t.WriteCount = 3 },
		"negative retries":                func(t *HTTPTrace) { t.TransportRetryCount = -1 },
	} {
		trace := retried
		mutate(&trace)
		if validHTTPTrace(trace, 36) {
			t.Errorf("%s: expected invalid trace", name)
		}
	}
}

func TestCompleteArrivalScheduleRejectsMissingSlot(t *testing.T) {
	r := Result{SchemaVersion: 41, Outcome: "FAIL",
		Config:             RunConfig{Mode: "arrival", Duration: "15s", ArrivalRate: 32},
		ArrivalsScheduled:  479,
		ObservationSeconds: 15,
	}
	if validCompleteArrivalSchedule(r) {
		t.Fatal("479 of 480 configured slots accepted")
	}
	if q := AssessQuality(r); q.State != QualityInvalid || !containsFinding(q.Findings, "Scheduled arrivals do not match the configured observation duration and arrival rate.") {
		t.Fatalf("incomplete schedule not invalidated: %+v", q)
	}
	r.ArrivalsScheduled = 480
	if !validCompleteArrivalSchedule(r) {
		t.Fatal("complete schedule rejected")
	}
	r.ArrivalsScheduled = 481
	if validCompleteArrivalSchedule(r) {
		t.Fatal("extra slot accepted")
	}
	r.ArrivalsScheduled = 479
	r.Outcome = "ABORTED"
	if !validCompleteArrivalSchedule(r) {
		t.Fatal("externally aborted partial schedule rejected")
	}
	r.Outcome = "PASS"
	r.SchemaVersion = 40
	if !validCompleteArrivalSchedule(r) {
		t.Fatal("legacy schedule compatibility changed")
	}
}

func TestCompleteArrivalScheduleRequiresObservationDesign(t *testing.T) {
	base := Result{
		SchemaVersion:      41,
		Outcome:            "PASS",
		Config:             RunConfig{Mode: "arrival", Duration: "15s", ArrivalRate: 32},
		ArrivalsScheduled:  480,
		ObservationSeconds: 15,
	}
	if !validCompleteArrivalSchedule(base) {
		t.Fatal("complete observation rejected")
	}
	for name, mutate := range map[string]func(*Result){
		"missing duration":   func(r *Result) { r.Config.Duration = "" },
		"invalid duration":   func(r *Result) { r.Config.Duration = "unknown" },
		"missing rate":       func(r *Result) { r.Config.ArrivalRate = 0 },
		"short observation":  func(r *Result) { r.ObservationSeconds = 14.974 },
		"absent observation": func(r *Result) { r.ObservationSeconds = 0 },
		"nonfinite duration": func(r *Result) { r.ObservationSeconds = math.NaN() },
		"long observation":   func(r *Result) { r.ObservationSeconds = 16 },
	} {
		t.Run(name, func(t *testing.T) {
			r := base
			mutate(&r)
			if validCompleteArrivalSchedule(r) {
				t.Fatal("incomplete or contradictory observation accepted")
			}
			if q := AssessQuality(r); q.State != QualityInvalid || !containsFinding(q.Findings, "Scheduled arrivals do not match the configured observation duration and arrival rate.") {
				t.Fatalf("missing plan evidence did not fail closed: %+v", q)
			}
		})
	}
	base.Outcome = "ABORTED"
	base.ArrivalsScheduled = 1
	if !validCompleteArrivalSchedule(base) {
		t.Fatal("partial aborted ledger rejected by complete-plan check")
	}
}
