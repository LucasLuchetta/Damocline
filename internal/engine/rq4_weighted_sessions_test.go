package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/LucasLuchetta/Damocline/internal/config"
)

// TestRQ4WeightedRotatingSessions uses exact full cycles of the 3:2:1
// offered journey mix. The server owns a separate rotating session per
// actor and workflow, and counts actual starts and successful confirmations.
func TestRQ4WeightedRotatingSessions(t *testing.T) {
	type session struct {
		generation int
		pending    bool
	}
	var mu sync.Mutex
	sessions := map[string]*session{}
	starts := map[string]int{}
	finished := map[string]int{}
	rejected := 0
	prefixes := map[string]string{}
	weights := map[string]int{"browse": 3, "search": 2, "report": 1}
	names := []string{"browse", "search", "report"}
	var profiles []config.Profile
	for _, name := range names {
		prefix := "DAMO_RQ4_" + strings.ToUpper(name) + "_"
		prefixes[name] = prefix
		for i, actor := range []string{"alpha", "beta"} {
			key := name + "-" + actor
			sessions[key] = &session{}
			t.Setenv(fmt.Sprintf("%s%d", prefix, i+1), "sid="+key+"-0")
		}
		headers := map[string]string{"X-RQ4-Actor": "${data.actor}"}
		profiles = append(profiles, config.Profile{
			Name: name, Weight: weights[name],
			Steps: []config.Step{
				{Name: name + "_start", Path: "/" + name + "/start", Headers: headers},
				{Name: name + "_confirm", Path: "/" + name + "/confirm", Headers: headers},
			},
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reject := func() {
			rejected++
			w.WriteHeader(http.StatusUnauthorized)
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if len(parts) != 2 || r.Method != http.MethodGet {
			reject()
			return
		}
		name := parts[0]
		key := name + "-" + r.Header.Get("X-RQ4-Actor")
		state, ok := sessions[key]
		cookie, err := r.Cookie("sid")
		if !ok || err != nil || cookie.Value != fmt.Sprintf("%s-%d", key, state.generation) {
			reject()
			return
		}
		switch parts[1] {
		case "start":
			if state.pending {
				reject()
				return
			}
			state.pending = true
			state.generation++
			starts[name]++
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: fmt.Sprintf("%s-%d", key, state.generation), Path: "/"})
		case "confirm":
			if !state.pending {
				reject()
				return
			}
			state.pending = false
			finished[name]++
		default:
			reject()
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	csv := filepath.Join(t.TempDir(), "actors.csv")
	if err := os.WriteFile(csv, []byte("actor\nalpha\nbeta\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Twelve scheduled journeys span two complete weight cycles. At six
	// starts/s the fast loopback fixture has ample time for both requests.
	s := config.Scenario{
		Name: "RQ4 weighted session rotation", BaseURL: server.URL,
		Users: 2, Duration: "2s", Mode: "arrival", ArrivalRate: 6,
		MaxRPS: 30, Timeout: "1s", P95LimitMS: 2000,
		MaxErrorRate: 0, MinSamplesPerStep: 1,
		ProfileCookieEnvPrefixes: prefixes,
		Profiles:                 profiles,
		Data:                     &config.DataSource{File: csv, Mode: config.DataModeUniquePerVU},
	}
	v, err := config.Parse(s, config.Options{Authorized: true})
	if err != nil {
		t.Fatal(err)
	}
	out := Run(context.Background(), v)
	mu.Lock()
	defer mu.Unlock()
	if rejected != 0 || out.ArrivalsScheduled != 12 || out.ArrivalsDropped != 0 ||
		out.Metrics.Total != 24 || out.Metrics.Success != 24 || out.Journeys.Success != 12 ||
		len(out.Profiles) != len(names) {
		t.Fatalf("weighted authenticated delivery failed: rejected=%d scheduled=%d dropped=%d requests=%d successful=%d journeys=%d profiles=%d",
			rejected, out.ArrivalsScheduled, out.ArrivalsDropped, out.Metrics.Total, out.Metrics.Success, out.Journeys.Success, len(out.Profiles))
	}
	for _, profile := range out.Profiles {
		want := 2 * weights[profile.Name]
		if want == 0 || starts[profile.Name] != want || finished[profile.Name] != want ||
			profile.SelectedStarts != want || profile.Journeys.Success != want {
			t.Fatalf("workflow %s: expected=%d server_starts=%d server_confirmations=%d client_starts=%d client_successes=%d",
				profile.Name, want, starts[profile.Name], finished[profile.Name], profile.SelectedStarts, profile.Journeys.Success)
		}
	}
	for _, state := range sessions {
		if state.pending {
			t.Fatal("server retained an unfinished authenticated journey")
		}
	}
}
