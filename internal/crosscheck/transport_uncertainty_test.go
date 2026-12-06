package crosscheck

import (
	"strings"
	"testing"

	"github.com/LucasLuchetta/Damocline/internal/report"
)

func TestUnresolvedTransportCannotEstablishAggregateMatch(t *testing.T) {
	for _, tc := range []struct {
		name      string
		timeouts  int
		cancelled int
		retries   int
		server    int
		want      string
	}{
		{name: "same count but unknown timeout", timeouts: 1, server: 100, want: NotAssessable},
		{name: "timeout may reach server", timeouts: 1, server: 101, want: NotAssessable},
		{name: "cancelled attempt may reach server", cancelled: 1, server: 101, want: NotAssessable},
		{name: "transparent retry may reach server", retries: 1, server: 101, want: NotAssessable},
		{name: "unexplained surplus", timeouts: 1, server: 110, want: Mismatch},
		{name: "unexplained deficit", timeouts: 1, server: 90, want: Mismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runReport(100, 0, 25)
			step := &run.Steps[0]
			step.Metrics.Total += tc.timeouts
			step.Metrics.Failures += tc.timeouts
			step.Metrics.Cancelled = tc.cancelled
			step.HTTPTrace = report.HTTPTrace{
				RequestAttemptCount: 100 + tc.timeouts + tc.cancelled,
				TransportRetryCount: tc.retries,
			}
			p, err := ParseLog(strings.NewReader(nginxLines(runStart, tc.server, 200, "/", 0.5)), FormatNginx)
			if err != nil {
				t.Fatal(err)
			}
			r, err := Compare(run, p, FormatNginx, DefaultOptions())
			if err != nil || r.Overall != tc.want || find(t, r, "p95_ms").Verdict != NotAssessable {
				t.Fatalf("uncertain transport evidence misclassified: %v\n%s", err, Markdown(r))
			}
		})
	}
}

func TestLab07PartialResponsesStayUnresolved(t *testing.T) {
	for _, tc := range []struct {
		clientOK, client503, timeouts, serverOK, server503 int
	}{
		{24, 6, 57, 37, 21},
		{145, 78, 6, 147, 78},
	} {
		run := runReport(tc.clientOK, tc.client503, 25)
		step := &run.Steps[0]
		step.Metrics.Total += tc.timeouts
		step.Metrics.Failures += tc.timeouts
		step.HTTPTrace.RequestAttemptCount = step.Metrics.Total
		log := nginxLines(runStart, tc.serverOK, 200, "/", 0.5) +
			nginxLines(runStart, tc.server503, 503, "/", 0.5)
		p, err := ParseLog(strings.NewReader(log), FormatNginx)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Compare(run, p, FormatNginx, DefaultOptions())
		if err != nil || r.Overall != NotAssessable ||
			find(t, r, "requests").Verdict != NotAssessable ||
			find(t, r, "p95_ms").Verdict != NotAssessable {
			t.Fatalf("Lab 07 aggregate counts cannot establish a match: %v\n%s", err, Markdown(r))
		}
	}
}
