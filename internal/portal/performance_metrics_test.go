package portal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/transport"
)

func TestFixturePerformanceMetricsCountCacheAndFailedAgencyAttempts(t *testing.T) {
	f := newFixture(t)
	f.s.opts.PerformanceMetrics = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	f.mu.Lock()
	f.statusMode = "outage"
	f.mu.Unlock()
	status(t, f.headers(t, "GET", "/api/my-services", nil, cookie, "", map[string]string{"Cache-Control": "no-cache"}), 200)
	got := f.s.performanceSnapshot()["demo-a"]
	if got.CacheHits != 1 || got.CacheMisses != 2 || got.FetchExecutions != 2 || got.AgencyHTTPAttempts != 2 {
		t.Fatalf("incorrect bounded counters: %+v", got)
	}
	f2 := newFixture(t)
	f2.s.opts.PerformanceMetrics = true
	c, csrf2 := f2.loggedIn(t)
	f2.consent(t, c, csrf2, "demo-a")
	original := f2.s.gateway.Transport
	f2.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v1/assertions" {
			return nil, context.DeadlineExceeded
		}
		return original.RoundTrip(r)
	})
	status(t, f2.call(t, "GET", "/api/my-services", nil, c, ""), 200)
	absent := f2.s.performanceSnapshot()["demo-a"]
	if absent.CacheMisses != 1 || absent.FetchExecutions != 1 || absent.AgencyHTTPAttempts != 0 {
		t.Fatalf("gateway failure counted as agency HTTP: %+v", absent)
	}
}

func TestFixturePerformanceMetricsRequireInternalOperator(t *testing.T) {
	f := newFixture(t)
	path := "/internal/v1/performance-metrics"
	w := httptest.NewRecorder()
	f.s.EventHandler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if w.Code != 404 {
		t.Fatalf("disabled endpoint = %d", w.Code)
	}
	f.s.opts.PerformanceMetrics = true
	w = httptest.NewRecorder()
	f.s.EventHandler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if w.Code != 403 {
		t.Fatalf("unauthenticated endpoint = %d", w.Code)
	}
	w = httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if w.Code != 404 {
		t.Fatalf("public endpoint exposed = %d", w.Code)
	}
	root := t.TempDir()
	must(t, transport.Provision(root))
	cax, err := transport.LoadIdentity(root, "cax")
	must(t, err)
	operator, err := transport.LoadIdentity(root, "operator")
	must(t, err)
	agency, err := transport.LoadIdentity(root, "agency-a")
	must(t, err)
	srv := httptest.NewUnstartedServer(f.s.EventHandler())
	srv.TLS = cax.ServerTLS()
	srv.StartTLS()
	defer srv.Close()
	for _, tc := range []struct {
		name   string
		client *http.Client
		want   int
	}{{"agency", agency.Client("cax"), 403}, {"operator", operator.Client("cax"), 200}} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := tc.client.Get(srv.URL + path + "?subject=private-canary")
			must(t, err)
			defer r.Body.Close()
			if r.StatusCode != tc.want {
				t.Fatalf("status %d", r.StatusCode)
			}
			if tc.want == 200 {
				var data map[string]any
				must(t, json.NewDecoder(r.Body).Decode(&data))
				b, _ := json.Marshal(data)
				if strings.Contains(string(b), "private-canary") || r.Header.Get("Cache-Control") != "no-store" {
					t.Fatal("private input leaked or caching enabled")
				}
			}
		})
	}
}

func TestFixturePerformanceMetricsCountSingleflightExecution(t *testing.T) {
	f := newFixture(t)
	f.s.opts.PerformanceMetrics = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.mu.Lock()
	f.block = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	block, entered := f.block, f.entered
	f.mu.Unlock()
	done := make(chan struct{}, 5)
	for range 5 {
		go func() { f.call(t, "GET", "/api/my-services", nil, cookie, ""); done <- struct{}{} }()
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("no fetch")
	}
	deadline := time.Now().Add(time.Second)
	for f.s.performanceSnapshot()["demo-a"].CacheMisses < 5 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(block)
	for range 5 {
		<-done
	}
	got := f.s.performanceSnapshot()["demo-a"]
	if got.CacheMisses != 5 || got.FetchExecutions != 1 || got.AgencyHTTPAttempts != 1 {
		t.Fatalf("coalesced calls counted incorrectly: %+v", got)
	}
}
