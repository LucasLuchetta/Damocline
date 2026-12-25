package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasLuchetta/Damocline/internal/rq5"
)

func TestRQ5CommandSealsAndRejectsMissingCampaigns(t *testing.T) {
	dir := t.TempDir()
	draftPath := filepath.Join(dir, "draft.json")
	sealedPath := filepath.Join(dir, "sealed.json")
	outPath := filepath.Join(dir, "assessment.json")
	draft := rq5.Protocol{
		Mode: "arrival", Target: "http://127.0.0.1:8080", Scenario: "rq5",
		WorkloadFingerprint: "sha256:" + strings.Repeat("a", 64),
		WorkloadRevision:    "workload-v1", ApplicationRevision: "app-v1", Environment: "lab",
		Level: 4, WorkerLimit: 10, MaxRPS: 50, Observation: "10s", WindowDuration: "2s",
		RequestP95MS: 100, JourneyP95MS: 200, MaxErrorRate: 0.01,
		Campaigns: 2, RepetitionsPerCampaign: 3, MinimumGap: "1s", ResetProtocol: "Reset before every trial.",
	}
	data, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(draftPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	sealArgs := []string{"rq5", "seal", "--file", draftPath, "--out", sealedPath}
	if code := Run(sealArgs, &stdout, &stderr); code != 0 {
		t.Fatalf("seal failed: %d %s", code, stderr.String())
	}
	original, err := os.ReadFile(sealedPath)
	if err != nil {
		t.Fatal(err)
	}
	if code := Run(sealArgs, &stdout, &stderr); code != 2 {
		t.Fatalf("seal overwrite returned %d", code)
	}
	after, err := os.ReadFile(sealedPath)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatalf("seal was overwritten: %v", err)
	}
	if code := Run([]string{"rq5", "assess", "--protocol", sealedPath, "--peak-users", "4", "--out", outPath}, &stdout, &stderr); code != 2 {
		t.Fatalf("wrong demand units returned %d", code)
	}
	if code := Run([]string{"rq5", "assess", "--protocol", sealedPath, "--peak-journeys-per-second", "4", "--out", outPath}, &stdout, &stderr); code != 1 {
		t.Fatalf("missing evidence returned %d: %s", code, stderr.String())
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var assessment rq5.Assessment
	if err := json.Unmarshal(raw, &assessment); err != nil || assessment.State != "INCONCLUSIVE" || assessment.CapacityState != "INSUFFICIENT_EVIDENCE" || assessment.Demand.Target != 4 || assessment.Tails != nil {
		t.Fatalf("missing evidence qualified: %+v, %v", assessment, err)
	}
}
