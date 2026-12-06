package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/config"
)

// Each synthetic test attempt carries an independent opaque identifier. The
// reference handler records receipt before deciding the response. No timing
// inference from aggregate request counts is used to attribute delivery.
func TestIndependentRequestIdentityAcrossResponsePhases(t *testing.T) {
	type serverEvent struct {
		received int
		status   int
		partial  bool
	}
	var mu sync.Mutex
	ledger := map[string]serverEvent{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Lab-Request-ID")
		mu.Lock()
		event := ledger[id]
		event.received++
		switch id {
		case "read-ok":
			event.status = http.StatusOK
		case "read-busy":
			event.status = http.StatusServiceUnavailable
		case "partial-header":
			event.partial = true
		}
		ledger[id] = event
		mu.Unlock()
		if event.partial {
			conn, buffered, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			// First byte exists, but the final response headers never do.
			if _, err := fmt.Fprint(buffered, "HTTP/1.1 200 OK\r\nContent-Length: "); err != nil {
				t.Error(err)
				return
			}
			if err := buffered.Flush(); err != nil {
				t.Error(err)
			}
			return
		}
		if event.status == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(event.status)
		_, _ = w.Write([]byte("fixture"))
	}))
	defer server.Close()

	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	for _, tc := range []struct {
		id         string
		status     int
		firstByte  int
		body       int
		incomplete int
		received   int
		success    bool
	}{
		{id: "read-ok", status: 200, firstByte: 1, body: 1, received: 1, success: true},
		{id: "read-busy", status: 503, firstByte: 1, body: 1, received: 1},
		{id: "partial-header", firstByte: 1, incomplete: 1, received: 1},
		{id: "before-transport"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			v := scenario(t, server.URL, []config.Step{{Name: "work", Path: "/", Headers: map[string]string{"X-Lab-Request-ID": tc.id}}})
			client := &http.Client{Transport: transport}
			if tc.id == "before-transport" {
				client.Transport = partialHeaderTransport{}
			}
			var inFlight atomic.Int64
			got, _ := execute(context.Background(), client, v.Base, 5*time.Second, v.Profiles[0].Steps[0], nil, &inFlight)
			mu.Lock()
			event := ledger[tc.id]
			mu.Unlock()
			tr := got.trace
			if event.received != tc.received || event.status != tc.status || event.partial != (tc.incomplete == 1) ||
				got.statusCode != tc.status || got.success != tc.success || tr.RequestAttemptCount != 1 ||
				tr.CompleteCount != 1 || tr.FirstByteCount != tc.firstByte || tr.BodyCount != tc.body ||
				tr.BodyIncompleteCount != tc.incomplete || inFlight.Load() != 0 {
				t.Fatalf("individual request evidence disagrees: server=%+v client=%+v trace=%+v", event, got, tr)
			}
			if !tc.success && got.reason == "" {
				t.Fatal("failed request lost its failure reason")
			}
		})
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ledger) != 3 {
		t.Fatalf("expected only three received request identities, got %d", len(ledger))
	}
}
