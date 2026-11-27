package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/contracts"
)

type localFixture struct {
	base, gateway, provider      string
	consents, uncached, statuses atomic.Int64
}

func (f *localFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/api/catalog":
		_ = json.NewEncoder(w).Encode(contracts.Catalog{Services: []contracts.Service{{Id: "retirement", Simulation: true}, {Id: "health", Simulation: true}}, Bundles: []contracts.Bundle{{Id: "test", ServiceIds: []string{"retirement", "health"}}}})
	case "/auth/login":
		http.SetCookie(w, &http.Cookie{Name: "flow", Value: "private-flow", Path: "/"})
		http.Redirect(w, r, f.gateway+"/auth/start?transaction=private-transaction", 302)
	case "/auth/start":
		http.Redirect(w, r, f.provider+"/authorize?state=private-state", 303)
	case "/authorize":
		if r.URL.Query().Get("person_id") == "person-a" {
			http.Redirect(w, r, f.base+"/auth/complete?code=private-code&state=private-state", 302)
		} else {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("synthetic person selection"))
		}
	case "/auth/complete":
		if _, err := r.Cookie("flow"); err != nil {
			w.WriteHeader(400)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "cax_session", Value: "private-session", Path: "/"})
		http.Redirect(w, r, f.base+"/my-services", 303)
	case "/my-services":
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("portal"))
	case "/api/session":
		_, err := r.Cookie("cax_session")
		_ = json.NewEncoder(w).Encode(contracts.Session{Authenticated: err == nil, CsrfToken: strings.Repeat("x", 52), ExpiresAt: time.Now().Add(time.Hour)})
	case "/api/consents":
		if r.Header.Get("X-CSRF-Token") != strings.Repeat("x", 52) {
			w.WriteHeader(403)
			return
		}
		var input contracts.ConsentInput
		if json.NewDecoder(r.Body).Decode(&input) != nil || input.Purpose != "status" || len(input.ServiceIds) != 2 {
			w.WriteHeader(400)
			return
		}
		f.consents.Add(1)
		_ = json.NewEncoder(w).Encode(contracts.Consent{Id: "private-consent", ServiceIds: input.ServiceIds, Purpose: "status", ExpiresAt: time.Now().Add(time.Hour)})
	case "/api/my-services":
		if _, err := r.Cookie("cax_session"); err != nil {
			w.WriteHeader(401)
			return
		}
		f.statuses.Add(1)
		if r.Header.Get("Cache-Control") == "no-cache" {
			f.uncached.Add(1)
		}
		_ = json.NewEncoder(w).Encode(contracts.Dashboard{Statuses: []contracts.ServiceStatus{{ServiceId: "retirement", State: "action_required", Effect: "assurance_required"}, {ServiceId: "health", State: "pending", Effect: "deny"}}})
	case "/api/logout":
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

type testTransport struct{ handler http.Handler }

func (t testTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, r)
	response := w.Result()
	response.Request = r
	return response, nil
}
func fixtureClient(t *testing.T, f *localFixture) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: testTransport{f}, Jar: jar, CheckRedirect: localRedirect}
}

func TestAuthenticateUsesFixtureFlowCookiesAndExplicitConsent(t *testing.T) {
	f := &localFixture{base: "http://cax.localhost:8080", gateway: "http://gateway.localhost:8081", provider: "http://127.0.0.1:8089"}
	client := fixtureClient(t, f)
	browser, err := authenticate(context.Background(), client, f.base, []string{"retirement", "health"})
	if err != nil {
		t.Fatal(err)
	}
	if browser.csrf != strings.Repeat("x", 52) || f.consents.Load() != 1 {
		t.Fatal("synthetic flow omitted CSRF or service consent")
	}
	sample := dashboard(context.Background(), browser, f.base, true, 2)
	if !sample.Success || sample.StatusCode != 200 || f.uncached.Load() != 1 || sample.States["pending"] != 1 {
		t.Fatal("uncached phase did not exercise authenticated dashboard")
	}
}

func TestOnlyLoopbackOriginsAndRedirectsAreAllowed(t *testing.T) {
	for _, origin := range []string{"http://cax.localhost:8080", "https://127.0.0.1:8443", "http://localhost"} {
		if !localOrigin(origin) {
			t.Fatalf("local origin rejected: %s", origin)
		}
	}
	for _, origin := range []string{"https://public.example", "http://user:secret@localhost", "http://localhost/path", "http://localhost?code=private", "file:///tmp/test", "http://localhost/#fragment"} {
		if localOrigin(origin) {
			t.Fatal("unsafe workload destination admitted")
		}
	}
	r, _ := http.NewRequest("GET", "https://attacker.example/", nil)
	if localRedirect(r, nil) == nil {
		t.Fatal("fixture redirect escaped loopback")
	}
	r, _ = http.NewRequest("GET", "http://cax.localhost/", nil)
	if localRedirect(r, make([]*http.Request, 16)) == nil {
		t.Fatal("redirect loop was not bounded")
	}
}

func TestPercentileUsesNearestRankWithoutMutatingSamples(t *testing.T) {
	values := []float64{5, 1, 4, 2, 3}
	for _, tt := range []struct{ p, want float64 }{{0.5, 3}, {0.95, 5}, {0.99, 5}, {0, 1}, {1, 5}} {
		if got := percentile(values, tt.p); got != tt.want {
			t.Fatalf("p=%v got=%v want=%v", tt.p, got, tt.want)
		}
	}
	if percentile(nil, .95) != 0 || values[0] != 5 {
		t.Fatal("empty samples or source data mishandled")
	}
}

func TestPhaseMaintainsScheduledCountAndSeparatesColdRequests(t *testing.T) {
	f := &localFixture{base: "http://cax.localhost:8080", gateway: "http://gateway.localhost:8081", provider: "http://127.0.0.1:8089"}
	browser, err := authenticate(context.Background(), fixtureClient(t, f), f.base, []string{"retirement", "health"})
	if err != nil {
		t.Fatal(err)
	}
	result := runPhase(context.Background(), []browserSession{browser}, f.base, "uncached", true, 100, 100*time.Millisecond, 2)
	if result.Completed == 0 || result.Successes != result.Completed || result.Scheduled != result.Completed+result.Dropped || len(result.Samples) != result.Completed || f.uncached.Load() != int64(result.Completed) {
		t.Fatal("phase load counts or cold-cache signaling are inconsistent")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result = runPhase(ctx, []browserSession{browser}, f.base, "cancelled", false, 20, time.Second, 2)
	if result.Completed != 0 {
		t.Fatal("cancelled workload issued requests")
	}
}

func TestPhaseRecordsExactScheduleAndActualWindow(t *testing.T) {
	f := &localFixture{base: "http://cax.localhost:8080", gateway: "http://gateway.localhost:8081", provider: "http://127.0.0.1:8089"}
	browser, err := authenticate(context.Background(), fixtureClient(t, f), f.base, []string{"retirement", "health"})
	if err != nil {
		t.Fatal(err)
	}
	p := runPhase(context.Background(), []browserSession{browser}, f.base, "warm", false, 20, 200*time.Millisecond, 2)
	if p.Scheduled != 4 || p.Scheduled != p.Completed+p.Dropped {
		t.Fatalf("incorrect schedule: %+v", p)
	}
	if p.StartedAt.IsZero() || p.EndedAt.Sub(p.StartedAt) < 200*time.Millisecond || p.DrainedAt.Before(p.EndedAt) {
		t.Fatalf("missing actual phase bounds: %+v", p)
	}
}

func TestSetupReportsOnlySanitizedFailureStages(t *testing.T) {
	transport := testTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })}
	_, result := setupBrowsers(context.Background(), transport, "http://cax.localhost", []string{"a", "b"}, 2)
	if result.Failures != 2 || result.FailureStages["fixture_selection_http_503"] != 2 {
		t.Fatalf("unexpected setup failure aggregation: %+v", result)
	}
}

func TestBundleSelectionsCoverEveryBundleAndRejectUnknownService(t *testing.T) {
	catalog := contracts.Catalog{Services: []contracts.Service{{Id: "a", Simulation: true}, {Id: "b", Simulation: true}}, Bundles: []contracts.Bundle{{Id: "one", ServiceIds: []string{"a"}}, {Id: "two", ServiceIds: []string{"b"}}}}
	selections, counts, err := bundleSelections(catalog, 4)
	if err != nil || len(selections) != 4 || counts["one"] != 2 || counts["two"] != 2 || selections[0][0] != "a" || selections[1][0] != "b" {
		t.Fatalf("bundle allocation: %v %v %v", selections, counts, err)
	}
	catalog.Bundles[1].ServiceIds = []string{"unknown"}
	if _, _, err := bundleSelections(catalog, 4); err == nil {
		t.Fatal("unknown service accepted")
	}
}

func TestDashboardRecordsResponseBodyBytes(t *testing.T) {
	f := &localFixture{base: "http://cax.localhost:8080", gateway: "http://gateway.localhost:8081", provider: "http://127.0.0.1:8089"}
	browser, err := authenticate(context.Background(), fixtureClient(t, f), f.base, []string{"retirement", "health"})
	if err != nil {
		t.Fatal(err)
	}
	sample := dashboard(context.Background(), browser, f.base, false, 2)
	if !sample.Success || sample.ResponseBodyBytes < 1 {
		t.Fatalf("dashboard body was not measured: %+v", sample)
	}
}

func TestPerformanceMetricsSnapshotRejectsMalformedAndUnexpectedServices(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"services":{"demo-a":{"cache_hits":2,"cache_misses":3,"fetch_executions":2,"agency_http_attempts":1}}}`))
	})
	client := &http.Client{Transport: testTransport{handler}}
	got, err := readPerformanceMetrics(context.Background(), client, "https://cax.localhost:9443", map[string]bool{"demo-a": true})
	if err != nil || got.Services["demo-a"].CacheHits != 2 || got.Services["demo-a"].AgencyHTTPAttempts != 1 {
		t.Fatalf("snapshot: %+v %v", got, err)
	}
	if _, err = readPerformanceMetrics(context.Background(), client, "https://cax.localhost:9443", map[string]bool{"demo-b": true}); err == nil {
		t.Fatal("unexpected service admitted")
	}
	bad := &http.Client{Transport: testTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"services":{"demo-a":{"secret":"private-canary"}}}`))
	})}}
	if _, err = readPerformanceMetrics(context.Background(), bad, "https://cax.localhost:9443", map[string]bool{"demo-a": true}); err == nil {
		t.Fatal("unknown private metric admitted")
	}
	missing := &http.Client{Transport: testTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"services":{"demo-a":{"cache_hits":1}}}`))
	})}}
	if _, err = readPerformanceMetrics(context.Background(), missing, "https://cax.localhost:9443", map[string]bool{"demo-a": true}); err == nil {
		t.Fatal("missing metric counters accepted")
	}
}
