package rq5

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/arrivalcampaign"
	"github.com/LucasLuchetta/Damocline/internal/campaign"
	"github.com/LucasLuchetta/Damocline/internal/capacitygoal"
	"github.com/LucasLuchetta/Damocline/internal/capacityplan"
	"github.com/LucasLuchetta/Damocline/internal/jsonartifact"
	"github.com/LucasLuchetta/Damocline/internal/report"
)

type Assessment struct {
	SchemaVersion int                              `json:"schema_version"`
	ProtocolID    string                           `json:"protocol_id"`
	State         string                           `json:"state"`
	CapacityState string                           `json:"capacity_state"`
	ObservedState string                           `json:"observed_state,omitempty"`
	Scope         Protocol                         `json:"sealed_protocol"`
	Demand        ExactDemand                      `json:"demand"`
	Campaigns     int                              `json:"campaigns"`
	Repetitions   int                              `json:"repetitions"`
	SourceSHA256  []string                         `json:"source_sha256"`
	Tails         *report.RepetitionTailAssessment `json:"repetition_tails,omitempty"`
	Reason        string                           `json:"reason"`
	Objectives    []ObjectiveBound                 `json:"objective_bounds,omitempty"`
	Limitations   []string                         `json:"limitations"`
}

type trialEvidence struct {
	id          string
	observation report.Result
	phases      []report.Result
}

type campaignEvidence struct {
	design []byte
	trials []trialEvidence
	passed bool
}

// ExactDemand binds a calculated business demand to the sealed load level.
// Closed-loop actors and open-loop scheduled starts/s are never interchangeable.
type ExactDemand struct {
	Mode           string  `json:"mode"`
	Peak           int     `json:"peak"`
	GrowthPercent  float64 `json:"growth_percent"`
	ReservePercent float64 `json:"reserve_percent"`
	Target         int     `json:"target"`
}

// ResolveDemand validates the mode and requires the exact predeclared level.
// Zero peak values mean the sealed level itself, without growth or reserve.
func ResolveDemand(p Protocol, peakUsers, peakStarts int, growth, reserve float64) (ExactDemand, error) {
	if err := Verify(p); err != nil {
		return ExactDemand{}, err
	}
	d := ExactDemand{Mode: p.Mode, Peak: p.Level, Target: p.Level, GrowthPercent: growth, ReservePercent: reserve}
	if peakUsers == 0 && peakStarts == 0 {
		if growth != 0 || reserve != 0 {
			return ExactDemand{}, errors.New("growth and reserve require an explicit peak demand")
		}
		return d, nil
	}
	var err error
	switch {
	case p.Mode == "closed" && peakUsers > 0 && peakStarts == 0:
		d.Peak = peakUsers
		d.Target, err = capacitygoal.EvaluatedUsers(capacitygoal.Goal{PeakUsers: peakUsers, GrowthPercent: growth, ReservePercent: reserve})
	case p.Mode == "arrival" && peakStarts > 0 && peakUsers == 0:
		d.Peak = peakStarts
		d.Target, err = capacitygoal.EvaluatedJourneyStarts(capacitygoal.JourneyStartGoal{PeakStartsPerSecond: peakStarts, GrowthPercent: growth, ReservePercent: reserve})
	default:
		return ExactDemand{}, errors.New("peak demand units must match the sealed protocol mode")
	}
	if err != nil {
		return ExactDemand{}, err
	}
	if d.Target != p.Level {
		return ExactDemand{}, errors.New("calculated demand must equal the sealed exact level; no extrapolation is supported")
	}
	return d, nil
}

func Assess(p Protocol, artifacts [][]byte) (Assessment, error) {
	return assess(p, artifacts, decodeCampaign)
}

func AssessForDemand(p Protocol, artifacts [][]byte, peakUsers, peakStarts int, growth, reserve float64) (Assessment, error) {
	demand, err := ResolveDemand(p, peakUsers, peakStarts, growth, reserve)
	if err != nil {
		return Assessment{}, err
	}
	out, err := Assess(p, artifacts)
	if err == nil {
		out.Demand = demand
	}
	return out, err
}

func assess(p Protocol, artifacts [][]byte, decode func(Protocol, []byte) (campaignEvidence, error)) (Assessment, error) {
	if err := Verify(p); err != nil {
		return Assessment{}, err
	}
	out := Assessment{
		SchemaVersion: 2, ProtocolID: p.ID, State: "INCONCLUSIVE", Campaigns: len(artifacts),
		CapacityState: "INSUFFICIENT_EVIDENCE", Scope: p,
		Demand:       ExactDemand{Mode: p.Mode, Peak: p.Level, Target: p.Level},
		SourceSHA256: []string{},
		Limitations: []string{
			"Local protocol seals and source digests do not authenticate producers, clocks or predeclaration.",
			"Resets and gaps are declared design controls, not proof of independence or representativeness.",
			"Conditional observation-window objective bounds are not capacity certification, future error-budget guarantees or infrastructure recommendations.",
		},
	}
	if len(artifacts) != p.Campaigns {
		out.Reason = "Exactly the predeclared number of campaigns is required; do not replace failed or missing campaigns."
		return out, nil
	}
	total := 0
	digests := make(map[string]bool, len(artifacts))
	for _, raw := range artifacts {
		if len(raw) == 0 || len(raw) > MaxFileBytes || len(raw) > MaxTotalBytes-total {
			return Assessment{}, errors.New("campaign artifact resource limit exceeded")
		}
		total += len(raw)
		d := fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
		out.SourceSHA256 = append(out.SourceSHA256, d)
		if digests[d] {
			out.Reason = "Duplicate campaign artifact cannot count as independent evidence."
			return out, nil
		}
		digests[d] = true
	}
	sealed, _ := time.Parse(time.RFC3339Nano, p.SealedAt)
	gap, _ := time.ParseDuration(p.MinimumGap)
	seen := make(map[string]bool)
	var design []byte
	var previousEnd, previousStart time.Time
	var observations []report.Result
	for index, raw := range artifacts {
		evidence, err := decode(p, raw)
		if err != nil {
			out.Reason = fmt.Sprintf("Campaign %d did not pass native artifact replay: %v", index+1, err)
			return out, nil
		}
		if !evidence.passed || len(evidence.trials) != p.RepetitionsPerCampaign {
			out.Reason = fmt.Sprintf("Campaign %d lacks all predeclared passing native trials.", index+1)
			return out, nil
		}
		if len(evidence.design) == 0 || (design != nil && !bytes.Equal(design, evidence.design)) {
			out.Reason = "Campaign designs differ; observation counts cannot be combined."
			return out, nil
		}
		design = evidence.design
		for _, trial := range evidence.trials {
			if trial.id == "" || seen[trial.id] {
				out.Reason = "Missing or reused trial identity."
				return out, nil
			}
			seen[trial.id] = true
			if len(trial.phases) == 0 || !matchesObservation(p, trial.observation) {
				out.Reason = "A trial lacks its declared observation design."
				return out, nil
			}
			for phaseIndex, phase := range trial.phases {
				if hasUnresolvedTransport(phase) {
					out.Reason = "Transport failures or transparent retries require independently reconciled delivery evidence."
					return out, nil
				}
				start, end, ok := phaseTimes(phase)
				if !ok || !start.After(sealed) || (!previousStart.IsZero() && !start.After(previousStart)) {
					out.Reason = "Missing, invalid, duplicate, out-of-order or pre-seal phase timestamp."
					return out, nil
				}
				minimum := previousEnd
				if phaseIndex == 0 {
					minimum = minimum.Add(gap)
				}
				if !previousEnd.IsZero() && start.Before(minimum.Add(-time.Millisecond)) {
					out.Reason = "Phases overlap or the declared inter-trial gap is missing."
					return out, nil
				}
				previousStart, previousEnd = start, end
			}
			observations = append(observations, trial.observation)
		}
	}
	out.Repetitions = len(observations)
	tails := report.AssessRepetitionTails(observations, p.Campaigns*p.RepetitionsPerCampaign)
	out.Tails = &tails
	out.Reason = tails.Reason
	// The marginal latency bounds remain available for diagnostics.
	// Only the four-endpoint simultaneous one-sided gate may approve.
	if tails.Requests != nil && tails.Journeys != nil {
		bounds, err := objectiveBounds(observations, p.MaxErrorRate)
		if err != nil {
			out.Reason = "Unable to establish joint objective evidence: " + err.Error()
			return out, nil
		}
		out.ObservedState = "OBSERVED_EXACT_TARGET_PASS"
		out.Objectives = bounds
		out.Reason = "At least one simultaneous upper bound does not establish its declared latency or error budget."
		applyJointDecision(&out, tails, bounds)
	}
	return out, nil
}

// applyJointDecision is called only after native replay and the recomputed
// repetition evidence gate. An asserted assessment JSON is never an input.
func applyJointDecision(out *Assessment, tails report.RepetitionTailAssessment, bounds []ObjectiveBound) {
	if out.ObservedState == "OBSERVED_EXACT_TARGET_PASS" && supportsTailBudget(tails) && supportsAllObjectives(bounds) {
		out.State = "CONDITIONAL_STATISTICAL_SUPPORT"
		out.CapacityState = "CONDITIONAL_STATISTICAL_SUPPORT"
		out.Reason = "All four objective upper bounds are strictly below their budgets, with at least 95% joint one-sided coverage conditional on independent repetitions. Native capacity gates also passed at the exact sealed demand; this is not certification."
	}
}

func supportsTailBudget(tails report.RepetitionTailAssessment) bool {
	return tails.State == "CONDITIONAL_BELOW_TAIL_BUDGET" && tails.Requests != nil && tails.Journeys != nil &&
		tails.Requests.Upper95 >= 0 && tails.Requests.Upper95 < 0.05 &&
		tails.Journeys.Upper95 >= 0 && tails.Journeys.Upper95 < 0.05
}

// A native report alone cannot establish delivery across ambiguous network failures
// or transparent retries. Do not interpret these as application capacity evidence.
func hasUnresolvedTransport(run report.Result) bool {
	d := run.Metrics.HTTP
	if d.NetworkTimeouts != 0 || d.DNSFailures != 0 || d.ConnectionFailures != 0 || d.TLSFailures != 0 || d.TransportFailures != 0 {
		return true
	}
	for _, step := range run.Steps {
		if step.HTTPTrace.TransportRetryCount != 0 {
			return true
		}
	}
	return false
}

func phaseTimes(run report.Result) (time.Time, time.Time, bool) {
	start, err := time.Parse(time.RFC3339Nano, run.StartedAt)
	if err != nil || start.IsZero() || !finite(run.ElapsedSeconds) || run.ElapsedSeconds <= 0 ||
		run.ElapsedSeconds > 24*60*60 {
		return time.Time{}, time.Time{}, false
	}
	end := start.Add(time.Duration(run.ElapsedSeconds * float64(time.Second)))
	return start, end, end.After(start)
}

func matchesObservation(p Protocol, run report.Result) bool {
	c := run.Config
	duration, err := time.ParseDuration(p.Observation)
	runDuration, runErr := time.ParseDuration(c.Duration)
	window, winErr := time.ParseDuration(p.WindowDuration)
	runWindow, runWinErr := time.ParseDuration(c.WindowDuration)
	if err != nil || runErr != nil || winErr != nil || runWinErr != nil {
		return false
	}
	return run.SchemaVersion >= report.WindowLatencyTailSchemaVersion &&
		run.Name == p.Scenario && run.Target == p.Target && run.Outcome == "PASS" &&
		c.Mode == p.Mode && c.Users == p.WorkerLimit && c.WorkloadFingerprint == p.WorkloadFingerprint &&
		c.WorkloadRevision == p.WorkloadRevision && c.ApplicationRevision == p.ApplicationRevision &&
		c.Environment == p.Environment && c.MaxRPS == p.MaxRPS &&
		runDuration == duration && runWindow == window &&
		run.ObservationSeconds == duration.Seconds() &&
		c.P95LimitMS == p.RequestP95MS && c.JourneyLatencyLimitMS() == p.JourneyP95MS &&
		c.MaxErrorRate == p.MaxErrorRate && (p.Mode != "arrival" || c.ArrivalRate == p.Level)
}

// nativeRequiredPhaseQualified checks persisted and recomputed evidence at
// every required phase, not only the observations used by the statistics.
func nativeRequiredPhaseQualified(run, observation report.Result) bool {
	if run.Quality == nil || run.Quality.State != report.QualityValid ||
		report.AssessQuality(run).State != report.QualityValid ||
		report.GeneratorCapacityIssue(run) != "" || !report.SameGeneratorEnvelope(run, observation) {
		return false
	}
	return !hasUnresolvedTransport(run)
}

func decodeCampaign(p Protocol, raw []byte) (campaignEvidence, error) {
	if err := jsonartifact.RejectDuplicateKeys(raw); err != nil {
		return campaignEvidence{}, err
	}
	if err := report.ValidateMetricCountersInArtifactJSON(raw); err != nil {
		return campaignEvidence{}, err
	}
	if p.Mode == "arrival" {
		return decodeArrival(p, raw)
	}
	return decodeClosed(p, raw)
}

func decodeArrival(p Protocol, raw []byte) (campaignEvidence, error) {
	if err := arrivalcampaign.ValidateArtifactJSON(raw); err != nil {
		return campaignEvidence{}, err
	}
	var saved arrivalcampaign.Result
	if err := json.Unmarshal(raw, &saved); err != nil {
		return campaignEvidence{}, err
	}
	if saved.ExecutionState != "COMPLETED" || saved.PendingTrial != nil || saved.Outcome != "PASS" ||
		saved.Repeats != p.RepetitionsPerCampaign || saved.BaseStartsPerSecond != p.Level {
		return campaignEvidence{}, errors.New("arrival campaign is not a completed passing exact-level campaign")
	}
	goal := capacitygoal.JourneyStartGoal{PeakStartsPerSecond: p.Level}
	if saved.PeakStartsPerSecond > 0 {
		goal = capacitygoal.JourneyStartGoal{PeakStartsPerSecond: saved.PeakStartsPerSecond, GrowthPercent: saved.GrowthPercent, ReservePercent: saved.ReservePercent}
	}
	native, err := capacitygoal.EvaluateJourneyCampaign(saved, goal)
	if err != nil {
		return campaignEvidence{}, err
	}
	out := campaignEvidence{passed: native.ObservedState == "OBSERVED_EXACT_TARGET_PASS" &&
		native.TargetStartsPerSecond == p.Level && native.P95Robustness != nil &&
		native.P95Robustness.Independence.State == arrivalcampaign.TrendNotDetected}
	for _, trial := range saved.Trials {
		t := trialEvidence{id: trial.RunID}
		if trial.Outcome != "PASS" {
			out.passed = false
		}
		count := 0
		for _, phase := range trial.Phases {
			t.phases = append(t.phases, phase.Run)
			if phase.Name == "observation" && phase.EvidenceState == "PASS_OBSERVED" {
				t.observation = phase.Run
				count++
			}
		}
		if count != 1 {
			out.passed = false
		} else {
			for _, phase := range trial.Phases {
				if phase.Name != "warmup" && !nativeRequiredPhaseQualified(phase.Run, t.observation) {
					out.passed = false
				}
			}
		}
		out.trials = append(out.trials, t)
	}
	saved.StartedAt, saved.ExecutionState, saved.Outcome = "", "", ""
	saved.Trials, saved.PendingTrial, saved.Notes, saved.P95Robustness = nil, nil, nil, nil
	out.design, err = json.Marshal(saved)
	return out, err
}

func decodeClosed(p Protocol, raw []byte) (campaignEvidence, error) {
	if err := capacityplan.ValidateCampaignArtifact(raw); err != nil {
		return campaignEvidence{}, err
	}
	var saved campaign.Result
	if err := json.Unmarshal(raw, &saved); err != nil {
		return campaignEvidence{}, err
	}
	if saved.ExecutionState != "COMPLETED" || saved.PendingTrial != nil || saved.Outcome != "PASS" ||
		saved.Repeats != p.RepetitionsPerCampaign || saved.BaseUsers != p.Level {
		return campaignEvidence{}, errors.New("closed campaign is not a completed passing exact-level campaign")
	}
	native, err := capacityplan.Evaluate(saved, capacitygoal.Goal{PeakUsers: p.Level})
	if err != nil {
		return campaignEvidence{}, err
	}
	audit := capacityplan.AuditCampaign(saved)
	out := campaignEvidence{passed: native.ObservedState == "OBSERVED_EXACT_TARGET_PASS" &&
		audit.State == "OBSERVED_PASS_ONLY" && audit.MeasurementQuality == report.QualityValid &&
		audit.IdentityStatus == "CONSISTENT" && audit.GeneratorRuntimeStatus == "CONSISTENT" && audit.GeneratorCapacityStatus == "CONSISTENT"}
	for _, trial := range saved.Trials {
		t := trialEvidence{id: trial.RunID}
		if trial.Outcome != "PASS" {
			out.passed = false
		}
		count := 0
		for _, phase := range trial.Phases {
			t.phases = append(t.phases, phase.Run)
			if phase.Name == "observation" && phase.EvidenceState == "PASS_OBSERVED" {
				t.observation = phase.Run
				count++
			}
		}
		if count != 1 {
			out.passed = false
		} else {
			for _, phase := range trial.Phases {
				if phase.Name != "warmup" && !nativeRequiredPhaseQualified(phase.Run, t.observation) {
					out.passed = false
				}
			}
		}
		out.trials = append(out.trials, t)
	}
	saved.StartedAt, saved.ExecutionState, saved.Outcome = "", "", ""
	saved.Trials, saved.PendingTrial, saved.Notes, saved.ObservationVariability = nil, nil, nil, nil
	out.design, err = json.Marshal(saved)
	return out, err
}
