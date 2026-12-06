package capacitygoal

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/appmetrics"
	"github.com/LucasLuchetta/Damocline/internal/arrivalcampaign"
	"github.com/LucasLuchetta/Damocline/internal/campaign"
	"github.com/LucasLuchetta/Damocline/internal/config"
	"github.com/LucasLuchetta/Damocline/internal/generatorhealth"
	"github.com/LucasLuchetta/Damocline/internal/report"
)

// EvaluateJourneyCampaign checks a saved sustained open-arrival campaign
// offline. It only assesses an exact scheduled journey-start demand target.
func EvaluateJourneyCampaign(saved arrivalcampaign.Result, goal JourneyStartGoal) (JourneyStartAssessment, error) {
	inProgressCheckpoint := saved.ExecutionState == "RUNNING"
	if saved.SchemaVersion >= 6 {
		switch saved.ExecutionState {
		case "RUNNING":
			if saved.Outcome != "INCONCLUSIVE" || saved.PendingTrial == nil || len(saved.Trials) >= saved.Repeats {
				return JourneyStartAssessment{}, errors.New("in-progress arrival campaign checkpoint is malformed")
			}
			pending := *saved.PendingTrial
			if pending.Number != len(saved.Trials)+1 || pending.Outcome != "IN_PROGRESS" || pending.AbortReason != "" || len(pending.RunID) != 32 {
				return JourneyStartAssessment{}, errors.New("in-progress arrival campaign pending trial is malformed")
			}
			if _, decodeErr := hex.DecodeString(pending.RunID); decodeErr != nil {
				return JourneyStartAssessment{}, errors.New("in-progress arrival campaign run ID is malformed")
			}
			for _, trial := range saved.Trials {
				if trial.RunID == pending.RunID {
					return JourneyStartAssessment{}, errors.New("campaign trials must have distinct run IDs")
				}
			}
			saved.Trials = append(append([]arrivalcampaign.Trial(nil), saved.Trials...), pending)
			saved.Trials[len(saved.Trials)-1].Outcome = "ABORTED"
			saved.Trials[len(saved.Trials)-1].AbortReason = "The saved checkpoint has no terminal trial result; campaign completion is unknown."
			saved.PendingTrial = nil
			saved.ExecutionState = "COMPLETED"
			saved.Outcome = "ABORTED"
		case "COMPLETED":
			if saved.PendingTrial != nil {
				return JourneyStartAssessment{}, errors.New("completed arrival campaign cannot contain a pending trial")
			}
		default:
			return JourneyStartAssessment{}, errors.New("arrival campaign execution state is missing or unsupported")
		}
	} else if saved.ExecutionState != "" || saved.PendingTrial != nil {
		return JourneyStartAssessment{}, errors.New("execution checkpoints are unsupported by this arrival campaign schema")
	}
	target, err := goal.required()
	if err != nil {
		return JourneyStartAssessment{}, err
	}
	limits := config.StandardEnvelopeLimits
	if arrivalcampaign.IsEnvelopeSchema(saved.SchemaVersion) {
		if !report.ValidArrivalAggregateEnvelope(saved.LoadEnvelope, saved.WorkerLimit,
			max(saved.BaseStartsPerSecond, saved.SpikeStartsPerSecond), saved.RequestRateCeiling) ||
			saved.GeneratorGuardrails == nil || !saved.GeneratorGuardrails.Enabled() {
			return JourneyStartAssessment{}, errors.New("invalid extended arrival campaign envelope")
		}
		limits = config.ExtendedEnvelopeHardLimits
	} else if saved.LoadEnvelope != nil {
		return JourneyStartAssessment{}, errors.New("extended arrival controls require a supported campaign schema")
	}
	if saved.SchemaVersion < 1 || saved.SchemaVersion > arrivalcampaign.EnvelopeSchemaVersion || saved.Scenario == "" || saved.Target == "" || saved.WorkloadFingerprint == "" ||
		saved.WorkerLimit < 1 || saved.WorkerLimit > limits.MaxUsers || saved.BaseStartsPerSecond < 1 || saved.BaseStartsPerSecond > limits.MaxArrivalRate ||
		saved.RequestRateCeiling < 1 || saved.RequestTimeout == "" || saved.P95LimitMS <= 0 || saved.MaxErrorRate < 0 || saved.MaxErrorRate >= 1 ||
		saved.MinSamplesPerStep < 1 || saved.Repeats < 2 || saved.Repeats > 5 || len(saved.Trials) == 0 {
		return JourneyStartAssessment{}, errors.New("invalid or empty arrival campaign artifact")
	}
	if saved.SchemaVersion >= 8 {
		if saved.Objectives == nil || saved.StabilityPolicy == nil {
			return JourneyStartAssessment{}, errors.New("predeclared arrival campaign objectives or stability policy are missing")
		}
		if err := saved.Objectives.Validate(); err != nil {
			return JourneyStartAssessment{}, fmt.Errorf("invalid predeclared arrival campaign objectives: %w", err)
		}
		if err := campaign.ValidateStabilityPolicy(*saved.StabilityPolicy); err != nil {
			return JourneyStartAssessment{}, fmt.Errorf("invalid persisted arrival stability policy: %w", err)
		}
		if saved.Objectives.MinimumObservationWindows != saved.StabilityPolicy.MinimumWindows || saved.Objectives.MinimumSamplesPerWindow != saved.StabilityPolicy.MinimumSamplesPerWindow {
			return JourneyStartAssessment{}, errors.New("predeclared arrival window objectives disagree with the saved stability policy")
		}
	} else if saved.Objectives != nil || saved.StabilityPolicy != nil {
		return JourneyStartAssessment{}, errors.New("predeclared arrival objectives are unsupported by this campaign schema")
	}
	if saved.PeakStartsPerSecond > 0 {
		expected, calcErr := EvaluatedJourneyStarts(JourneyStartGoal{PeakStartsPerSecond: saved.PeakStartsPerSecond, GrowthPercent: saved.GrowthPercent, ReservePercent: saved.ReservePercent})
		if calcErr != nil || expected != saved.BaseStartsPerSecond || goal.PeakStartsPerSecond != saved.PeakStartsPerSecond || goal.GrowthPercent != saved.GrowthPercent || goal.ReservePercent != saved.ReservePercent {
			return JourneyStartAssessment{}, errors.New("saved campaign demand inputs do not match the requested exact goal")
		}
	}
	options, err := savedOptions(saved)
	if err != nil {
		return JourneyStartAssessment{}, err
	}
	campaignStartedAt, err := time.Parse(time.RFC3339, saved.StartedAt)
	if err != nil {
		return JourneyStartAssessment{}, errors.New("campaign start timestamp is invalid")
	}
	assessment := JourneyStartAssessment{PeakStartsPerSecond: goal.PeakStartsPerSecond, TargetStartsPerSecond: target,
		GrowthPercent: goal.GrowthPercent, ReservePercent: goal.ReservePercent, State: "INSUFFICIENT_EVIDENCE",
		Findings: []string{"Demand and observations use scheduled open-loop journey starts/s; they are not VUs, admitted journeys, completed journeys, or HTTP requests/s.",
			"The campaign is repeated and sustained only for its recorded phases and duration; passing evidence does not establish universal or long-term production capacity.",
			"No infrastructure upgrade is justified by this HTTP evidence alone."},
		Next: []string{"Use representative, independently verified workflows and session identities at the exact demand target.", "Collect time-aligned application and dependency evidence before making a capacity or infrastructure decision."}}
	var identityMissing bool
	assessment.ScenarioIdentityStatus, assessment.WorkloadRevision, assessment.ApplicationRevision, assessment.DeclaredEnvironment, identityMissing = arrivalCampaignIdentity(saved)
	switch assessment.ScenarioIdentityStatus {
	case "UNKNOWN":
		assessment.Findings = append(assessment.Findings, "Workload revision, application revision, or declared environment is missing from one or more required phases; scenario identity is not established.")
	case "CHANGED":
		assessment.Findings = append(assessment.Findings, "Workload revision, application revision, or declared environment changes between required phases; the exact scenario identity is not consistent.")
		if identityMissing {
			assessment.Findings = append(assessment.Findings, "One or more required phases also lack workload revision, application revision, or environment identity metadata.")
		}
	}
	if saved.SchemaVersion >= 8 {
		assessment.Objectives = saved.Objectives
		assessment.StabilityPolicy = saved.StabilityPolicy
	}
	if err := validateCampaignWindowDuration(saved.WindowDuration, options); err != nil {
		return JourneyStartAssessment{}, err
	}
	if len(saved.Trials) > saved.Repeats {
		return JourneyStartAssessment{}, errors.New("campaign contains more trials than declared")
	}
	if saved.SchemaVersion >= 5 {
		seenRunIDs := make(map[string]bool, len(saved.Trials))
		for _, trial := range saved.Trials {
			if len(trial.RunID) != 32 || seenRunIDs[trial.RunID] {
				return JourneyStartAssessment{}, errors.New("campaign trials must have distinct run IDs")
			}
			if _, decodeErr := hex.DecodeString(trial.RunID); decodeErr != nil {
				return JourneyStartAssessment{}, errors.New("campaign trial run ID is malformed")
			}
			seenRunIDs[trial.RunID] = true
		}
	} else if saved.Cooldown != "" {
		return JourneyStartAssessment{}, errors.New("cooldown is unsupported by this campaign schema")
	}
	if saved.BaseStartsPerSecond != target {
		assessment.State = "TARGET_NOT_DIRECTLY_TESTED"
		assessment.Findings = append(assessment.Findings, fmt.Sprintf("Campaign tested %d scheduled starts/s; required demand is %d/s. This assessor does not interpolate between rates.", saved.BaseStartsPerSecond, target))
		return assessment, nil
	}
	allPass := len(saved.Trials) == saved.Repeats && saved.Outcome == "PASS"
	if saved.Outcome != "PASS" && saved.Outcome != "FAIL" && saved.Outcome != "INCONCLUSIVE" && saved.Outcome != "ABORTED" {
		return JourneyStartAssessment{}, errors.New("campaign outcome is unknown")
	}
	seenStarted := map[string]bool{}
	observedSLOFailure := false
	assessmentLimitedNativePass := false
	var baselineConfig []byte
	totalMetricBytes := 0
	for index, trial := range saved.Trials {
		if trial.Number != index+1 || len(trial.Phases) > len(arrivalcampaign.PlannedPhases(options, saved.BaseStartsPerSecond, trial.Number)) || len(trial.Phases) == 0 && trial.Outcome != "ABORTED" {
			return JourneyStartAssessment{}, errors.New("campaign trial numbering or phase count is invalid")
		}
		if trial.Outcome == "ABORTED" && trial.AbortReason == "" {
			return JourneyStartAssessment{}, errors.New("aborted trial has no saved reason")
		}
		planned := arrivalcampaign.PlannedPhases(options, saved.BaseStartsPerSecond, trial.Number)
		if trial.Outcome == "ABORTED" && len(trial.Phases) == 0 && index != len(saved.Trials)-1 {
			return JourneyStartAssessment{}, errors.New("campaign continued after an aborted cooldown trial")
		}
		phasePass := len(trial.Phases) == len(planned)
		qualityLimited := false
		nonQualityAssessmentIssue := !phasePass
		for phaseIndex, phase := range trial.Phases {
			expected := planned[phaseIndex]
			run := phase.Run
			if saved.LoadEnvelope != nil && !report.RunMatchesAggregateEnvelope(saved.LoadEnvelope, run) ||
				saved.LoadEnvelope == nil && run.Envelope != nil && run.Envelope.Mode == report.EnvelopeModeExtended {
				return JourneyStartAssessment{}, errors.New("native phase envelope disagrees with the arrival campaign")
			}
			if saved.SchemaVersion >= 8 && phase.Name != "warmup" && !saved.Objectives.MatchesRun(run) {
				return JourneyStartAssessment{}, errors.New("native arrival phase controls disagree with the predeclared objective contract")
			}
			if run.ApplicationMetrics != nil {
				if run.SchemaVersion < 25 {
					return JourneyStartAssessment{}, errors.New("application-metrics timeline is not supported by its run-report schema")
				}
				if err := appmetrics.ValidateTimeline(*run.ApplicationMetrics); err != nil {
					return JourneyStartAssessment{}, fmt.Errorf("invalid application-metrics timeline in %s phase: %w", phase.Name, err)
				}
				sampleBytes, err := appmetrics.SerializedSamplesBytes(*run.ApplicationMetrics)
				if err != nil {
					return JourneyStartAssessment{}, fmt.Errorf("cannot measure application-metrics timeline in %s phase: %w", phase.Name, err)
				}
				totalMetricBytes += sampleBytes
				if totalMetricBytes > appmetrics.MaxTimelineBytes {
					return JourneyStartAssessment{}, fmt.Errorf("campaign application-metrics timelines exceed %d bytes", appmetrics.MaxTimelineBytes)
				}
			}
			if phase.Name != expected.Name || !assessableRunSchema(run.SchemaVersion) || run.Name != saved.Scenario || run.Target != saved.Target || run.Config.Mode != "arrival" ||
				run.Config.ArrivalRate != expected.Rate || run.Config.Users != saved.WorkerLimit || run.Config.Duration != expected.Duration.String() ||
				run.Config.WorkloadFingerprint != saved.WorkloadFingerprint || run.Config.MaxRPS != saved.RequestRateCeiling ||
				run.Config.P95LimitMS != saved.P95LimitMS || run.Config.MaxErrorRate != saved.MaxErrorRate || run.Config.MinSamplesPerStep != saved.MinSamplesPerStep ||
				run.Config.RequestTimeout != saved.RequestTimeout || run.StartedAt == "" || seenStarted[run.StartedAt] {
				return JourneyStartAssessment{}, errors.New("native phase controls disagree with the campaign manifest or timestamps are duplicated")
			}
			if !arrivalCampaignRunGuardrailsMatch(saved, run) {
				return JourneyStartAssessment{}, errors.New("native phase generator guardrails disagree with the campaign manifest")
			}
			seenStarted[run.StartedAt] = true
			runStartedAt, timeErr := time.Parse(time.RFC3339, run.StartedAt)
			if timeErr != nil || runStartedAt.Before(campaignStartedAt.Add(-time.Second)) {
				return JourneyStartAssessment{}, errors.New("native phase timestamp precedes the campaign or is invalid")
			}
			configBytes, marshalErr := comparableCampaignConfig(run.Config)
			if marshalErr != nil {
				return JourneyStartAssessment{}, errors.New("native phase controls cannot be compared")
			}
			if baselineConfig == nil {
				baselineConfig = configBytes
			} else if !bytes.Equal(baselineConfig, configBytes) {
				return JourneyStartAssessment{}, errors.New("campaign phases do not share the same workload and environment controls")
			}
			state, _ := arrivalcampaign.ClassifyCampaignPhase(saved, run, phase.Name)
			phaseWindow, windowErr := time.ParseDuration(saved.WindowDuration)
			if windowErr != nil {
				return JourneyStartAssessment{}, errors.New("campaign observation window is invalid")
			}
			if phaseWindow > expected.Duration {
				phaseWindow = expected.Duration
			}
			if run.Config.WindowDuration != phaseWindow.String() {
				return JourneyStartAssessment{}, errors.New("native phase window configuration disagrees with campaign manifest")
			}
			stability, baselineWindow := "", 0
			if expected.Name == "stabilization" || expected.Name == "observation" || expected.Name == "soak" {
				policy := campaign.DefaultStabilityPolicy()
				if saved.SchemaVersion >= 8 {
					policy = *saved.StabilityPolicy
				}
				stability, baselineWindow = campaign.AssessStabilityWithBaseline(run, policy, campaign.DriftBaselineForSchema(saved.SchemaVersion, arrivalcampaign.FirstRobustDriftBaselineSchema))
			}
			if phase.StabilityBaselineWindow != baselineWindow {
				return JourneyStartAssessment{}, errors.New("saved phase drift baseline window disagrees with native report data")
			}
			if phase.EvidenceState != state || phase.Stability != stability {
				return JourneyStartAssessment{}, errors.New("saved phase evidence labels disagree with native report data")
			}
			if saved.SchemaVersion >= 4 && expected.Name == "spike" && run.Outcome == "FAIL" && state == "FAIL_OBSERVED" {
				if phaseIndex+1 >= len(trial.Phases) || trial.Phases[phaseIndex+1].Name != "recovery" {
					return JourneyStartAssessment{}, errors.New("a failed arrival spike phase is missing its recovery observation")
				}
			}
			if expected.Required && state == "FAIL_OBSERVED" && report.AssessQuality(run).State == report.QualityValid &&
				campaignSLOBreachForObjectives(run, saved.Objectives) && campaignCoverageIssue(run, expected.Name == "stabilization" || expected.Name == "observation" || expected.Name == "soak") == "" && campaignGeneratorIssue(run) == "" {
				observedSLOFailure = true
			}
			if expected.Required && (expected.Name == "stabilization" || expected.Name == "observation" || expected.Name == "soak") &&
				state == "FAIL_OBSERVED" && stability != "NO_LARGE_DRIFT_DETECTED" {
				phasePass = false
			}
			if state == "INSUFFICIENT_EVIDENCE" || state == "INVALID_DELIVERY" {
				if trial.Outcome != "INCONCLUSIVE" && !(inProgressCheckpoint && trial.Outcome == "ABORTED" && index == len(saved.Trials)-1) {
					return JourneyStartAssessment{}, errors.New("trial outcome hides incomplete or invalid phase evidence")
				}
			}
			if expected.Required && state == "FAIL_OBSERVED" && trial.Outcome != "FAIL" && trial.Outcome != "INCONCLUSIVE" && !(inProgressCheckpoint && trial.Outcome == "ABORTED" && index == len(saved.Trials)-1) {
				return JourneyStartAssessment{}, errors.New("trial outcome hides a required phase SLO failure")
			}
			if expected.Required && run.Outcome != "PASS" && state == "PASS_OBSERVED" {
				return JourneyStartAssessment{}, errors.New("required phase did not pass its native outcome")
			}
			if expected.Required {
				quality := report.AssessQuality(run)
				nativePhasePass := state == "PASS_OBSERVED" && run.Outcome == "PASS" &&
					(!(expected.Name == "stabilization" || expected.Name == "observation" || expected.Name == "soak") || stability == "NO_LARGE_DRIFT_DETECTED") &&
					!campaignSLOBreachForObjectives(run, saved.Objectives) &&
					campaignCoverageIssue(run, expected.Name == "stabilization" || expected.Name == "observation" || expected.Name == "soak") == "" && campaignGeneratorIssue(run) == ""
				if !nativePhasePass {
					phasePass = false
					nonQualityAssessmentIssue = true
				}
				switch quality.State {
				case report.QualityValid:
				case report.QualityLimited:
					phasePass = false
					qualityLimited = true
				default:
					phasePass = false
					nonQualityAssessmentIssue = true
				}
			}
		}
		if trial.Outcome != "PASS" && trial.Outcome != "FAIL" && trial.Outcome != "INCONCLUSIVE" && trial.Outcome != "ABORTED" {
			return JourneyStartAssessment{}, errors.New("trial outcome is unknown")
		}
		if trial.Outcome == "ABORTED" && trial.AbortReason == "" {
			return JourneyStartAssessment{}, errors.New("aborted trial has no saved reason")
		}
		if trial.Outcome != "PASS" || !phasePass {
			allPass = false
		}
		if trial.Outcome == "PASS" && !phasePass {
			if !qualityLimited || nonQualityAssessmentIssue {
				return JourneyStartAssessment{}, errors.New("trial PASS does not match its phase evidence")
			}
			assessmentLimitedNativePass = true
		}
		if trial.Outcome == "FAIL" && phasePass {
			return JourneyStartAssessment{}, errors.New("trial FAIL does not match its phase evidence")
		}
		if trial.Outcome == "INCONCLUSIVE" && phasePass {
			return JourneyStartAssessment{}, errors.New("trial INCONCLUSIVE does not match its phase evidence")
		}
		if trial.Outcome != "PASS" && index != len(saved.Trials)-1 {
			return JourneyStartAssessment{}, errors.New("campaign continued after a non-passing or incomplete trial")
		}
	}
	if saved.Outcome == "PASS" && !allPass && !assessmentLimitedNativePass || saved.Outcome == "ABORTED" && saved.Trials[len(saved.Trials)-1].Outcome != "ABORTED" ||
		saved.Outcome == "FAIL" && saved.Trials[len(saved.Trials)-1].Outcome != "FAIL" || saved.Outcome == "INCONCLUSIVE" && saved.Trials[len(saved.Trials)-1].Outcome != "INCONCLUSIVE" {
		return JourneyStartAssessment{}, errors.New("campaign outcome disagrees with its terminal trial")
	}
	robustness := arrivalcampaign.AssessP95Robustness(saved)
	if saved.SchemaVersion >= arrivalcampaign.FirstP95RobustnessSchema && !inProgressCheckpoint {
		if saved.P95Robustness == nil {
			return JourneyStartAssessment{}, errors.New("completed arrival campaign is missing its p95 robustness verdict")
		}
		savedJSON, _ := json.Marshal(saved.P95Robustness)
		derivedJSON, _ := json.Marshal(robustness)
		if !bytes.Equal(savedJSON, derivedJSON) && !matchesEarlierP95Pass(savedJSON, robustness) {
			return JourneyStartAssessment{}, errors.New("saved p95 robustness verdict disagrees with native report data")
		}
	}
	assessment.P95Robustness = &robustness
	var observations []report.Result
	if !inProgressCheckpoint && allPass && saved.Outcome == "PASS" && robustness.Independence.State != arrivalcampaign.TrendDetected {
		for _, trial := range saved.Trials {
			for _, phase := range trial.Phases {
				if phase.Name == "observation" && phase.EvidenceState == "PASS_OBSERVED" {
					observations = append(observations, phase.Run)
				}
			}
		}
	}
	tails := report.AssessRepetitionTails(observations, saved.Repeats)
	assessment.RepetitionTails = &tails
	if allPass && robustness.State != arrivalcampaign.P95RobustPass {
		if saved.SchemaVersion >= arrivalcampaign.FirstP95RobustnessSchema {
			allPass = false
			for _, reason := range robustness.Reasons {
				assessment.Findings = append(assessment.Findings, "P95 SLO robustness "+robustness.State+": "+reason)
			}
		} else {
			assessment.Findings = append(assessment.Findings, "This legacy campaign schema predates the robust p95 verdict; recomputed robustness is "+robustness.State+" and is reported for information only.")
		}
	}
	if allPass && assessment.ScenarioIdentityStatus == "CONSISTENT" {
		assessment.ObservedState = "OBSERVED_EXACT_TARGET_PASS"
		matched := target
		assessment.MatchedStartsPerSecond = &matched
		assessment.MatchedTrials = len(saved.Trials)
		assessment.Findings = append(assessment.Findings, fmt.Sprintf("All %d trials observed passing required phases at exactly %d scheduled journey starts/s, under the saved workload, generator limits, SLOs, and observation schedule. This is not approved sustained capacity.", len(saved.Trials), target))
		assessment.Findings = append(assessment.Findings, "A single campaign cannot establish joint repetition-level objective confidence; assess a predeclared multi-campaign RQ-5 protocol before claiming statistical support.")
		return assessment, nil
	}
	if allPass && assessment.ScenarioIdentityStatus != "CONSISTENT" {
		assessment.Findings = append(assessment.Findings, "All native phase outcomes passed, but missing scenario identity metadata prevents a positive exact-demand assessment.")
	}
	if assessmentLimitedNativePass {
		assessment.Findings = append(assessment.Findings, "One or more native trials passed their declared phase SLOs, but measurement quality does not meet the capacity-assessment threshold; the result remains insufficient evidence.")
	}
	if saved.Outcome == "FAIL" && observedSLOFailure {
		assessment.State = "SLO_MISSED_AT_TESTED_TARGET"
		assessment.Findings = append(assessment.Findings, "A required campaign phase failed at the exact target with saved native run evidence. This identifies an observed SLO miss, not its root cause.")
	} else if saved.Outcome == "FAIL" {
		assessment.Findings = append(assessment.Findings, "The campaign ended with a failing phase, but the saved evidence does not establish a valid target SLO miss with adequate delivery, measurement quality and generator headroom.")
	}
	return assessment, nil
}

func arrivalCampaignIdentity(saved arrivalcampaign.Result) (status, workloadRevision, applicationRevision, environment string, missing bool) {
	seen := false
	changed := false
	for _, trial := range saved.Trials {
		for _, phase := range trial.Phases {
			if phase.Name == "warmup" {
				continue
			}
			config := phase.Run.Config
			if strings.TrimSpace(config.WorkloadRevision) == "" || strings.TrimSpace(config.ApplicationRevision) == "" || strings.TrimSpace(config.Environment) == "" {
				missing = true
				continue
			}
			if !seen {
				workloadRevision, applicationRevision, environment = config.WorkloadRevision, config.ApplicationRevision, config.Environment
				seen = true
				continue
			}
			if config.WorkloadRevision != workloadRevision || config.ApplicationRevision != applicationRevision || config.Environment != environment {
				changed = true
			}
		}
	}
	if changed {
		return "CHANGED", "", "", "", missing
	}
	if !seen || missing {
		return "UNKNOWN", "", "", "", missing
	}
	return "CONSISTENT", workloadRevision, applicationRevision, environment, false
}

func comparableCampaignConfig(config report.RunConfig) ([]byte, error) {
	config.Duration = ""
	config.ArrivalRate = 0
	config.WindowDuration = ""
	return json.Marshal(config)
}

func savedOptions(saved arrivalcampaign.Result) (arrivalcampaign.Options, error) {
	parse := func(value string, optional bool) (time.Duration, error) {
		if value == "" && optional {
			return 0, nil
		}
		return time.ParseDuration(value)
	}
	warmup, err := parse(saved.Warmup, false)
	if err != nil {
		return arrivalcampaign.Options{}, err
	}
	stabilization := time.Duration(0)
	if saved.SchemaVersion >= 7 {
		if saved.Stabilization != "" {
			stabilization, err = parse(saved.Stabilization, true)
		}
		if err != nil {
			return arrivalcampaign.Options{}, err
		}
	} else if saved.Stabilization != "" {
		return arrivalcampaign.Options{}, errors.New("stabilization is unsupported by this campaign schema")
	}
	observation, err := parse(saved.Observation, false)
	if err != nil {
		return arrivalcampaign.Options{}, err
	}
	spikeDuration, err := parse(saved.SpikeDuration, true)
	if err != nil {
		return arrivalcampaign.Options{}, err
	}
	recovery, err := parse(saved.Recovery, false)
	if err != nil {
		return arrivalcampaign.Options{}, err
	}
	soak, err := parse(saved.Soak, true)
	if err != nil {
		return arrivalcampaign.Options{}, err
	}
	cooldown, err := parse(saved.Cooldown, saved.SchemaVersion < 5)
	if err != nil {
		return arrivalcampaign.Options{}, err
	}
	budget, err := parse(saved.Budget, false)
	if err != nil {
		return arrivalcampaign.Options{}, err
	}
	options := arrivalcampaign.Options{Warmup: warmup, Stabilization: stabilization, Observation: observation, SpikeRate: saved.SpikeStartsPerSecond, SpikeDuration: spikeDuration, Recovery: recovery, Soak: soak, Cooldown: cooldown, Repeats: saved.Repeats, Budget: budget, LongRun: saved.LongRun, StagingConfirmed: saved.LongRun}
	if saved.SchemaVersion >= 3 && saved.GeneratorGuardrails != nil {
		options.Guardrails = *saved.GeneratorGuardrails
	}
	if saved.SchemaVersion < 3 && saved.GeneratorGuardrails != nil {
		return arrivalcampaign.Options{}, errors.New("generator resource guardrails are unsupported by this campaign schema")
	}
	if saved.SchemaVersion < 2 && saved.LongRun {
		return arrivalcampaign.Options{}, errors.New("long-run declaration is unsupported by this campaign schema")
	}
	if err := validateSavedOptions(saved, options); err != nil {
		return arrivalcampaign.Options{}, err
	}
	return options, nil
}

func arrivalCampaignRunGuardrailsMatch(saved arrivalcampaign.Result, run report.Result) bool {
	want := generatorhealth.Guardrails{}
	if saved.SchemaVersion >= 3 && saved.GeneratorGuardrails != nil {
		want = *saved.GeneratorGuardrails
	}
	got := generatorhealth.Guardrails{}
	if run.Generator != nil && run.Generator.Guardrails != nil {
		got = *run.Generator.Guardrails
	}
	return want.Equal(got)
}

func validateSavedOptions(saved arrivalcampaign.Result, options arrivalcampaign.Options) error {
	phaseLimit, soakLimit, stabilizationLimit, wallTimeLimit := 10*time.Minute, 3*time.Minute, 3*time.Minute, 15*time.Minute
	if saved.LongRun {
		phaseLimit, soakLimit, stabilizationLimit, wallTimeLimit = arrivalcampaign.LongRunPhaseLimit, arrivalcampaign.LongRunPhaseLimit, arrivalcampaign.LongRunPhaseLimit, arrivalcampaign.LongRunWallTimeLimit
		if saved.DeclaredEnvironment != "staging" {
			return errors.New("long-run campaign is missing its declared staging environment")
		}
	}
	rateLimit := config.StandardEnvelopeLimits.MaxArrivalRate
	if saved.LoadEnvelope != nil {
		limits := config.ExtendedEnvelopeHardLimits
		rateLimit = limits.MaxArrivalRate
		phaseLimit, stabilizationLimit, soakLimit = min(phaseLimit, limits.MaxDuration), min(stabilizationLimit, limits.MaxDuration), min(soakLimit, limits.MaxDuration)
	}
	if options.Warmup < 0 || options.Warmup > 3*time.Minute || options.Stabilization < 0 || options.Stabilization > stabilizationLimit || options.Stabilization > 0 && options.Stabilization < 10*time.Second || options.Recovery < 10*time.Second || options.Recovery > 3*time.Minute ||
		options.Observation < 10*time.Second || options.Observation > phaseLimit || options.Repeats < 2 || options.Repeats > 5 ||
		options.SpikeRate < 0 || options.SpikeRate > rateLimit || (options.SpikeRate == 0) != (options.SpikeDuration == 0) ||
		options.SpikeRate > 0 && (options.SpikeRate <= saved.BaseStartsPerSecond || options.SpikeDuration < 10*time.Second || options.SpikeDuration > 3*time.Minute) ||
		options.Soak < 0 || options.Soak > soakLimit || options.Soak > 0 && options.Soak < 10*time.Second || options.Cooldown < 0 || options.Cooldown > 5*time.Minute {
		return errors.New("saved campaign phase schedule is invalid")
	}
	steps, err := time.ParseDuration(saved.RequestTimeout)
	if err != nil || steps <= 0 {
		return errors.New("saved request timeout is invalid")
	}
	if saved.BaseStartsPerSecond > saved.RequestRateCeiling || options.SpikeRate > saved.RequestRateCeiling {
		return errors.New("saved campaign rate exceeds its request ceiling")
	}
	phases := 2
	if options.Stabilization > 0 {
		phases++
	}
	if options.Warmup > 0 {
		phases++
	}
	if options.SpikeDuration > 0 {
		phases++
	}
	total := time.Duration(options.Repeats)*(options.Warmup+options.Stabilization+options.Observation+options.SpikeDuration+options.Recovery) + options.Soak + time.Duration(options.Repeats-1)*options.Cooldown
	soakDrain := 0
	if options.Soak > 0 {
		soakDrain = 1
	}
	withDrain := total + time.Duration(options.Repeats*phases+soakDrain)*30*time.Second
	if total > wallTimeLimit || withDrain > wallTimeLimit || options.Budget < withDrain || options.Budget > wallTimeLimit || saved.LongRun && options.Budget == 0 {
		return errors.New("saved campaign exceeds its bounded wall-time envelope")
	}
	return nil
}

func validateCampaignWindowDuration(declared string, options arrivalcampaign.Options) error {
	if declared == "" {
		return nil
	}
	duration, err := time.ParseDuration(declared)
	if err != nil || duration < time.Second || duration > time.Minute {
		return errors.New("campaign window duration is invalid")
	}
	for _, phase := range []time.Duration{options.Stabilization, options.Observation, options.Soak} {
		if phase > 0 && phase/duration < 3 {
			return errors.New("campaign observation or soak does not contain at least three configured windows")
		}
	}
	return nil
}

func campaignCoverageIssue(run report.Result, requireStableWindows bool) string {
	minimum := run.Config.MinSamplesPerStep
	if minimum < 1 || run.Metrics.Total < minimum || run.Metrics.Success == 0 || run.Journeys.Total == 0 || len(run.Steps) == 0 {
		return "aggregate request, journey, or named-step sample coverage is incomplete"
	}
	for _, step := range run.Steps {
		if step.Metrics.Total < minimum || step.Metrics.Success == 0 {
			return "a named step lacks configured sample coverage"
		}
	}
	for _, profile := range run.Profiles {
		if profile.Journeys.Total < minimum || profile.Journeys.Success == 0 {
			return "a workflow profile lacks completed journey sample coverage"
		}
	}
	if len(run.Config.Profiles) > 0 && len(run.Profiles) != len(run.Config.Profiles) {
		return "configured workflow profile evidence is incomplete"
	}
	if run.Config.WindowDuration != "" {
		if requireStableWindows && len(run.Windows) < 3 {
			return "configured observation windows are incomplete"
		}
		for _, window := range run.Windows {
			if window.Metrics.Total < minimum || window.Journeys.Total < minimum || window.Journeys.Success == 0 {
				return "an observation window lacks request or completed-journey sample coverage"
			}
			if len(window.Steps) != len(run.Steps) || len(window.Profiles) != len(run.Profiles) {
				return "an observation window omits configured step or profile evidence"
			}
			for _, item := range window.Steps {
				if item.Metrics.Total < minimum || item.Metrics.Success == 0 {
					return "an observation-window step lacks sample coverage"
				}
			}
			for _, item := range window.Profiles {
				if item.Metrics.Total < minimum || item.Metrics.Success == 0 {
					return "an observation-window profile lacks sample coverage"
				}
			}
		}
	}
	return ""
}

func campaignGeneratorIssue(run report.Result) string {
	if !report.HasRequiredCPUSamples(run) || run.Generator.PeakProcessRSSBytes == 0 || run.Metrics.Total <= 0 || run.WindowSeconds() <= 0 || run.Config.MaxRPS <= 0 ||
		run.ArrivalsDropped > 0 || run.ArrivalsDroppedLate > 0 || run.ArrivalsDroppedBusy > 0 || run.ArrivalsCancelledBeforeAdmission == nil || *run.ArrivalsCancelledBeforeAdmission > 0 || run.Metrics.Cancelled > 0 || run.Journeys.Cancelled > 0 {
		return "generator health or complete workload delivery is not established"
	}
	if (run.Generator.GoCPUValid && run.Generator.GoCPUUtilizationRatio >= .90) || run.Generator.MeanProcessCPUUtilizationRatio >= .90 || float64(run.Metrics.Total)/run.WindowSeconds() >= .90*float64(run.Config.MaxRPS) {
		return "generator or client request-rate guardrail may limit offered load"
	}
	return ""
}

func campaignHasAdequateSLOFailure(run report.Result, state string, stableWindows bool) bool {
	return state == "FAIL_OBSERVED" && report.AssessQuality(run).State == report.QualityValid &&
		campaignSLOBreach(run) && campaignCoverageIssue(run, stableWindows) == "" && campaignGeneratorIssue(run) == ""
}

func campaignSLOBreachForObjectives(run report.Result, objectives *campaign.ObjectiveContract) bool {
	if objectives == nil {
		return campaignSLOBreach(run)
	}
	breaches := func(metrics report.MetricSet) bool {
		return metrics.Total > 0 && (metrics.P95MS > objectives.JourneyP95LimitMS || float64(metrics.Failures)/float64(metrics.Total) > objectives.MaxJourneyErrorRate)
	}
	if breaches(run.Journeys) {
		return true
	}
	for _, profile := range run.Profiles {
		if breaches(profile.Journeys) {
			return true
		}
	}
	for _, window := range run.Windows {
		if breaches(window.Journeys) {
			return true
		}
		for _, profile := range window.Profiles {
			if breaches(profile.Metrics) {
				return true
			}
		}
	}
	return savedRunSLOBreach(run)
}

func campaignSLOBreach(run report.Result) bool {
	breaches := func(m report.MetricSet) bool {
		return m.P95MS > run.Config.JourneyLatencyLimitMS() || m.Total > 0 && float64(m.Failures)/float64(m.Total) > run.Config.MaxErrorRate
	}
	if savedRunSLOBreach(run) {
		return true
	}
	if breaches(run.Journeys) {
		return true
	}
	for _, profile := range run.Profiles {
		if breaches(profile.Journeys) {
			return true
		}
	}
	for _, window := range run.Windows {
		if breaches(window.Journeys) {
			return true
		}
		for _, profile := range window.Profiles {
			if breaches(profile.Metrics) {
				return true
			}
		}
	}
	return false
}

// matchesEarlierP95Pass verifies the original representation of a pass whose
// only newly identified limitation is the unavailable repetition screen.
// The caller still uses the current, conservative verdict for assessment.
func matchesEarlierP95Pass(saved []byte, current arrivalcampaign.P95Robustness) bool {
	if current.State != arrivalcampaign.P95Inconclusive ||
		current.Independence.State != arrivalcampaign.TrendNotAssessed {
		return false
	}
	if len(current.Reasons) != 1 || current.Reasons[0] != current.Independence.Reason {
		return false
	}
	current.State = arrivalcampaign.P95RobustPass
	current.Reasons = []string{}
	earlier, _ := json.Marshal(current)
	return bytes.Equal(saved, earlier)
}
