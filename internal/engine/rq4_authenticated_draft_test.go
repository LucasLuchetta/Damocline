package engine

import (
	"context"
	"encoding/json"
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

// rq4DraftOracle owns authentication and persisted state independently of the
// engine. The synthetic account, session and token must agree on every request.
type rq4DraftOracle struct {
	mu       sync.Mutex
	next     int
	owners   map[string]string
	readIDs  map[string]bool
	writes   map[string]int
	reads    map[string]int
	rejected int
}

func newRQ4DraftOracle() *rq4DraftOracle {
	return &rq4DraftOracle{owners: map[string]string{}, readIDs: map[string]bool{}, writes: map[string]int{}, reads: map[string]int{}}
}

func (o *rq4DraftOracle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	reject := func(status int) {
		o.rejected++
		w.WriteHeader(status)
	}
	actor := r.Header.Get("X-RQ4-Actor")
	cookie, err := r.Cookie("sid")
	if (actor != "alpha" && actor != "beta") || err != nil ||
		cookie.Value != "session-"+actor || r.Header.Get("Authorization") != "Bearer token-"+actor {
		reject(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/drafts":
		o.next++
		id := fmt.Sprintf("draft-%d", o.next)
		o.owners[id] = actor
		o.writes[actor]++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/drafts/"):
		id := strings.TrimPrefix(r.URL.Path, "/drafts/")
		if o.owners[id] != actor || o.readIDs[id] {
			reject(http.StatusForbidden)
			return
		}
		o.readIDs[id] = true
		o.reads[actor]++
		_ = json.NewEncoder(w).Encode(map[string]string{"state": "owned"})
	default:
		reject(http.StatusNotFound)
	}
}

func TestRQ4DraftOracleRejectsCrossIdentity(t *testing.T) {
	o := newRQ4DraftOracle()
	send := func(method, path, actor, session, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("X-RQ4-Actor", actor)
		r.Header.Set("Authorization", "Bearer "+token)
		r.AddCookie(&http.Cookie{Name: "sid", Value: session})
		w := httptest.NewRecorder()
		o.ServeHTTP(w, r)
		return w
	}
	created := send(http.MethodPost, "/drafts", "alpha", "session-alpha", "token-alpha")
	var draft map[string]string
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &draft) != nil || draft["id"] == "" {
		t.Fatal("oracle did not create a synthetic draft")
	}
	path := "/drafts/" + draft["id"]
	if got := send(http.MethodGet, path, "beta", "session-beta", "token-beta"); got.Code != http.StatusForbidden {
		t.Fatal("oracle accepted a different owner")
	}
	if got := send(http.MethodGet, path, "alpha", "session-beta", "token-alpha"); got.Code != http.StatusUnauthorized {
		t.Fatal("oracle accepted another actor's session")
	}
	if got := send(http.MethodGet, path, "alpha", "session-alpha", "token-beta"); got.Code != http.StatusUnauthorized {
		t.Fatal("oracle accepted another actor's token")
	}
	if got := send(http.MethodGet, path, "alpha", "session-alpha", "token-alpha"); got.Code != http.StatusOK {
		t.Fatal("oracle rejected the correct owner")
	}
}

func TestRQ4AuthenticatedDraftLedger(t *testing.T) {
	o := newRQ4DraftOracle()
	server := httptest.NewServer(o)
	defer server.Close()
	t.Setenv("DAMO_RQ4_SESSION_1", "sid=session-alpha")
	t.Setenv("DAMO_RQ4_SESSION_2", "sid=session-beta")
	csv := filepath.Join(t.TempDir(), "actors.csv")
	if err := os.WriteFile(csv, []byte("actor,token\nalpha,token-alpha\nbeta,token-beta\n"), 0600); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"X-RQ4-Actor": "${data.actor}", "Authorization": "Bearer ${data.token}"}
	s := config.Scenario{
		Name: "RQ4 synthetic authenticated drafts", BaseURL: server.URL,
		Users: 2, Duration: "2s", MaxRPS: 30, Timeout: "1s", P95LimitMS: 2000,
		MaxErrorRate: 0, MinSamplesPerStep: 1, PerVUCookieEnvPrefix: "DAMO_RQ4_SESSION_",
		Data:  &config.DataSource{File: csv, Mode: config.DataModeUniquePerVU},
		Steps: []config.Step{
			{Name: "create", Method: http.MethodPost, Path: "/drafts", Headers: headers, ExpectedStatus: []int{201}, Extract: map[string]config.Extract{"draft_id": {JSONPointer: "/id"}}},
			{Name: "read", Method: http.MethodGet, Path: "/drafts/{{draft_id}}", Headers: headers, ExpectedStatus: []int{200}, JSONAssertions: map[string]string{"/state": "owned"}},
		},
	}
	v, err := config.Parse(s, config.Options{Authorized: true, AllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	result := Run(context.Background(), v)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.rejected != 0 || result.Metrics.Failures != 0 || len(result.Steps) != 2 {
		t.Fatalf("authenticated journey rejected: server_rejections=%d failures=%d steps=%d", o.rejected, result.Metrics.Failures, len(result.Steps))
	}
	for _, actor := range []string{"alpha", "beta"} {
		if o.reads[actor] < 1 || o.reads[actor] > o.writes[actor] || o.writes[actor]-o.reads[actor] > 1 {
			t.Fatalf("actor draft ledger did not reconcile: writes=%d reads=%d", o.writes[actor], o.reads[actor])
		}
	}
	counts := []int{o.writes["alpha"] + o.writes["beta"], o.reads["alpha"] + o.reads["beta"]}
	for i, step := range result.Steps {
		m := step.Metrics
		// A cancelled in-flight request may or may not reach the server.
		// Completed successes must all appear, and no unaccounted requests may.
		if counts[i] < m.Success || counts[i] > m.Success+m.Cancelled {
			t.Fatalf("step %s differs from independent ledger: server=%d success=%d cancelled=%d", step.Name, counts[i], m.Success, m.Cancelled)
		}
	}
	if result.Journeys.Success != result.Steps[1].Metrics.Success {
		t.Fatal("successful journeys differ from successful final reads")
	}
}
