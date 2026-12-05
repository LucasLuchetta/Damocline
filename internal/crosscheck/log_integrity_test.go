package crosscheck

import (
	"fmt"
	"strings"
	"testing"
)

func TestRejectInvalidHTTPStatusInServerLog(t *testing.T) {
	for _, status := range []string{"200.5", "99", "600", "999", "1e100", "\"600\""} {
		line := fmt.Sprintf(`{"time":"2026-01-02T10:00:01Z","method":"GET","uri":"/","status":%s}`, status)
		p, err := ParseLog(strings.NewReader(line), FormatJSON)
		if err != nil || p.Unparsed != 1 || len(p.Entries) != 0 {
			t.Fatalf("invalid status accepted: %s: %+v, %v", status, p, err)
		}
	}
	p, err := ParseLog(strings.NewReader(nginxLines(runStart, 1, 600, "/", 0.01)), FormatNginx)
	if err != nil || p.Unparsed != 1 || len(p.Entries) != 0 {
		t.Fatalf("invalid combined status accepted: %+v, %v", p, err)
	}
}

func TestNonfiniteLogDurationsAreMissingEvidence(t *testing.T) {
	for _, fields := range []string{`"duration_ms":"+Inf"`, `"duration_ms":"NaN"`, `"request_time":1e308`, `"duration_ms":-1`} {
		line := fmt.Sprintf(`{"time":"2026-01-02T10:00:01Z","method":"GET","uri":"/","status":200,%s}`, fields)
		p, err := ParseLog(strings.NewReader(line), FormatJSON)
		if err != nil || len(p.Entries) != 1 || p.Entries[0].DurationMS != -1 {
			t.Fatalf("invalid duration became evidence: %s: %+v, %v", fields, p, err)
		}
	}
	for _, duration := range []string{"+Inf", "NaN", "1e308"} {
		log := strings.ReplaceAll(nginxLines(runStart, 1, 200, "/", 0.01), " 0.010\n", " "+duration+"\n")
		p, err := ParseLog(strings.NewReader(log), FormatNginx)
		if err != nil || len(p.Entries) != 1 || p.Entries[0].DurationMS != -1 {
			t.Fatalf("invalid nginx duration became evidence: %s: %+v, %v", duration, p, err)
		}
	}
}

func TestPartialDurationLedgerCannotValidateP95(t *testing.T) {
	log := nginxLines(runStart, 9, 200, "/", 0.01) +
		strings.ReplaceAll(nginxLines(runStart, 1, 200, "/", 0.01), " 0.010\n", "\n")
	p, err := ParseLog(strings.NewReader(log), FormatNginx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Compare(runReport(10, 0, 25), p, FormatNginx, DefaultOptions())
	if err != nil || r.Overall != Match || find(t, r, "p95_ms").Verdict != NotAssessable {
		t.Fatalf("counts may reconcile but incomplete latency cannot: %v\n%s", err, Markdown(r))
	}
}
