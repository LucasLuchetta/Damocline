// Package report summarizes measured traffic and emits redacted run artifacts.
package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/appmetrics"
	"github.com/LucasLuchetta/Damocline/internal/calibration"
	"github.com/LucasLuchetta/Damocline/internal/generatorhealth"
	"github.com/LucasLuchetta/Damocline/internal/statistics"
)

// CurrentSchemaVersion is the newest persisted HTTP run report schema emitted
// by the engine. Readers must reject future versions until their semantics are
// reviewed and supported. Version 20 adds DNS and connection failure details
// to HTTP diagnostics, v21 adds seeded think-time provenance, v22 adds
// completed journeys to observation windows, v23 records generator resource
// guardrails, v24 identifies explicit cleanup steps, v25 may attach a bounded
// application-metrics timeline, v26 records per-journey weighted-profile
// selection semantics and per-profile start/actor ledgers, v27 records
// per-workflow cookie-session scope names, v28 records configured connection
// limits and observed connection-acquisition waits, v29 records local
// request-construction rejections caused by bounded template expansion, and
// v30 records percentile methods and exact IID order-statistic rank intervals;
// v31 records path-free generator runtime and executable provenance; v32 adds
// conditional exact IID rank intervals for p99 when sample counts permit them.
// Version 33 requires measured OS process CPU and preserves unavailable Go
// runtime CPU-class estimates as unknown rather than measured idle CPU.
// Version 34 requires DNS and TLS failure subtype counters that reconcile
// exactly with the DNS and TLS failure totals in every HTTP ledger.
// Version 35 may record an optional journey_p95_limit_ms that replaces
// p95_limit_ms for completed-journey latency objectives only (ADR 0150).
// Version 37 may record a bounded pre-load network-path baseline (ADR 0153).
// Version 38 records the load envelope (standard or opt-in extended) that
// bounded the run (ADR 0155).
// Version 39 may embed a workload self-calibration artifact (ADR 0154).
// Version 40 records executed workflow-mix goodness-of-fit evidence,
// per-workflow write and data-variability declarations and optional
// user-provided reference counts (ADR 0171).
// Version 41 may record threshold-specific aggregate latency counts per window.
const CurrentSchemaVersion = 41

// ScenarioCalibrationSchemaVersion is the first run schema that may embed a
// workload self-calibration artifact.
const ScenarioCalibrationSchemaVersion = 39

// JourneyP95LimitSchemaVersion is the first run schema that may carry
// RunConfig.JourneyP95LimitMS.
const JourneyP95LimitSchemaVersion = 35

// GeneratorIdentity records path-free runtime and executable provenance.
// It identifies the generator process, not the physical host or target.
type GeneratorIdentity struct {
	OS                   string `json:"os"`
	Architecture         string `json:"architecture"`
	GoVersion            string `json:"go_version"`
	RunnerIdentityMethod string `json:"runner_identity_method"`
	RunnerIdentity       string `json:"runner_identity"`
}

const (
	PercentileEstimatorNearestRank       = "NEAREST_RANK"
	P95IntervalMethodExactBinomialRanks  = "EXACT_BINOMIAL_ORDER_STATISTIC_RANKS"
	P95IntervalAssumptionIIDStationarity = "IID_STATIONARY_OBSERVATIONS"
	P99IntervalMethodExactBinomialRanks  = "EXACT_BINOMIAL_ORDER_STATISTIC_RANKS"
)

// StatisticalMethods makes the persisted estimator and confidence method
// explicit so an offline reviewer can interpret the report without assuming
// undocumented implementation defaults.
type StatisticalMethods struct {
	PercentileEstimator   string  `json:"percentile_estimator"`
	P95IntervalMethod     string  `json:"p95_interval_method"`
	P95IntervalConfidence float64 `json:"p95_interval_confidence"`
	P95IntervalAssumption string  `json:"p95_interval_assumption"`
	P99IntervalMethod     string  `json:"p99_interval_method"`
	P99IntervalConfidence float64 `json:"p99_interval_confidence"`
	P99IntervalAssumption string  `json:"p99_interval_assumption"`
}

func CurrentStatisticalMethods() StatisticalMethods {
	return StatisticalMethods{
		PercentileEstimator: PercentileEstimatorNearestRank, P95IntervalMethod: P95IntervalMethodExactBinomialRanks,
		P95IntervalConfidence: 0.95, P95IntervalAssumption: P95IntervalAssumptionIIDStationarity,
		P99IntervalMethod: P99IntervalMethodExactBinomialRanks, P99IntervalConfidence: 0.95,
		P99IntervalAssumption: P95IntervalAssumptionIIDStationarity,
	}
}

// StatisticalMethodsV30 returns the method metadata persisted by schemas 30
// and 31, before conditional p99 rank intervals were recorded.
func StatisticalMethodsV30() StatisticalMethods {
	return StatisticalMethods{PercentileEstimator: PercentileEstimatorNearestRank,
		P95IntervalMethod: P95IntervalMethodExactBinomialRanks, P95IntervalConfidence: 0.95,
		P95IntervalAssumption: P95IntervalAssumptionIIDStationarity}
}

type P99IntervalState string

const (
	P99IntervalConditionalIID P99IntervalState = "CONDITIONAL_IID_INTERVAL"
	P99IntervalInsufficient   P99IntervalState = "INSUFFICIENT_SAMPLES"
	P99IntervalResourceLimit  P99IntervalState = "ANALYSIS_RESOURCE_LIMIT"
	P99IntervalNotRecorded    P99IntervalState = "INTERVAL_NOT_RECORDED"
)

func (m MetricSet) P99RankIntervalState() P99IntervalState {
	minimum, err := statistics.MinimumSamplesForPercentileRankInterval95(0.99)
	if err != nil || m.Total < minimum {
		return P99IntervalInsufficient
	}
	if m.Total > statistics.MaxExactPercentileRankIntervalSamples {
		return P99IntervalResourceLimit
	}
	if m.P99IID95Exact {
		return P99IntervalConditionalIID
	}
	return P99IntervalNotRecorded
}

type MetricSet struct {
	Total                       int                     `json:"total"`
	Success                     int                     `json:"success"`
	Failures                    int                     `json:"failures"`
	Cancelled                   int                     `json:"cancelled"`
	RequestConstructionFailures int                     `json:"request_construction_failures,omitempty"`
	P50MS                       float64                 `json:"p50_ms"`
	MeanMS                      float64                 `json:"mean_ms"`
	P95MS                       float64                 `json:"p95_ms"`
	P95IID95LowerMS             float64                 `json:"p95_iid_95_lower_ms,omitempty"`
	P95IID95UpperMS             float64                 `json:"p95_iid_95_upper_ms,omitempty"`
	P95IID95Approximation       bool                    `json:"p95_iid_95_approximation,omitempty"`
	P95IID95Exact               bool                    `json:"p95_iid_95_exact,omitempty"`
	P99MS                       float64                 `json:"p99_ms"`
	P99IID95LowerMS             float64                 `json:"p99_iid_95_lower_ms,omitempty"`
	P99IID95UpperMS             float64                 `json:"p99_iid_95_upper_ms,omitempty"`
	P99IID95Exact               bool                    `json:"p99_iid_95_exact,omitempty"`
	Reasons                     map[string]int          `json:"failure_reasons,omitempty"`
	HTTP                        HTTPDiagnostics         `json:"http_diagnostics,omitempty"`
	ResponseBody                ResponseBodyDiagnostics `json:"response_body,omitzero"`
	durations                   []time.Duration
	totalDuration               time.Duration
}

// ResponseBodyDiagnostics summarizes body-read outcomes without preserving body data.
type ResponseBodyDiagnostics struct {
	CompleteObservations   int64 `json:"complete_observations"`
	IncompleteObservations int64 `json:"incomplete_observations"`
	OversizedObservations  int64 `json:"oversized_observations"`
	MinBytes               int64 `json:"min_bytes"`
	MaxBytes               int64 `json:"max_bytes"`
	TotalBytes             int64 `json:"total_bytes"`
}

// ResponseBodyState classifies one response body's bounded read outcome.
type ResponseBodyState string

const (
	ResponseBodyComplete   ResponseBodyState = "complete"
	ResponseBodyIncomplete ResponseBodyState = "incomplete"
	ResponseBodyOversized  ResponseBodyState = "oversized"
)

// RecordResponseBody adds one response body read outcome. Byte sizes are kept
// only for complete bodies within the configured response limit.
func (m *MetricSet) RecordResponseBody(state ResponseBodyState, size int64) {
	d := &m.ResponseBody
	switch state {
	case ResponseBodyComplete:
		if d.CompleteObservations == 0 || size < d.MinBytes {
			d.MinBytes = size
		}
		if size > d.MaxBytes {
			d.MaxBytes = size
		}
		d.CompleteObservations++
		d.TotalBytes += size
	case ResponseBodyIncomplete:
		d.IncompleteObservations++
	case ResponseBodyOversized:
		d.OversizedObservations++
	}
}

// HTTPDiagnostics counts observed HTTP responses and classified client-side
// outcomes. A zero status count is unknown/no response, not an HTTP status.
type HTTPDiagnostics struct {
	FailureClassificationVersion int         `json:"failure_classification_version,omitempty"`
	StatusCodes                  map[int]int `json:"status_codes,omitempty"`
	Status1xx                    int         `json:"status_1xx"`
	Status2xx                    int         `json:"status_2xx"`
	Status3xx                    int         `json:"status_3xx"`
	Status4xx                    int         `json:"status_4xx"`
	Status5xx                    int         `json:"status_5xx"`
	RedirectResponses            int         `json:"redirect_responses"`
	RateLimitedResponses         int         `json:"rate_limited_responses"`
	AssertionFailures            int         `json:"assertion_failures"`
	NetworkTimeouts              int         `json:"network_timeouts"`
	DNSFailures                  int         `json:"dns_failures"`
	ConnectionFailures           int         `json:"connection_failures"`
	TLSFailures                  int         `json:"tls_failures"`
	TransportFailures            int         `json:"transport_failures"`
	UnexpectedResponseSizes      int         `json:"unexpected_response_sizes"`
	// FailureSubtypes is required from schema v34. Absence in older reports
	// means the subtype was not recorded, never that its count was zero.
	FailureSubtypes *FailureSubtypes `json:"failure_subtypes,omitempty"`
}

// FailureSubtypes partitions client-observed DNS and TLS failures by the Go
// error class that was observed. A subtype describes the client-side error
// surface only; it is not a root-cause diagnosis of the resolver or server.
type FailureSubtypes struct {
	DNSNotFound       int `json:"dns_not_found"`
	DNSTemporary      int `json:"dns_temporary"`
	DNSTimeout        int `json:"dns_timeout"`
	DNSOther          int `json:"dns_other"`
	TLSCertificate    int `json:"tls_certificate"`
	TLSNonTLSResponse int `json:"tls_non_tls_response"`
	TLSOther          int `json:"tls_other"`
}

// Failure subtype labels recorded by HTTPDiagnostics.Record.
const (
	FailureSubtypeDNSNotFound       = "dns_not_found"
	FailureSubtypeDNSTemporary      = "dns_temporary"
	FailureSubtypeDNSTimeout        = "dns_timeout"
	FailureSubtypeDNSOther          = "dns_other"
	FailureSubtypeTLSCertificate    = "tls_certificate"
	FailureSubtypeTLSNonTLSResponse = "tls_non_tls_response"
	FailureSubtypeTLSOther          = "tls_other"
)

func (f *FailureSubtypes) fields() []*int {
	return []*int{&f.DNSNotFound, &f.DNSTemporary, &f.DNSTimeout, &f.DNSOther, &f.TLSCertificate, &f.TLSNonTLSResponse, &f.TLSOther}
}

// DNSTotal returns the sum of DNS subtype counters.
func (f FailureSubtypes) DNSTotal() int {
	return f.DNSNotFound + f.DNSTemporary + f.DNSTimeout + f.DNSOther
}

// TLSTotal returns the sum of TLS subtype counters.
func (f FailureSubtypes) TLSTotal() int {
	return f.TLSCertificate + f.TLSNonTLSResponse + f.TLSOther
}

func (f *FailureSubtypes) record(subtype string) {
	switch subtype {
	case FailureSubtypeDNSNotFound:
		f.DNSNotFound++
	case FailureSubtypeDNSTemporary:
		f.DNSTemporary++
	case FailureSubtypeDNSTimeout:
		f.DNSTimeout++
	case FailureSubtypeDNSOther:
		f.DNSOther++
	case FailureSubtypeTLSCertificate:
		f.TLSCertificate++
	case FailureSubtypeTLSNonTLSResponse:
		f.TLSNonTLSResponse++
	case FailureSubtypeTLSOther:
		f.TLSOther++
	}
}

func (d *HTTPDiagnostics) Record(statusCode int, reason string, assertionFailure, tlsFailure bool, subtype string) {
	d.FailureClassificationVersion = 1
	if d.FailureSubtypes == nil {
		d.FailureSubtypes = &FailureSubtypes{}
	}
	if tlsFailure {
		switch subtype {
		case FailureSubtypeTLSCertificate, FailureSubtypeTLSNonTLSResponse:
			d.FailureSubtypes.record(subtype)
		default:
			d.FailureSubtypes.record(FailureSubtypeTLSOther)
		}
	}
	if reason == "dns_failure" {
		switch subtype {
		case FailureSubtypeDNSNotFound, FailureSubtypeDNSTemporary, FailureSubtypeDNSTimeout:
			d.FailureSubtypes.record(subtype)
		default:
			d.FailureSubtypes.record(FailureSubtypeDNSOther)
		}
	}
	if statusCode >= 100 && statusCode <= 599 {
		if d.StatusCodes == nil {
			d.StatusCodes = make(map[int]int)
		}
		d.StatusCodes[statusCode]++
		switch statusCode / 100 {
		case 1:
			d.Status1xx++
		case 2:
			d.Status2xx++
		case 3:
			d.Status3xx++
			if statusCode == 300 || statusCode == 301 || statusCode == 302 || statusCode == 303 || statusCode == 305 || statusCode == 307 || statusCode == 308 {
				d.RedirectResponses++
			}
		case 4:
			d.Status4xx++
		case 5:
			d.Status5xx++
		}
		if statusCode == 429 {
			d.RateLimitedResponses++
		}
	}
	if assertionFailure {
		d.AssertionFailures++
	}
	if tlsFailure {
		d.TLSFailures++
	}
	switch reason {
	case "timeout":
		d.NetworkTimeouts++
	case "dns_failure":
		d.DNSFailures++
		d.TransportFailures++
	case "connection_failure":
		d.ConnectionFailures++
		d.TransportFailures++
	case "transport", "body_read":
		if !tlsFailure {
			d.TransportFailures++
		}
	case "response_too_large":
		d.UnexpectedResponseSizes++
	}
}

// HTTPTrace records client-observed transport phases. A zero count means the
// phase was not attempted (for example, DNS on a reused connection); it does
// not mean the phase took zero time.
type HTTPTrace struct {
	RequestAttemptCount    int     `json:"request_attempt_count"`
	WriteCount             int     `json:"request_write_count"`
	WriteMS                float64 `json:"request_write_ms,omitempty"`
	WriteFailedCount       int     `json:"request_write_failed_count,omitempty"`
	DNSStartCount          int     `json:"dns_start_count"`
	RateWaitCount          int     `json:"rate_wait_count"`
	RateWaitMS             float64 `json:"rate_wait_ms,omitempty"`
	RateWaitCancelledCount int     `json:"rate_wait_cancelled_count,omitempty"`
	DNSCount               int     `json:"dns_count"`
	DNSMS                  float64 `json:"dns_ms,omitempty"`
	ConnectCount           int     `json:"connect_count"`
	ConnectStartCount      int     `json:"connect_start_count"`
	ConnectMS              float64 `json:"connect_ms,omitempty"`
	ConnectionAcquireCount int     `json:"connection_acquire_count,omitempty"`
	ConnectionAcquireMS    float64 `json:"connection_acquire_ms,omitempty"`
	ConnectionReusedCount  int     `json:"connection_reused_count,omitempty"`
	ConnectionWaitCount    int     `json:"connection_wait_count,omitempty"`
	ConnectionWaitMS       float64 `json:"connection_wait_ms,omitempty"`
	// TransportRetryCount (schema v36, ADR 0151) counts connection
	// acquisitions after the first within one request attempt: Go's
	// transport transparently retried the request on another connection
	// after a reused connection failed before any response byte. Phase
	// callback counters remain raw event counts, so a retried attempt may
	// contribute more than one acquisition, write or connect.
	TransportRetryCount int     `json:"transport_retry_count,omitempty"`
	TLSCount            int     `json:"tls_count"`
	TLSStartCount       int     `json:"tls_start_count"`
	TLSMS               float64 `json:"tls_ms,omitempty"`
	FirstByteCount      int     `json:"first_byte_count"`
	FirstByteMS         float64 `json:"first_byte_ms,omitempty"`
	BodyCount           int     `json:"body_count"`
	BodyMS              float64 `json:"body_ms,omitempty"`
	BodyIncompleteCount int     `json:"body_incomplete_count,omitempty"`
	CompleteCount       int     `json:"complete_count"`
	CompleteMS          float64 `json:"complete_ms,omitempty"`
}

func (t *HTTPTrace) Record(o HTTPTrace) {
	t.RequestAttemptCount += o.RequestAttemptCount
	t.WriteCount += o.WriteCount
	t.WriteMS += o.WriteMS
	t.WriteFailedCount += o.WriteFailedCount
	t.DNSStartCount += o.DNSStartCount
	t.RateWaitCount += o.RateWaitCount
	t.RateWaitMS += o.RateWaitMS
	t.RateWaitCancelledCount += o.RateWaitCancelledCount
	t.DNSCount += o.DNSCount
	t.DNSMS += o.DNSMS
	t.ConnectCount += o.ConnectCount
	t.ConnectStartCount += o.ConnectStartCount
	t.ConnectMS += o.ConnectMS
	t.ConnectionAcquireCount += o.ConnectionAcquireCount
	t.ConnectionAcquireMS += o.ConnectionAcquireMS
	t.ConnectionReusedCount += o.ConnectionReusedCount
	t.TransportRetryCount += o.TransportRetryCount
	t.ConnectionWaitCount += o.ConnectionWaitCount
	t.ConnectionWaitMS += o.ConnectionWaitMS
	t.TLSCount += o.TLSCount
	t.TLSStartCount += o.TLSStartCount
	t.TLSMS += o.TLSMS
	t.FirstByteCount += o.FirstByteCount
	t.FirstByteMS += o.FirstByteMS
	t.BodyCount += o.BodyCount
	t.BodyMS += o.BodyMS
	t.BodyIncompleteCount += o.BodyIncompleteCount
	t.CompleteCount += o.CompleteCount
	t.CompleteMS += o.CompleteMS
}

func NewMetricSet() *MetricSet {
	return &MetricSet{
		Reasons: make(map[string]int),
		HTTP:    HTTPDiagnostics{FailureClassificationVersion: 1, FailureSubtypes: &FailureSubtypes{}},
	}
}
func (m *MetricSet) Record(latency time.Duration, success, cancelled bool, reason string) {
	if cancelled {
		m.Cancelled++
		return
	}
	m.Total++
	if success {
		m.Success++
	} else {
		m.Failures++
		m.Reasons[reason]++
	}
	m.durations = append(m.durations, latency)
	m.totalDuration += latency
}

func (m *MetricSet) RecordHTTPOutcome(statusCode int, reason string, assertionFailure, tlsFailure bool, subtype string) {
	m.HTTP.Record(statusCode, reason, assertionFailure, tlsFailure, subtype)
}
func (m *MetricSet) Snapshot() MetricSet {
	v := *m
	v.P95IID95Approximation = false
	v.P95IID95Exact = false
	v.P99IID95LowerMS = 0
	v.P99IID95UpperMS = 0
	v.P99IID95Exact = false
	v.Reasons = make(map[string]int, len(m.Reasons))
	for k, n := range m.Reasons {
		v.Reasons[k] = n
	}
	v.HTTP.StatusCodes = make(map[int]int, len(m.HTTP.StatusCodes))
	for code, count := range m.HTTP.StatusCodes {
		v.HTTP.StatusCodes[code] = count
	}
	subtypes := FailureSubtypes{}
	if m.HTTP.FailureSubtypes != nil {
		subtypes = *m.HTTP.FailureSubtypes
	}
	v.HTTP.FailureSubtypes = &subtypes
	if len(m.durations) == 0 {
		v.durations = nil
		return v
	}
	d := append([]time.Duration(nil), m.durations...)
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	v.P50MS = roundMS(percentile(d, 0.50))
	v.MeanMS = roundMS(m.totalDuration / time.Duration(len(m.durations)))
	v.P95MS = roundMS(percentile(d, 0.95))
	if low, high, err := statistics.PercentileRankInterval95(len(d), 0.95); err == nil {
		v.P95IID95LowerMS = roundMS(d[low-1])
		v.P95IID95UpperMS = roundMS(d[high-1])
		v.P95IID95Exact = true
	}
	v.P99MS = roundMS(percentile(d, 0.99))
	if low, high, err := statistics.PercentileRankInterval95(len(d), 0.99); err == nil {
		v.P99IID95LowerMS = roundMS(d[low-1])
		v.P99IID95UpperMS = roundMS(d[high-1])
		v.P99IID95Exact = true
	}
	v.durations = nil
	return v
}
func percentile(values []time.Duration, p float64) time.Duration {
	n := len(values)
	if n == 0 {
		return 0
	}
	// nearest-rank percentile, using ceil(p*n)-1 without floating point edge handling.
	idx := int(float64(n) * p)
	if float64(idx) == float64(n)*p {
		idx--
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return values[idx]
}
func roundMS(d time.Duration) float64 { return float64(d.Microseconds()) / 1000.0 }

type RunConfig struct {
	WorkloadRevision    string `json:"workload_revision,omitempty"`
	ApplicationRevision string `json:"application_revision,omitempty"`
	WorkloadFingerprint string `json:"workload_fingerprint,omitempty"`
	Environment         string `json:"environment,omitempty"`
	ProfileMixBasis     string `json:"profile_mix_basis,omitempty"`
	ProfileMixReference string `json:"profile_mix_reference,omitempty"`
	// ProfileMixReferenceCounts are optional user-provided counts per
	// workflow (schema v40). They are a reference assumption, not evidence.
	ProfileMixReferenceCounts []ProfileMixCount `json:"profile_mix_reference_counts,omitempty"`
	ProfileSelection          string            `json:"profile_selection,omitempty"`
	ProfileSessionScopes      []string          `json:"profile_session_scopes,omitempty"`
	Users                     int               `json:"users"`
	Duration                  string            `json:"duration"`
	RampUp                    string            `json:"ramp_up,omitempty"`
	ThinkTime                 string            `json:"think_time,omitempty"`
	ThinkTimeRange            *ThinkTimeRange   `json:"think_time_range,omitempty"`
	ThinkTimeSamples          []string          `json:"think_time_samples,omitempty"`
	WorkloadSeed              uint64            `json:"workload_seed,omitempty"`
	RequestTimeout            string            `json:"request_timeout"`
	ConnectionPolicy          string            `json:"connection_policy,omitempty"`
	MaxConnectionsPerHost     int               `json:"max_connections_per_host,omitempty"`
	MaxRPS                    int               `json:"max_rps"`
	P95LimitMS                float64           `json:"p95_limit_ms"`
	JourneyP95LimitMS         float64           `json:"journey_p95_limit_ms,omitempty"`
	MaxErrorRate              float64           `json:"max_error_rate"`
	Mode                      string            `json:"mode"`
	ArrivalRate               int               `json:"arrival_rate,omitempty"`
	SeparateSessions          bool              `json:"separate_sessions"`
	MinSamplesPerStep         int               `json:"min_samples_per_step"`
	Profiles                  []ProfileConfig   `json:"profiles,omitempty"`
	WindowDuration            string            `json:"window_duration,omitempty"`
}

// JourneyLatencyLimitMS returns the p95 limit applied to completed-journey
// latency. An absent journey_p95_limit_ms keeps the historical behavior of
// comparing completed journeys with p95_limit_ms.
func (c RunConfig) JourneyLatencyLimitMS() float64 {
	if c.JourneyP95LimitMS > 0 {
		return c.JourneyP95LimitMS
	}
	return c.P95LimitMS
}

// ConfiguresThinkTime reports whether the recorded workload declares any
// nonzero pause between steps, globally or for a workflow profile.
func (c RunConfig) ConfiguresThinkTime() bool {
	positive := func(value string) bool {
		d, err := time.ParseDuration(value)
		return err == nil && d > 0
	}
	if positive(c.ThinkTime) || c.ThinkTimeRange != nil && positive(c.ThinkTimeRange.Max) {
		return true
	}
	for _, sample := range c.ThinkTimeSamples {
		if positive(sample) {
			return true
		}
	}
	for _, profile := range c.Profiles {
		if positive(profile.ThinkTime) || profile.ThinkTimeRange != nil && positive(profile.ThinkTimeRange.Max) {
			return true
		}
		for _, sample := range profile.ThinkTimeSamples {
			if positive(sample) {
				return true
			}
		}
	}
	return false
}

// JourneyLimitIncludesThinkTimeWarning is emitted when completed journeys
// with configured think time are judged against the request p95 limit.
const JourneyLimitIncludesThinkTimeWarning = "Completed-journey latency includes configured think time but is judged against the HTTP request p95_limit_ms; set journey_p95_limit_ms to declare a separate journey objective."

// ProfileConfig records the intended workflow mix used for a run.
type ProfileConfig struct {
	Name             string          `json:"name"`
	Weight           int             `json:"weight"`
	ThinkTime        string          `json:"think_time"`
	ThinkTimeRange   *ThinkTimeRange `json:"think_time_range,omitempty"`
	ThinkTimeSamples []string        `json:"think_time_samples,omitempty"`
	// Writes and DataVariability are recorded from schema v40.
	Writes          bool   `json:"writes,omitempty"`
	DataVariability string `json:"data_variability,omitempty"`
}

type ThinkTimeRange struct {
	Min string `json:"min"`
	Max string `json:"max"`
}
type StepResult struct {
	Profile   string    `json:"profile,omitempty"`
	Name      string    `json:"name"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Cleanup   bool      `json:"cleanup,omitempty"`
	Metrics   MetricSet `json:"metrics"`
	HTTPTrace HTTPTrace `json:"http_trace"`
}

// ProfileResult records completed and interrupted journeys by workflow. Its
// actual share is based on starts, because failures and cancellation can alter
// the share of completed journeys. Schema v26 selects profiles at each
// journey start, so actors can appear in more than one profile's count.
type ProfileResult struct {
	Name                  string    `json:"name"`
	Weight                int       `json:"weight"`
	AssignedVUs           int       `json:"assigned_vus,omitempty"`
	SelectedStarts        int       `json:"profile_selected_starts,omitempty"`
	ActorsObserved        int       `json:"actors_observed,omitempty"`
	Journeys              MetricSet `json:"journeys"`
	ObservedThinkTimeMS   float64   `json:"observed_think_time_ms,omitempty"`
	ThinkTimeObservations int       `json:"think_time_observations,omitempty"`
}
type WindowResult struct {
	LatencyTail *WindowLatencyTail `json:"latency_tail,omitempty"`

	StartSeconds float64        `json:"start_seconds"`
	EndSeconds   float64        `json:"end_seconds"`
	Metrics      MetricSet      `json:"metrics"`
	Journeys     MetricSet      `json:"journeys"`
	Steps        []WindowMetric `json:"steps,omitempty"`
	Profiles     []WindowMetric `json:"profiles,omitempty"`
}

// WindowMetric retains an independent named-step or workflow ledger inside
// one observation window. Names are already part of the sanitized run config.
type WindowMetric struct {
	Name    string    `json:"name"`
	Metrics MetricSet `json:"metrics"`
}
type Result struct {
	SchemaVersion                    int                          `json:"schema_version"`
	StatisticalMethods               StatisticalMethods           `json:"statistical_methods,omitzero"`
	Name                             string                       `json:"name"`
	Target                           string                       `json:"target"`
	StartedAt                        string                       `json:"started_at"`
	ElapsedSeconds                   float64                      `json:"elapsed_seconds"`
	ObservationSeconds               float64                      `json:"observation_seconds,omitempty"`
	Config                           RunConfig                    `json:"config"`
	Metrics                          MetricSet                    `json:"metrics"`
	Journeys                         MetricSet                    `json:"journeys"`
	Steps                            []StepResult                 `json:"steps"`
	Profiles                         []ProfileResult              `json:"profiles,omitempty"`
	ProfileMix                       *ProfileMixEvidence          `json:"profile_mix,omitempty"`
	Windows                          []WindowResult               `json:"windows,omitempty"`
	Outcome                          string                       `json:"outcome"`
	ErrorsRate                       float64                      `json:"error_rate"`
	Note                             string                       `json:"note"`
	IterationsStarted                int64                        `json:"iterations_started"`
	IterationsCompleted              int64                        `json:"iterations_completed"`
	ArrivalsScheduled                int64                        `json:"arrivals_scheduled"`
	ArrivalsAdmitted                 *int64                       `json:"arrivals_admitted,omitempty"`
	ArrivalsDropped                  int64                        `json:"arrivals_dropped"`
	ArrivalsDroppedLate              int64                        `json:"arrivals_dropped_late,omitempty"`
	ArrivalsDroppedBusy              int64                        `json:"arrivals_dropped_busy,omitempty"`
	ArrivalsCancelledBeforeAdmission *int64                       `json:"arrivals_cancelled_before_admission,omitempty"`
	SchedulerLagSamples              int64                        `json:"scheduler_lag_samples,omitempty"`
	SchedulerLagP50MS                float64                      `json:"scheduler_lag_p50_ms,omitempty"`
	SchedulerLagP95MS                float64                      `json:"scheduler_lag_p95_ms,omitempty"`
	SchedulerLagMaxMS                float64                      `json:"scheduler_lag_max_ms,omitempty"`
	SchedulerLagMethod               string                       `json:"scheduler_lag_method,omitempty"`
	AverageInFlight                  float64                      `json:"average_in_flight_requests,omitempty"`
	LittleLawEstimate                float64                      `json:"little_law_in_flight_estimate,omitempty"`
	ObservedThinkTimeMS              float64                      `json:"observed_think_time_ms,omitempty"`
	ThinkTimeObservations            int                          `json:"think_time_observations,omitempty"`
	Warnings                         []string                     `json:"warnings,omitempty"`
	GeneratorIdentity                GeneratorIdentity            `json:"generator_identity,omitzero"`
	Generator                        *generatorhealth.Summary     `json:"generator,omitempty"`
	ApplicationMetrics               *appmetrics.Timeline         `json:"application_metrics,omitempty"`
	Calibration                      *CalibrationEvidence         `json:"calibration,omitempty"`
	ScenarioCalibration              *calibration.ScenarioRecord  `json:"workload_self_calibration,omitempty"`
	ReferenceEvidence                *ControlledReferenceEvidence `json:"controlled_reference_evidence,omitempty"`
	NetworkBaseline                  *NetworkBaseline             `json:"network_baseline,omitempty"`
	Envelope                         *Envelope                    `json:"load_envelope,omitempty"`
	Quality                          *Quality                     `json:"data_quality,omitempty"`
	Signals                          []Signal                     `json:"diagnostic_signals,omitempty"`
}

// HasValidGeneratorIdentity validates path-free provenance introduced in v31.
// Historical schemas must not be assigned identity retroactively.
func HasValidGeneratorIdentity(r Result) bool {
	i := r.GeneratorIdentity
	if r.SchemaVersion < 31 {
		return i == (GeneratorIdentity{})
	}
	if !safeIdentityPart(i.OS) || !safeIdentityPart(i.Architecture) || !safeIdentityPart(i.GoVersion) {
		return false
	}
	switch i.RunnerIdentityMethod {
	case "git_commit":
		return len(i.RunnerIdentity) == 40 && isHex(i.RunnerIdentity)
	case "executable_sha256":
		return len(i.RunnerIdentity) == 64 && isHex(i.RunnerIdentity)
	case "module_version":
		return safeIdentityPart(i.RunnerIdentity) && i.RunnerIdentity != "(devel)"
	case "unavailable":
		return i.RunnerIdentity == ""
	default:
		return false
	}
}

func safeIdentityPart(value string) bool {
	if value == "" || len(value) > 120 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._@+-", r)) {
			return false
		}
	}
	return true
}

func isHex(value string) bool {
	for _, r := range value {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// HasValidStatisticalMethods validates versioned method metadata across all
// metric sets. Historical reports keep their original implicit method rules.
func HasValidStatisticalMethods(r Result) bool {
	if r.SchemaVersion < 30 {
		if r.StatisticalMethods != (StatisticalMethods{}) {
			return false
		}
	} else {
		want := StatisticalMethodsV30()
		if r.SchemaVersion >= 32 {
			want = CurrentStatisticalMethods()
		}
		if r.StatisticalMethods != want {
			return false
		}
	}
	validMetric := func(metrics MetricSet) bool {
		validP95 := true
		if r.SchemaVersion < 32 && (metrics.P99IID95Exact || metrics.P99IID95LowerMS != 0 || metrics.P99IID95UpperMS != 0) {
			return false
		}
		if r.SchemaVersion < 30 {
			validP95 = !metrics.P95IID95Exact && (metrics.P95IID95Approximation || metrics.P95IID95LowerMS == 0 && metrics.P95IID95UpperMS == 0)
		} else if metrics.P95IID95Exact {
			validP95 = !metrics.P95IID95Approximation && metrics.P95IID95LowerMS <= metrics.P95MS && metrics.P95MS <= metrics.P95IID95UpperMS
		} else {
			validP95 = !metrics.P95IID95Approximation && metrics.P95IID95LowerMS == 0 && metrics.P95IID95UpperMS == 0
		}
		if r.SchemaVersion < 32 {
			return validP95 && !metrics.P99IID95Exact && metrics.P99IID95LowerMS == 0 && metrics.P99IID95UpperMS == 0
		}
		minimum, err := statistics.MinimumSamplesForPercentileRankInterval95(0.99)
		if err != nil {
			return false
		}
		if metrics.Total < minimum || metrics.Total > statistics.MaxExactPercentileRankIntervalSamples {
			return validP95 && !metrics.P99IID95Exact && metrics.P99IID95LowerMS == 0 && metrics.P99IID95UpperMS == 0
		}
		return validP95 && metrics.P99IID95Exact && metrics.P99IID95LowerMS <= metrics.P99MS && metrics.P99MS <= metrics.P99IID95UpperMS
	}
	if !validMetric(r.Metrics) || !validMetric(r.Journeys) {
		return false
	}
	for _, step := range r.Steps {
		if !validMetric(step.Metrics) {
			return false
		}
	}
	for _, profile := range r.Profiles {
		if !validMetric(profile.Journeys) {
			return false
		}
	}
	for _, window := range r.Windows {
		if !validMetric(window.Metrics) || !validMetric(window.Journeys) {
			return false
		}
		for _, step := range window.Steps {
			if !validMetric(step.Metrics) {
				return false
			}
		}
		for _, profile := range window.Profiles {
			if !validMetric(profile.Metrics) {
				return false
			}
		}
	}
	return true
}

// CalibrationEvidence associates a run with sanitized local reference evidence.
// It carries no target URL, credential, route or response body values.
type CalibrationEvidence struct {
	Record   calibration.Record   `json:"record"`
	Coverage calibration.Coverage `json:"coverage"`
}

// ControlledReferenceEvidence records independent server counters collected
// by the calibrator for its own child-process loopback soak. It is not endpoint
// attestation for ordinary run commands or external applications.
type ControlledReferenceEvidence struct {
	Kind               string `json:"kind"`
	FixtureFingerprint string `json:"fixture_fingerprint"`
	ServerReceived     int64  `json:"server_received"`
	ServerCompleted    int64  `json:"server_completed"`
	ServerSuccess      int64  `json:"server_success"`
	ServerFailures     int64  `json:"server_failures"`
	ServerCancelled    int64  `json:"server_cancelled"`
	ServerRejected     int64  `json:"server_rejected"`
}

const maxReportBytes = 16 << 20

// WindowSeconds returns the configured workload window when the report records
// it, falling back to wall-clock elapsed time for older report schemas.
func (r Result) WindowSeconds() float64 {
	if r.ObservationSeconds > 0 {
		return r.ObservationSeconds
	}
	return r.ElapsedSeconds
}

func WriteJSON(path string, r Result) error { return WriteAnyJSON(path, r) }

// WriteJSONBytes writes an already serialized JSON artifact without changing
// its bytes. It uses the same size limit and atomic replacement as WriteAnyJSON.
func WriteJSONBytes(path string, data []byte) error {
	if len(data) > maxReportBytes {
		return errReportTooLarge
	}
	if !json.Valid(data) {
		return errors.New("report is not valid JSON")
	}
	return writeReportBytes(path, data)
}

// WriteJSONBytesExclusive writes a new JSON artifact without replacing an
// existing destination. It is used for immutable archive entries.
func WriteJSONBytesExclusive(path string, data []byte) error {
	if len(data) > maxReportBytes {
		return errReportTooLarge
	}
	if !json.Valid(data) {
		return errors.New("report is not valid JSON")
	}
	return writeReportBytesExclusive(path, data)
}

// WriteAnyJSON safely writes redacted report values to a restricted local file.
func WriteAnyJSON(path string, r any) error {
	if err := checkReportShape(r); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal report: %w", err)
	}
	if len(data)+1 > maxReportBytes {
		return errReportTooLarge
	}
	data = append(data, '\n')
	return writeReportBytes(path, data)
}

func writeReportBytes(path string, data []byte) error {
	return writeReportTemp(path, data, false)
}

func writeReportBytesExclusive(path string, data []byte) error {
	return writeReportTemp(path, data, true)
}

func writeReportTemp(path string, data []byte, exclusive bool) error {
	d := filepath.Dir(path)
	if err := os.MkdirAll(d, 0700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}
	temp, err := os.CreateTemp(d, ".damocline-report-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary report: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return fmt.Errorf("restrict temporary report permissions: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write temporary report: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("sync temporary report: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary report: %w", err)
	}
	if exclusive {
		err = linkReportFile(tempPath, path)
	} else {
		err = replaceReportFile(tempPath, path)
	}
	if err != nil {
		return fmt.Errorf("replace report: %w", err)
	}
	return nil
}
