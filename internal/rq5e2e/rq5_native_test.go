// Package rq5e2e replays a real loopback campaign through the RQ-5 gate. It is
// a separate package so its minute of traffic does not extend the internal/cli
// test binary towards the default ten-minute package timeout.
package rq5e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/calibration"
	"github.com/LucasLuchetta/Damocline/internal/campaign"
	"github.com/LucasLuchetta/Damocline/internal/capacitygoal"
	"github.com/LucasLuchetta/Damocline/internal/capacityplan"
	"github.com/LucasLuchetta/Damocline/internal/cli"
	"github.com/LucasLuchetta/Damocline/internal/rq5"
	"github.com/LucasLuchetta/Damocline/internal/selfcalibration"
)

// startLoopbackTarget serves one route with an 8 KiB body after 25ms.
func startLoopbackTarget(t *testing.T) string {
	t.Helper()
	routes := []calibration.MirrorRoute{
		{Method: "GET", PathPrefix: "/home", Status: 200, ResponseBytes: 8 << 10, DelayMS: 25},
	}
	target, err := selfcalibration.StartMirror(routes, []string{"ok"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { target.Close() })
	return target.BaseURL()
}

// TestRQ5NativeClosedReplay exercises the production artifact decoder and
// decision gate with a real self-calibrated loopback campaign as a template.
// The subsequent distinct IDs and timestamps are synthetic test inputs;
// they are NOT independently executed repetitions or qualification evidence.
func TestRQ5NativeClosedReplay(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a bounded loopback campaign before synthetic replay")
	}
	dir := t.TempDir()
	scenario := filepath.Join(dir, "scenario.json")
	// The p95 rank interval needs 200 samples in every 5s window. Two VUs on a
	// one-step 25ms journey offer up to 400 and stay below the 100 requests/s
	// ceiling of the standard envelope.
	raw, err := json.Marshal(map[string]any{
		"name": "Synthetic loopback workload", "base_url": startLoopbackTarget(t),
		"users": 2, "duration": "15s", "window_duration": "5s",
		"request_timeout": "2s", "max_rps": 100, "p95_limit_ms": 500, "journey_p95_limit_ms": 500, "max_error_rate": 0.05,
		"network_baseline_skip_reason": "loopback_test_fixture",
		"workload_revision":            "w1", "application_revision": "a1", "environment": "loopback",
		"steps": []map[string]any{
			{"name": "home", "method": "GET", "path": "/home", "must_contain": "ok"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scenario, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	previous := selfcalibration.MinLevelDuration
	selfcalibration.MinLevelDuration = time.Second
	t.Cleanup(func() { selfcalibration.MinLevelDuration = previous })
	calibrationPath := filepath.Join(dir, "selfcal.json")
	var stdout, stderr bytes.Buffer
	if code := cli.Run([]string{"calibrate", "--config", scenario, "--users", "2", "--level-duration", "1500ms",
		"--response-bytes", "8192", "--server-delay", "25ms", "--out", calibrationPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("calibrate failed (%d): %s %s", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	campaignPath := filepath.Join(dir, "campaign.json")
	if code := cli.Run([]string{"campaign", "--config", scenario, "--warmup", "0s",
		"--observation", "15s", "--recovery", "15s", "--repeats", "2",
		"--stability-max-p95-increase-ms", "100", "--stability-max-throughput-drop-percent", "60",
		"--calibration", calibrationPath, "--require-calibration", "--authorized", "--out", campaignPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("native fixture campaign failed (%d): %s %s", code, stdout.String(), stderr.String())
	}
	raw, err = os.ReadFile(campaignPath)
	if err != nil {
		t.Fatal(err)
	}
	var template campaign.Result
	if err := json.Unmarshal(raw, &template); err != nil {
		t.Fatal(err)
	}
	native, err := capacityplan.Evaluate(template, capacitygoal.Goal{PeakUsers: 2})
	if err != nil || native.ObservedState != "OBSERVED_EXACT_TARGET_PASS" || native.State != "INSUFFICIENT_EVIDENCE" {
		t.Fatalf("native campaign must pass its prerequisites without approving capacity: %+v %v", native, err)
	}
	observation := template.Trials[0].Phases[0].Run
	cfg := observation.Config
	sealedAt := time.Now().UTC()
	p, err := rq5.Seal(rq5.Protocol{
		Mode: "closed", Target: template.Target, Scenario: template.Scenario,
		WorkloadFingerprint: cfg.WorkloadFingerprint, WorkloadRevision: cfg.WorkloadRevision,
		ApplicationRevision: cfg.ApplicationRevision, Environment: cfg.Environment,
		Level: 2, WorkerLimit: 2, MaxRPS: cfg.MaxRPS, Observation: template.Observation,
		WindowDuration: cfg.WindowDuration, RequestP95MS: cfg.P95LimitMS,
		JourneyP95MS: cfg.JourneyLatencyLimitMS(), MaxErrorRate: cfg.MaxErrorRate,
		Campaigns: 43, RepetitionsPerCampaign: 2, MinimumGap: "1s",
		ResetProtocol: "SYNTHETIC TEST ONLY: distinct replay identities, not experimental independence.",
	}, sealedAt)
	if err != nil {
		t.Fatal(err)
	}
	artifacts := make([][]byte, 0, p.Campaigns)
	clock := sealedAt.Add(2 * time.Second)
	trialID := 0
	totalBytes := 0
	for i := 0; i < p.Campaigns; i++ {
		var fixture campaign.Result
		if err := json.Unmarshal(raw, &fixture); err != nil {
			t.Fatal(err)
		}
		fixture.StartedAt = clock.UTC().Format(time.RFC3339)
		for j := range fixture.Trials {
			trialID++
			fixture.Trials[j].RunID = fmt.Sprintf("%032x", trialID)
			for k := range fixture.Trials[j].Phases {
				run := &fixture.Trials[j].Phases[k].Run
				run.StartedAt = clock.UTC().Format(time.RFC3339Nano)
				clock = clock.Add(time.Duration(run.ElapsedSeconds*float64(time.Second)) + 2*time.Second)
			}
		}
		encoded, err := json.Marshal(fixture)
		if err != nil {
			t.Fatal(err)
		}
		totalBytes += len(encoded)
		if len(encoded) > rq5.MaxFileBytes || totalBytes > rq5.MaxTotalBytes {
			t.Fatalf("native synthetic fixture exceeds the RQ-5 artifact resource limits: %d bytes", totalBytes)
		}
		artifacts = append(artifacts, encoded)
	}
	t.Logf("synthetic native replay: %d artifacts, %d bytes (not independent experiments)", len(artifacts), totalBytes)
	out, err := rq5.AssessForDemand(p, artifacts, 2, 0, 0, 0)
	if err != nil || out.State != "CONDITIONAL_STATISTICAL_SUPPORT" || out.CapacityState != "CONDITIONAL_STATISTICAL_SUPPORT" ||
		out.ObservedState != "OBSERVED_EXACT_TARGET_PASS" || out.Repetitions != 86 || len(out.Objectives) != 4 {
		t.Fatalf("native positive software replay did not reach the joint gate: %+v %v", out, err)
	}
	artifacts[1] = artifacts[0]
	out, err = rq5.AssessForDemand(p, artifacts, 2, 0, 0, 0)
	if err != nil || out.CapacityState != "INSUFFICIENT_EVIDENCE" {
		t.Fatalf("duplicate native artifact received support: %+v %v", out, err)
	}
}
