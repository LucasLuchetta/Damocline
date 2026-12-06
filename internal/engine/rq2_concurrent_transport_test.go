package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/config"
	"github.com/LucasLuchetta/Damocline/internal/report"
)

// TestRQ2ConcurrentTransportOracle exercises the native arrival scheduler,
// workers, collector and HTTP transport together. The expected outcomes come
// from the predeclared sequence and an independent server receipt ledger.
func TestRQ2ConcurrentTransportOracle(t *testing.T) {
	const planned = 12
	t.Setenv("DAMO_RQ2_CONCURRENT_PREFIX", "rq2-concurrent")
	var mu sync.Mutex
	received := make(map[int]string)
	active, peak, invalid := 0, 0, 0
	firstPair := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/work/")
		i := strings.LastIndexByte(id, '-')
		seq := 0
		if i >= 0 {
			seq, _ = strconv.Atoi(id[i+1:])
		}
		mu.Lock()
		if r.Method != http.MethodGet || !strings.HasPrefix(id, "rq2-concurrent-") ||
			seq < 1 || seq > planned || received[seq] != "" {
			invalid++
			mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received[seq] = id
		active++
		if active > peak {
			peak = active
		}
		if len(received) == 2 {
			close(firstPair)
		}
		mu.Unlock()
		defer func() {
			mu.Lock()
			active--
			mu.Unlock()
		}()

		// Rendezvous the first two distinct receipts so concurrency is
		// demonstrated by the server, not inferred from configured VUs.
		if seq <= 2 {
			select {
			case <-firstPair:
			case <-r.Context().Done():
				return
			}
		}

		switch (seq - 1) % 4 {
		case 0:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("busy"))
		case 2:
			w.Header().Set("Content-Length", "64")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
		case 3:
			conn, buffered, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			if _, err := fmt.Fprint(buffered, "HTTP/1.1 200 OK\r\nContent-Length: "); err != nil {
				t.Error(err)
				return
			}
			if err := buffered.Flush(); err != nil {
				t.Error(err)
			}
		}
	}))
	defer server.Close()

	s := config.Scenario{
		Name: "RQ2 concurrent transport oracle", BaseURL: server.URL,
		Mode: "arrival", Users: 6, ArrivalRate: 6, Duration: "2s",
		MaxRPS: 100, Timeout: "2s", P95LimitMS: 2000,
		MinSamplesPerStep: 1, ConnectionPolicy: "new_per_request",
		SyntheticDataPrefixEnv: "DAMO_RQ2_CONCURRENT_PREFIX",
		Steps:                  []config.Step{{Name: "mixed", Path: "/work/{{synthetic_id}}"}},
	}
	v, err := config.Parse(s, config.Options{Authorized: true})
	if err != nil {
		t.Fatal(err)
	}
	out := Run(context.Background(), v)
	// Ensure all independently observed handlers have returned before
	// examining their ledger; no server requests are made after Run.
	server.Close()
	mu.Lock()
	defer mu.Unlock()
	if invalid != 0 || len(received) != planned || peak < 2 || active != 0 {
		t.Fatalf("independent receipt ledger: received=%d peak=%d active=%d invalid=%d", len(received), peak, active, invalid)
	}
	for seq := 1; seq <= planned; seq++ {
		if received[seq] == "" {
			t.Fatalf("missing request identity %d", seq)
		}
	}
	if out.ArrivalsScheduled != planned || out.ArrivalsAdmitted == nil ||
		*out.ArrivalsAdmitted != planned || out.ArrivalsDropped != 0 ||
		out.IterationsStarted != planned || out.IterationsCompleted != planned ||
		out.Journeys.Total != planned || out.Journeys.Success != 3 ||
		out.Journeys.Failures != 9 || out.Journeys.Cancelled != 0 ||
		out.Outcome != "FAIL" || len(out.Steps) != 1 {
		t.Fatalf("native schedule or outcome disagrees with declared oracle: %+v", out)
	}
	m := out.Metrics
	tr := out.Steps[0].HTTPTrace
	if m.Total != planned || m.Success != 3 || m.Failures != 9 || m.Cancelled != 0 ||
		m.HTTP.StatusCodes[200] != 6 || m.HTTP.StatusCodes[503] != 3 ||
		m.Reasons["http_503"] != 3 || m.Reasons["body_read"] != 3 || m.Reasons["transport"] != 3 ||
		m.ResponseBody.CompleteObservations != 6 || m.ResponseBody.IncompleteObservations != 3 ||
		tr.RequestAttemptCount != planned || tr.CompleteCount != planned ||
		tr.FirstByteCount != planned || tr.BodyCount != 6 || tr.BodyIncompleteCount != 6 ||
		tr.TransportRetryCount != 0 {
		t.Fatalf("mixed transport accounting: metrics=%+v trace=%+v", m, tr)
	}
	if out.Quality == nil || out.Quality.State == report.QualityInvalid {
		t.Fatalf("complete independent failure evidence must remain arithmetically valid: %+v", out.Quality)
	}
}
