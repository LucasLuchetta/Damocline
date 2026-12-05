package externalcompare

import (
	"fmt"
	"testing"
)

func TestInvalidK6MetricsRejected(t *testing.T) {
	for _, tc := range []struct {
		name string
		js   string
	}{
		{"negative count", `{"http_reqs":{"count":-1}}`},
		{"fractional count", `{"http_reqs":{"count":1.5}}`},
		{"negative throughput", `{"http_reqs":{"count":1,"rate":-1}}`},
		{"negative error rate", `{"http_reqs":{"count":1},"http_req_failed":{"rate":-0.1}}`},
		{"excessive error rate", `{"http_reqs":{"count":1},"http_req_failed":{"value":1.1}}`},
		{"negative p95", `{"http_reqs":{"count":1},"http_req_duration":{"p(95)":-2}}`},
		{"fractional VUs", `{"http_reqs":{"count":1},"vus_max":{"max":10.5}}`},
		{"negative VUs", `{"http_reqs":{"count":1},"vus_max":{"value":-1}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseK6Summary([]byte(fmt.Sprintf(`{"metrics":%s}`, tc.js))); err == nil {
				t.Fatal("invalid k6 metric was accepted")
			}
		})
	}
	if _, err := ParseK6Summary([]byte(`{"metrics":{"http_reqs":{"count":1}},"state":{"testRunDurationMs":-100}}`)); err == nil {
		t.Fatal("negative duration was accepted")
	}
}

func TestDifferentOfferedLoadCannotContradictApproval(t *testing.T) {
	s := summary(t, `{"metrics":{"http_reqs":{"count":1000,"rate":10},"http_req_failed":{"value":0.9},"http_req_duration":{"p(95)":900},"vus_max":{"max":20}}}`)
	r := Compare(run(1000, 200, 0, "PASS"), s, DefaultOptions())
	if r.Overall != NotComparable || r.K6WouldPass != nil {
		t.Fatalf("different offered load must not produce a pass/fail verdict: %s", Markdown(r))
	}
	for _, check := range r.Checks {
		if check.Classification == RedFlag {
			t.Fatalf("different offered load must not contradict the tested level: %+v", check)
		}
	}
}
