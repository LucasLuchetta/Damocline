package arrivalcampaign

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/campaign"
	"github.com/LucasLuchetta/Damocline/internal/config"
	"github.com/LucasLuchetta/Damocline/internal/generatorhealth"
	"github.com/LucasLuchetta/Damocline/internal/report"
)

func TestRequiredStartsPerSecondUsesSuccessiveGrowthAndReserve(t *testing.T) {
	got, err := RequiredStartsPerSecond(5, 25, 20)
	if err != nil || got != 8 {
		t.Fatalf("RequiredStartsPerSecond() = %d, %v; want 8", got, err)
	}
	if _, err := RequiredStartsPerSecond(100, 25, 20); err == nil {
		t.Fatal("demand beyond the safe arrival ceiling was accepted")
	}
}

func TestWithRunnerKeepsArrivalScheduleAndAbortsWithinBudget(t *testing.T) {
	base := validatedArrival(t)
	options := Options{Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2}
	calls := 0
	parent, cancel := context.WithCancel(context.Background())
	result, err := WithRunner(parent, base, options, func(ctx context.Context, v config.Validated) report.Result {
		calls++
		if v.Scenario.Mode != "arrival" || v.Scenario.ArrivalRate != 1 || v.Scenario.Users != 2 {
			t.Fatalf("phase controls changed units or worker limit: %+v", v.Scenario)
		}
		cancel()
		<-ctx.Done()
		return report.Result{Outcome: "ABORTED"}
	})
	if err != nil || result.Outcome != "ABORTED" || calls != 1 || len(result.Trials) != 1 {
		t.Fatalf("campaign = outcome %s, calls %d, err %v", result.Outcome, calls, err)
	}
}

func TestWithRunnerPersistsConfiguredStabilityPolicy(t *testing.T) {
	base := validatedSyntheticArrival(t)
	policy := campaign.DefaultStabilityPolicy()
	policy.MaxP95IncreasePercent = 75
	policy.MaxP95IncreaseMS = 25
	result, err := WithRunner(context.Background(), base, Options{
		Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2, Stability: policy,
	}, func(_ context.Context, phase config.Validated) report.Result {
		return syntheticArrivalPhase(phase, "PASS")
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.StabilityPolicy == nil || *result.StabilityPolicy != policy || result.Objectives == nil ||
		result.Objectives.MinimumObservationWindows != policy.MinimumWindows || result.Objectives.MinimumSamplesPerWindow != policy.MinimumSamplesPerWindow {
		t.Fatalf("configured arrival stability policy was not persisted with matching objectives: policy=%+v objectives=%+v", result.StabilityPolicy, result.Objectives)
	}
}

func TestValidateRejectsInvalidStabilityPolicyBeforeTraffic(t *testing.T) {
	base := validatedArrival(t)
	policy := campaign.DefaultStabilityPolicy()
	policy.MaxP95IncreaseMS = -1
	called := false
	_, err := WithRunner(context.Background(), base, Options{
		Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2, Stability: policy,
	}, func(context.Context, config.Validated) report.Result {
		called = true
		return report.Result{Outcome: "PASS"}
	})
	if err == nil || called {
		t.Fatalf("invalid arrival stability policy reached traffic: called=%v err=%v", called, err)
	}
}

func TestCooldownSeparatesArrivalTrialsAndPersistsRunIDs(t *testing.T) {
	base := validatedSyntheticArrival(t)
	cooldown := 25 * time.Millisecond
	var trialStarts []time.Time
	var snapshots []Result
	calls := 0
	result, err := WithRunnerProgress(context.Background(), base, Options{
		Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2, Cooldown: cooldown,
	}, func(_ context.Context, v config.Validated) report.Result {
		calls++
		if calls%2 == 1 {
			trialStarts = append(trialStarts, time.Now())
		}
		return syntheticArrivalPhase(v, "PASS")
	}, func(snapshot Result) error {
		snapshots = append(snapshots, snapshot)
		return nil
	})
	if err != nil || result.Outcome != "PASS" || result.Cooldown != cooldown.String() || len(result.Trials) != 2 ||
		result.Trials[0].RunID == "" || result.Trials[0].RunID == result.Trials[1].RunID || len(trialStarts) != 2 || trialStarts[1].Sub(trialStarts[0]) < cooldown {
		t.Fatalf("arrival campaign = outcome=%s calls=%d quality=%+v", result.Outcome, calls, report.AssessQuality(result.Trials[0].Phases[0].Run))
	}
	if result.Objectives == nil || result.StabilityPolicy == nil || result.Objectives.JourneyScope != "AGGREGATE_AND_EACH_WORKFLOW" ||
		result.Objectives.MinimumObservationWindows != result.StabilityPolicy.MinimumWindows || result.Objectives.MinimumSamplesPerWindow != result.StabilityPolicy.MinimumSamplesPerWindow {
		t.Fatalf("arrival campaign did not persist its matching predeclared objective and stability contracts: objectives=%+v stability=%+v", result.Objectives, result.StabilityPolicy)
	}
	if len(snapshots) < 7 || snapshots[len(snapshots)-1].ExecutionState != "COMPLETED" {
		t.Fatalf("arrival campaign did not persist its final state: %+v", snapshots)
	}
	foundPendingPhase := false
	for _, snapshot := range snapshots[:len(snapshots)-1] {
		if snapshot.ExecutionState != "RUNNING" || snapshot.Outcome != "INCONCLUSIVE" || snapshot.PendingTrial == nil || snapshot.PendingTrial.Outcome != "IN_PROGRESS" {
			t.Fatalf("arrival checkpoint overstated completion: %+v", snapshot)
		}
		if len(snapshot.PendingTrial.Phases) > 0 {
			foundPendingPhase = true
		}
	}
	if !foundPendingPhase {
		t.Fatal("arrival checkpoints did not retain completed phase evidence")
	}
}

func TestArrivalCancellationDuringCooldownPersistsAbortedTrial(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	firstTrialDone := make(chan struct{})
	go func() {
		<-firstTrialDone
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()
	base := validatedSyntheticArrival(t)
	calls := 0
	result, err := WithRunner(ctx, base, Options{Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 3, Cooldown: 100 * time.Millisecond}, func(_ context.Context, v config.Validated) report.Result {
		calls++
		if calls%2 == 0 {
			close(firstTrialDone)
		}
		return syntheticArrivalPhase(v, "PASS")
	})
	if err != nil || result.Outcome != "ABORTED" || len(result.Trials) != 2 || result.Trials[1].Outcome != "ABORTED" || result.Trials[1].AbortReason == "" || len(result.Trials[1].Phases) != 0 || calls != 2 {
		t.Fatalf("arrival cooldown cancellation was not retained as an aborted trial: %+v calls=%d err=%v", result, calls, err)
	}
}

func TestWithRunnerRejectsCalculatedDemandMismatch(t *testing.T) {
	base := validatedArrival(t)
	_, err := WithRunner(context.Background(), base, Options{Observation: 10 * time.Second, Recovery: 10 * time.Second,
		Repeats: 2, PeakRate: 2, GrowthPercent: 25, ReservePercent: 20}, func(context.Context, config.Validated) report.Result {
		t.Fatal("runner called after invalid demand validation")
		return report.Result{}
	})
	if err == nil {
		t.Fatal("mismatched scenario rate and calculated target were accepted")
	}
}

func TestArrivalCampaignRunsRecoveryAfterObservedSpikeFailure(t *testing.T) {
	base := validatedSyntheticArrival(t)
	var rates []int
	result, err := WithRunner(context.Background(), base, Options{
		Observation: 10 * time.Second, SpikeRate: 20, SpikeDuration: 10 * time.Second,
		Recovery: 10 * time.Second, Repeats: 2,
	}, func(_ context.Context, v config.Validated) report.Result {
		rates = append(rates, v.Scenario.ArrivalRate)
		outcome := "PASS"
		if v.Scenario.ArrivalRate == 20 {
			outcome = "FAIL"
		}
		return syntheticArrivalPhase(v, outcome)
	})
	if err != nil || result.Outcome != "FAIL" || len(rates) != 3 || rates[0] != 10 || rates[1] != 20 || rates[2] != 10 {
		t.Fatalf("spike campaign = outcome=%s rates=%v phase=%+v err=%v", result.Outcome, rates, result.Trials[0].Phases[0], err)
	}
	phases := result.Trials[0].Phases
	if len(phases) != 3 || phases[0].Name != "observation" || phases[1].Name != "spike" || phases[1].EvidenceState != "FAIL_OBSERVED" || phases[2].Name != "recovery" || phases[2].Run.Outcome != "PASS" {
		t.Fatalf("arrival campaign did not preserve the failed spike and passing recovery evidence: %+v", phases)
	}
}

func syntheticArrivalPhase(v config.Validated, outcome string) report.Result {
	total := int(v.Duration.Seconds()) * v.Scenario.ArrivalRate
	run := report.Result{
		SchemaVersion: report.CurrentSchemaVersion, StatisticalMethods: report.CurrentStatisticalMethods(),
		GeneratorIdentity: report.GeneratorIdentity{OS: "linux", Architecture: "amd64", GoVersion: "go1.24.0", RunnerIdentityMethod: "git_commit", RunnerIdentity: strings.Repeat("a", 40)},
		Name:              v.Scenario.Name, Target: v.Base.Scheme + "://" + v.Base.Host,
		Outcome: outcome, ElapsedSeconds: v.Duration.Seconds(), ObservationSeconds: v.Duration.Seconds(),
		Config: report.RunConfig{Mode: "arrival", Users: v.Scenario.Users, ArrivalRate: v.Scenario.ArrivalRate,
			MaxRPS: v.Scenario.MaxRPS, P95LimitMS: v.Scenario.P95LimitMS, MaxErrorRate: v.Scenario.MaxErrorRate,
			MinSamplesPerStep: v.Scenario.MinSamplesPerStep, RequestTimeout: v.Scenario.Timeout,
			Duration: v.Duration.String(), WindowDuration: v.Window.String(), WorkloadFingerprint: v.WorkloadFingerprint, ConnectionPolicy: "reuse"},
		Metrics:           report.MetricSet{Total: total, Success: total, P95MS: 100, P99MS: 100, HTTP: report.HTTPDiagnostics{FailureClassificationVersion: 1, StatusCodes: map[int]int{200: total}, Status2xx: total}, ResponseBody: report.ResponseBodyDiagnostics{CompleteObservations: int64(total)}},
		Journeys:          report.MetricSet{Total: total, Success: total, P95MS: 100, P99MS: 100},
		Steps:             []report.StepResult{{Name: "read", Method: http.MethodGet, Metrics: report.MetricSet{Total: total, Success: total, P95MS: 100, P99MS: 100, HTTP: report.HTTPDiagnostics{FailureClassificationVersion: 1, StatusCodes: map[int]int{200: total}, Status2xx: total}, ResponseBody: report.ResponseBodyDiagnostics{CompleteObservations: int64(total)}}, HTTPTrace: report.HTTPTrace{RequestAttemptCount: total, CompleteCount: total, WriteCount: total, DNSStartCount: total, RateWaitCount: total, DNSCount: total, ConnectCount: total, ConnectStartCount: total, TLSCount: total, TLSStartCount: total, FirstByteCount: total, BodyCount: total}}},
		Generator:         &generatorhealth.Summary{Samples: 5, GoCPUValid: true, GOMAXPROCS: 1, CPUCapacityCores: 1, CPUCapacitySource: "test", CPUCapacityKnown: true, LogicalCPUs: 1, ObservedSeconds: 10, SamplingIntervalMS: 1000, MaxSampleGapMS: 1000, GoCPUCapacitySeconds: 10, PeakHeapAllocBytes: 1, PeakGoroutines: 1, ProcessSamples: 5, ProcessCPUSamples: 5, ProcessCPUValid: true, PeakProcessRSSBytes: 1},
		ArrivalsScheduled: int64(total), ArrivalsAdmitted: int64Pointer(int64(total)), ArrivalsCancelledBeforeAdmission: int64Pointer(0), SchedulerLagSamples: int64(total), SchedulerLagMethod: "test",
		IterationsStarted: int64(total), IterationsCompleted: int64(total),
	}
	if outcome == "FAIL" {
		run.Metrics.Success, run.Metrics.Failures = 0, total
		run.Journeys.Success, run.Journeys.Failures = 0, total
		run.Steps[0].Metrics.Success, run.Steps[0].Metrics.Failures = 0, total
	}
	windowCount := int((v.Duration + v.Window - 1) / v.Window)
	for index := 0; index < windowCount; index++ {
		count := int(min(v.Window, v.Duration-time.Duration(index)*v.Window).Seconds()) * v.Scenario.ArrivalRate
		window := report.WindowResult{
			StartSeconds: float64(index) * v.Window.Seconds(), EndSeconds: min(float64(index+1)*v.Window.Seconds(), v.Duration.Seconds()),
			Metrics:  report.MetricSet{Total: count, Success: count, P95MS: 100, P99MS: 100, HTTP: report.HTTPDiagnostics{FailureClassificationVersion: 1, StatusCodes: map[int]int{200: count}, Status2xx: count}, ResponseBody: report.ResponseBodyDiagnostics{CompleteObservations: int64(count)}},
			Journeys: report.MetricSet{Total: count, Success: count, P95MS: 100, P99MS: 100},
			Steps:    []report.WindowMetric{{Name: "read", Metrics: report.MetricSet{Total: count, Success: count, P95MS: 100, P99MS: 100, HTTP: report.HTTPDiagnostics{FailureClassificationVersion: 1, StatusCodes: map[int]int{200: count}, Status2xx: count}, ResponseBody: report.ResponseBodyDiagnostics{CompleteObservations: int64(count)}}}},
		}
		if outcome == "FAIL" {
			window.Metrics.Success, window.Metrics.Failures = 0, count
			window.Steps[0].Metrics.Success, window.Steps[0].Metrics.Failures = 0, count
			window.Journeys.Success, window.Journeys.Failures = 0, count
		}
		run.Windows = append(run.Windows, window)
	}
	return run
}

func int64Pointer(value int64) *int64 { return &value }

func TestValidateRequiresBudgetToCoverBoundedPhaseDrains(t *testing.T) {
	base := validatedArrival(t)
	options := Options{Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2, Budget: 50 * time.Second}
	if err := Validate(base, options); err == nil {
		t.Fatal("explicit budget smaller than bounded phase drains was accepted")
	}
}

func TestValidateRejectsObservationWindowsTooWideForPhases(t *testing.T) {
	base := validatedArrival(t)
	base.Scenario.WindowDuration = "5s"
	base.Window = 5 * time.Second
	options := Options{Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2}
	if err := Validate(base, options); err == nil {
		t.Fatal("campaign with fewer than three observation windows was accepted")
	}
}

func TestLongRunRequiresStagingDeclarationExplicitApprovalAndBoundedBudget(t *testing.T) {
	base := validatedArrival(t)
	base.Scenario.Environment = "staging"
	base.Window = 0
	base.Scenario.WindowDuration = ""
	options := Options{Observation: 30 * time.Minute, Recovery: 10 * time.Second, Repeats: 2,
		Budget: 70 * time.Minute, LongRun: true, StagingConfirmed: true}
	if err := Validate(base, options); err != nil {
		t.Fatalf("valid explicit staging run rejected: %v", err)
	}
	if err := Validate(base, Options{Observation: options.Observation, Recovery: options.Recovery, Repeats: 2}); err == nil {
		t.Fatal("30m observation bypassed the default campaign bound")
	}
	for name, candidate := range map[string]Options{
		"approval missing":        {Observation: options.Observation, Recovery: options.Recovery, Repeats: 2, Budget: options.Budget, LongRun: true},
		"explicit budget missing": {Observation: options.Observation, Recovery: options.Recovery, Repeats: 2, LongRun: true, StagingConfirmed: true},
		"budget too large":        {Observation: options.Observation, Recovery: options.Recovery, Repeats: 2, Budget: LongRunWallTimeLimit + time.Minute, LongRun: true, StagingConfirmed: true},
	} {
		if err := Validate(base, candidate); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	base.Scenario.Environment = "production"
	if err := Validate(base, options); err == nil {
		t.Fatal("long run accepted a non-staging environment declaration")
	}
	base.Scenario.Environment = "staging"
	base.Scenario.WindowDuration = "1s"
	base.Window = time.Second
	if err := Validate(base, options); err == nil {
		t.Fatal("long-run phase accepted a report with unbounded window count")
	}
}

func TestArrivalCampaignPersistsGeneratorGuardrailsAndAbortReason(t *testing.T) {
	base := validatedArrival(t)
	policy := generatorhealth.Guardrails{MaxProcessRSSBytes: 1, ConsecutiveSamples: 2}
	result, err := WithRunner(context.Background(), base, Options{
		Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2, Guardrails: policy,
	}, func(_ context.Context, v config.Validated) report.Result {
		if v.GeneratorGuardrails != policy {
			t.Fatalf("guardrails were not attached to phase execution: %+v", v.GeneratorGuardrails)
		}
		return report.Result{Outcome: "ABORTED", Generator: &generatorhealth.Summary{
			Guardrails: &policy, GuardrailTrigger: &generatorhealth.GuardrailTrigger{
				Resource: "generator_process_rss", ObservedRSSBytes: 2, LimitRSSBytes: 1,
				ConsecutiveSamples: 2, SampleNumber: 3, ElapsedMS: 250,
			},
		}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.SchemaVersion != CurrentSchemaVersion || result.Outcome != "ABORTED" || result.GeneratorGuardrails == nil || *result.GeneratorGuardrails != policy ||
		len(result.Trials) != 1 || !strings.Contains(result.Trials[0].AbortReason, "RSS") {
		t.Fatalf("arrival campaign lost resource abort evidence: %+v", result)
	}
}

func TestWithRunnerPreservesTrialAndPhaseSchedule(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	base, err := config.Parse(config.Scenario{
		Name: "arrival-campaign-loopback", BaseURL: server.URL, Users: 2, Mode: "arrival", ArrivalRate: 1,
		Duration: "10s", WindowDuration: "2s", MaxRPS: 20, Timeout: "2s", P95LimitMS: 5000, MaxErrorRate: .1,
		MinSamplesPerStep: 1, Steps: []config.Step{{Name: "read", Method: http.MethodGet, Path: "/", ExpectedStatus: []int{http.StatusOK}}},
	}, config.Options{Authorized: true})
	if err != nil {
		t.Fatal(err)
	}
	options := Options{Warmup: 0, Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2}
	var seen []string
	result, err := WithRunner(context.Background(), base, options, func(ctx context.Context, v config.Validated) report.Result {
		seen = append(seen, v.Scenario.Duration+":"+string(rune('0'+v.Scenario.ArrivalRate)))
		return report.Result{Outcome: "PASS"}
	})
	if err != nil || result.Outcome != "INCONCLUSIVE" || len(result.Trials) != 1 || len(seen) != 1 {
		t.Fatalf("unexpected campaign result: outcome=%s trials=%d phases=%v err=%v", result.Outcome, len(result.Trials), seen, err)
	}
	if result.Trials[0].Phases[0].Name != "observation" {
		t.Fatalf("phase ordering changed: %+v", result.Trials[0].Phases)
	}
}

func TestArrivalStabilizationRunsBeforeObservationAndDriftStopsCampaign(t *testing.T) {
	base := validatedSyntheticArrival(t)
	var names []string
	result, err := WithRunner(context.Background(), base, Options{Stabilization: 10 * time.Second, Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2}, func(_ context.Context, v config.Validated) report.Result {
		name := "observation"
		if len(names) == 0 {
			name = "stabilization"
		}
		names = append(names, name)
		run := syntheticArrivalPhase(v, "PASS")
		if name == "stabilization" {
			run.Windows[3].Metrics.P95MS = 150
			run.Windows[3].Journeys.P95MS = 150
		}
		return run
	})
	if err != nil || result.Outcome != "INCONCLUSIVE" || len(names) != 1 || len(result.Trials) != 1 || len(result.Trials[0].Phases) != 1 || result.Trials[0].Phases[0].Name != "stabilization" || result.Trials[0].Phases[0].Stability != "NON_STATIONARY" {
		t.Fatalf("arrival stabilization did not gate observation: names=%v result=%+v err=%v", names, result, err)
	}
}

func TestArrivalStabilizationDrainIsIncludedInBudget(t *testing.T) {
	options := Options{Stabilization: 10 * time.Second, Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2}
	if got, want := PlannedBudget(options), 4*time.Minute; got != want {
		t.Fatalf("stabilization drain missing from arrival campaign budget: got %s want %s", got, want)
	}
}

func TestArrivalStabilizationCancellationDoesNotStartObservation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	result, err := WithRunner(ctx, validatedArrival(t), Options{Stabilization: 10 * time.Second, Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2}, func(ctx context.Context, v config.Validated) report.Result {
		calls++
		cancel()
		<-ctx.Done()
		return report.Result{Outcome: "ABORTED", Config: report.RunConfig{Mode: "arrival", ArrivalRate: v.Scenario.ArrivalRate, Users: v.Scenario.Users, Duration: v.Duration.String()}, Target: v.Base.Scheme + "://" + v.Base.Host}
	})
	if err != nil || result.Outcome != "ABORTED" || calls != 1 || len(result.Trials) != 1 || len(result.Trials[0].Phases) != 1 || result.Trials[0].Phases[0].Name != "stabilization" {
		t.Fatalf("arrival stabilization cancellation did not stop before observation: calls=%d result=%+v err=%v", calls, result, err)
	}
}

func TestWithRunnerCreatesWindowScheduleWhenBaseHasNone(t *testing.T) {
	base := validatedArrival(t)
	base.Window = 0
	base.Scenario.WindowDuration = ""
	options := Options{Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2}
	seen := 0
	_, err := WithRunner(context.Background(), base, options, func(_ context.Context, v config.Validated) report.Result {
		seen++
		if v.Window != 2500*time.Millisecond || v.Scenario.WindowDuration != "2.5s" {
			t.Fatalf("unexpected default window: %+v (%s)", v.Window, v.Scenario.WindowDuration)
		}
		return report.Result{Outcome: "INCONCLUSIVE"}
	})
	if err != nil || seen != 1 {
		t.Fatalf("runner calls=%d err=%v", seen, err)
	}
}

func TestRunUsesNativeEngineAgainstBoundedLoopbackPhases(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	base, err := config.Parse(config.Scenario{Name: "arrival-campaign-native-loopback", BaseURL: server.URL, Users: 2,
		Mode: "arrival", ArrivalRate: 10, Duration: "10s", WindowDuration: "2.5s", MaxRPS: 20,
		Timeout: "2s", P95LimitMS: 5000, MaxErrorRate: .1, MinSamplesPerStep: 1,
		Steps: []config.Step{{Name: "read", Method: http.MethodGet, Path: "/", ExpectedStatus: []int{http.StatusOK}}}}, config.Options{Authorized: true})
	if err != nil {
		t.Fatal(err)
	}
	result, err := Run(context.Background(), base, Options{Observation: 10 * time.Second, Recovery: 10 * time.Second, Repeats: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Trials) == 0 || result.Trials[0].Phases[0].Name != "observation" {
		t.Fatalf("native campaign lost its first phase: %+v", result)
	}
	phase := result.Trials[0].Phases[0].Run
	if phase.SchemaVersion != report.CurrentSchemaVersion || phase.Config.Mode != "arrival" || phase.Config.ArrivalRate != 10 ||
		phase.Config.Users != 2 || phase.Config.WindowDuration != "2.5s" || phase.ArrivalsScheduled < 90 || phase.ArrivalsDropped != 0 || len(phase.Windows) != 4 {
		t.Fatalf("native loopback phase did not preserve requested arrivals and window evidence: %+v", phase)
	}
}

func validatedArrival(t *testing.T) config.Validated {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(server.Close)
	base, err := config.Parse(config.Scenario{Name: "bounded", BaseURL: server.URL, Users: 2, Mode: "arrival", ArrivalRate: 1,
		Duration: "10s", WindowDuration: "2s", MaxRPS: 20, Timeout: "2s", P95LimitMS: 5000, MaxErrorRate: .1, MinSamplesPerStep: 1,
		Steps: []config.Step{{Name: "read", Method: http.MethodGet, Path: "/", ExpectedStatus: []int{http.StatusOK}}}}, config.Options{Authorized: true})
	if err != nil {
		t.Fatal(err)
	}
	return base
}

// Synthetic phases must have at least 20 samples per 2s window and must
// reconcile with their declared arrival schedule, even when no traffic runs.
func validatedSyntheticArrival(t *testing.T) config.Validated {
	t.Helper()
	base := validatedArrival(t)
	scenario := base.Scenario
	scenario.ArrivalRate = 10
	scenario.MaxRPS = 100
	v, err := config.Parse(scenario, config.Options{Authorized: true})
	if err != nil {
		t.Fatal(err)
	}
	return v
}
