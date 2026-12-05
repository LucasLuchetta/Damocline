package report

import (
	"math"
	"time"
)

// WindowLatencyTailSchemaVersion introduces optional descriptive evidence.
// Missing evidence is unknown, never zero exceedances.
const WindowLatencyTailSchemaVersion = 41

// LatencyTail counts completed metric observations strictly above the
// configured threshold. Failures with measured latencies are included;
// cancelled observations are not in Samples and are recorded separately.
type LatencyTail struct {
	ThresholdMS float64 `json:"threshold_ms"`
	Samples     int     `json:"samples"`
	Exceedances int     `json:"exceedances"`
	Failures    int     `json:"failures"`
	Cancelled   int     `json:"cancelled"`
}

// WindowLatencyTail is descriptive evidence, not proof of independent blocks.
type WindowLatencyTail struct {
	Requests LatencyTail `json:"requests"`
	Journeys LatencyTail `json:"journeys"`
}

// ObserveLatencyTail reads the existing raw duration ledger before Snapshot
// discards it. It retains counts only and does not modify the metric set.
// Threshold comparison uses the unrounded duration in milliseconds.
func (m *MetricSet) ObserveLatencyTail(thresholdMS float64) (LatencyTail, bool) {
	if m == nil || !validTailThreshold(thresholdMS) || len(m.durations) != m.Total {
		return LatencyTail{}, false
	}
	out := LatencyTail{ThresholdMS: thresholdMS, Samples: m.Total, Failures: m.Failures, Cancelled: m.Cancelled}
	for _, latency := range m.durations {
		if latency < 0 {
			return LatencyTail{}, false
		}
		if float64(latency)/float64(time.Millisecond) > thresholdMS {
			out.Exceedances++
		}
	}
	return out, validLatencyTail(out, *m, thresholdMS)
}

func validTailThreshold(value float64) bool {
	return value > 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validLatencyTail(t LatencyTail, m MetricSet, threshold float64) bool {
	return validTailThreshold(threshold) && t.ThresholdMS == threshold &&
		t.Samples >= 0 && t.Samples == m.Total &&
		t.Exceedances >= 0 && t.Exceedances <= t.Samples &&
		t.Failures >= 0 && t.Failures <= t.Samples && t.Failures == m.Failures &&
		t.Cancelled >= 0 && t.Cancelled == m.Cancelled
}

// ValidWindowLatencyTails checks schema, coverage and arithmetic consistency.
// It cannot reconstruct exceedances from a persisted p95 or prove the
// authenticity of the original observations. All-absent optional evidence
// is allowed for compatibility, but is unavailable for any future analysis.
func ValidWindowLatencyTails(r Result) bool {
	present := 0
	for _, w := range r.Windows {
		if w.LatencyTail == nil {
			continue
		}
		present++
		if r.SchemaVersion < WindowLatencyTailSchemaVersion ||
			!validLatencyTail(w.LatencyTail.Requests, w.Metrics, r.Config.P95LimitMS) ||
			!validLatencyTail(w.LatencyTail.Journeys, w.Journeys, r.Config.JourneyLatencyLimitMS()) {
			return false
		}
	}
	return present == 0 || present == len(r.Windows)
}
