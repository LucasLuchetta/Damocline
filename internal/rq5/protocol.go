// Package rq5 implements a bounded offline repetition-tail qualification gate.
// It never generates load and does not certify independence or capacity.
package rq5

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

const (
	MaxCampaigns  = 100
	MaxFileBytes  = 16 << 20
	MaxTotalBytes = 64 << 20
)

// Protocol fixes the design before collecting campaigns. A local timestamp
// and digest detect accidental changes, but cannot attest when it was sealed.
type Protocol struct {
	SchemaVersion          int     `json:"schema_version"`
	ID                     string  `json:"protocol_id,omitempty"`
	SealedAt               string  `json:"sealed_at,omitempty"`
	Mode                   string  `json:"mode"`
	Target                 string  `json:"target"`
	Scenario               string  `json:"scenario"`
	WorkloadFingerprint    string  `json:"workload_fingerprint"`
	WorkloadRevision       string  `json:"workload_revision"`
	ApplicationRevision    string  `json:"application_revision"`
	Environment            string  `json:"environment"`
	Level                  int     `json:"level"`
	Observation            string  `json:"observation"`
	WindowDuration         string  `json:"window_duration"`
	RequestP95MS           float64 `json:"request_p95_ms"`
	JourneyP95MS           float64 `json:"journey_p95_ms"`
	MaxErrorRate           float64 `json:"max_error_rate"`
	MaxRPS                 int     `json:"max_rps"`
	WorkerLimit            int     `json:"worker_limit"`
	Campaigns              int     `json:"campaigns"`
	RepetitionsPerCampaign int     `json:"repetitions_per_campaign"`
	MinimumGap             string  `json:"minimum_gap"`
	ResetProtocol          string  `json:"reset_protocol"`
}

func Seal(p Protocol, at time.Time) (Protocol, error) {
	if p.ID != "" || p.SealedAt != "" || at.IsZero() || (p.SchemaVersion != 0 && p.SchemaVersion != 1) {
		return Protocol{}, errors.New("seal requires an unsealed draft and a valid timestamp")
	}
	p.SchemaVersion = 1
	p.SealedAt = at.UTC().Format(time.RFC3339Nano)
	if err := validate(p); err != nil {
		return Protocol{}, err
	}
	p.ID = digest(p)
	return p, nil
}

func Verify(p Protocol) error {
	if err := validate(p); err != nil {
		return err
	}
	if p.ID == "" || p.ID != digest(p) {
		return errors.New("protocol digest does not match its contents")
	}
	return nil
}

func digest(p Protocol) string {
	p.ID = ""
	b, _ := json.Marshal(p)
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b))
}

func validate(p Protocol) error {
	if p.SchemaVersion != 1 || (p.Mode != "arrival" && p.Mode != "closed") ||
		p.Level < 1 || p.Level > 10000 || p.Campaigns < 1 || p.Campaigns > MaxCampaigns ||
		p.RepetitionsPerCampaign < 2 || p.RepetitionsPerCampaign > 5 {
		return errors.New("invalid schema, mode, level, or bounded campaign/repetition count")
	}
	for _, value := range []string{p.Target, p.Scenario, p.WorkloadRevision, p.ApplicationRevision, p.Environment, p.ResetProtocol} {
		if strings.TrimSpace(value) == "" || len(value) > 2048 {
			return errors.New("target, scenario, revisions, environment and reset protocol are required and bounded")
		}
	}
	target, err := url.Parse(p.Target)
	if err != nil || target == nil || (target.Scheme != "http" && target.Scheme != "https") || target.Hostname() == "" || target.User != nil || target.Path != "" || target.RawQuery != "" || target.ForceQuery || target.Fragment != "" || target.Opaque != "" {
		return errors.New("target must be an HTTP(S) origin without credentials, path, query or fragment")
	}
	if !validDigest(p.WorkloadFingerprint) {
		return errors.New("workload fingerprint must be sha256:<64 lowercase hexadecimal characters>")
	}
	observation, obsErr := time.ParseDuration(p.Observation)
	window, winErr := time.ParseDuration(p.WindowDuration)
	if obsErr != nil || winErr != nil || observation <= 0 || window <= 0 || window > observation ||
		p.MaxRPS < 1 || p.WorkerLimit < 1 || (p.Mode == "closed" && p.WorkerLimit != p.Level) ||
		!finite(p.RequestP95MS) || p.RequestP95MS <= 0 || !finite(p.JourneyP95MS) || p.JourneyP95MS <= 0 ||
		!finite(p.MaxErrorRate) || p.MaxErrorRate < 0 || p.MaxErrorRate >= 1 {
		return errors.New("protocol requires predeclared observation/window durations, worker and request limits, and valid SLOs")
	}
	gap, err := time.ParseDuration(p.MinimumGap)
	if err != nil || gap < time.Second || gap > 24*time.Hour {
		return errors.New("minimum gap must be between 1s and 24h; it does not prove independence")
	}
	if at, err := time.Parse(time.RFC3339Nano, p.SealedAt); err != nil || at.IsZero() {
		return errors.New("invalid protocol seal timestamp")
	}
	return nil
}

func validDigest(s string) bool {
	if !strings.HasPrefix(s, "sha256:") || len(s) != 71 {
		return false
	}
	for _, c := range s[7:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
