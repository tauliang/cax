package portal

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/contracts"
)

func TestReplacingBrowserSessionRevokesPreviousGatewayContext(t *testing.T) {
	f := newFixture(t)
	old, _ := f.loggedIn(t)
	w := f.call(t, "GET", "/auth/login", nil, nil, "")
	status(t, w, 302)
	var flow *http.Cookie
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "cax_flow" {
			flow = cookie
		}
	}
	f.mu.Lock()
	state := f.login.State
	f.mu.Unlock()
	w = f.headers(t, "GET", "/auth/complete?code=completion-code-opaque&state="+url.QueryEscape(state), nil, flow, "", map[string]string{"Cookie": flow.Name + "=" + flow.Value + "; " + old.Name + "=" + old.Value})
	status(t, w, 303)
	f.mu.Lock()
	calls := f.gatewayCalls["/internal/v1/logout"]
	f.mu.Unlock()
	if calls != 1 {
		t.Fatal("session replacement left the previous gateway context and launched agency sessions active")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, old, ""), 401)
}

func TestReplacementCannotOrphanContextsWhenOldRevocationFails(t *testing.T) {
	f := newFixture(t)
	old, csrf := f.loggedIn(t)
	w := f.call(t, "GET", "/auth/login", nil, nil, "")
	var flow *http.Cookie
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "cax_flow" {
			flow = cookie
		}
	}
	f.mu.Lock()
	state := f.login.State
	redeems := f.gatewayCalls["/internal/v1/redeem"]
	f.mu.Unlock()
	original := f.s.gateway
	f.s.gateway = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v1/logout" {
			w := httptest.NewRecorder()
			w.WriteHeader(503)
			return w.Result(), nil
		}
		return f.transport(r)
	})}
	w = f.headers(t, "GET", "/auth/complete?code=completion-code-opaque&state="+url.QueryEscape(state), nil, flow, "", map[string]string{"Cookie": flow.Name + "=" + flow.Value + "; " + old.Name + "=" + old.Value})
	status(t, w, 503)
	f.mu.Lock()
	after := f.gatewayCalls["/internal/v1/redeem"]
	f.mu.Unlock()
	if after != redeems {
		t.Fatal("replacement created a new gateway root before revoking the old root")
	}
	var session contracts.Session
	decode(t, f.call(t, "GET", "/api/session", nil, old, ""), &session)
	if !session.Authenticated || session.CsrfToken != csrf {
		t.Fatal("failed replacement lost the old revocation handle")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, old, ""), 403)
	f.s.gateway = original
	status(t, f.call(t, "POST", "/api/logout", nil, old, csrf), 204)
}

func TestNewRejectsUnsafeRoutingAndCatalogConfiguration(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		name   string
		mutate func(*Options)
	}{
		{"portal", func(o *Options) { o.PortalURL = "https://user:secret@portal.example" }},
		{"gateway public", func(o *Options) { o.GatewayPublicURL = "https://gateway.example/redirect" }},
		{"gateway internal", func(o *Options) { o.GatewayURL = "http://gateway.internal" }},
		{"no validity", func(o *Options) { o.ValidUntil = time.Time{} }},
		{"identity", func(o *Options) { o.Identity.Role = "gateway" }},
		{"signing", func(o *Options) { o.Keys.Signing = nil }},
		{"no agencies", func(o *Options) { o.Agencies = nil }},
		{"unknown catalog", func(o *Options) {
			o.Catalog.Services = append([]contracts.Service(nil), o.Catalog.Services...)
			o.Catalog.Services[0].Id = "unknown"
		}},
		{"duplicate catalog", func(o *Options) {
			o.Catalog.Services = append([]contracts.Service(nil), o.Catalog.Services...)
			o.Catalog.Services[1] = o.Catalog.Services[0]
		}},
		{"non simulated", func(o *Options) {
			o.Catalog.Services = append([]contracts.Service(nil), o.Catalog.Services...)
			o.Catalog.Services[0].Simulation = false
		}},
		{"invalid catalog schema", func(o *Options) {
			o.Catalog.Services = append([]contracts.Service(nil), o.Catalog.Services...)
			o.Catalog.Services[0].Name = strings.Repeat("x", 121)
		}},
		{"unknown bundle", func(o *Options) {
			o.Catalog.Bundles = []contracts.Bundle{{Id: "bundle", Version: "v1", ServiceIds: []string{"unknown"}}}
		}},
		{"routing mismatch", func(o *Options) { o.Agencies = map[string]Agency{"demo-a": o.Agencies["demo-a"]} }},
		{"bad agency URL", func(o *Options) {
			a := o.Agencies["demo-a"]
			a.InternalURL = "https://agency-a.internal?route=attacker"
			o.Agencies = map[string]Agency{"demo-a": a, "demo-b": o.Agencies["demo-b"]}
		}},
		{"bad signing key", func(o *Options) {
			a := o.Agencies["demo-a"]
			a.Signing = nil
			o.Agencies = map[string]Agency{"demo-a": a, "demo-b": o.Agencies["demo-b"]}
		}},
		{"web directory", func(o *Options) { o.WebDir = filepath.Join(t.TempDir(), "missing") }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			opts := f.s.opts
			tt.mutate(&opts)
			if _, err := New(opts); err == nil {
				t.Fatal("accepted unsafe deployment boundary")
			}
		})
	}
	opts := f.s.opts
	opts.Now = nil
	if _, err := New(opts); err != nil {
		t.Fatal(err)
	}
}

func TestStaticServingDoesNotListDirectoriesOrServeAPIFallbacks(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>portal</html>"), 0600))
	must(t, os.Mkdir(filepath.Join(dir, "assets"), 0700))
	must(t, os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('portal')"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, ".secret"), []byte("private"), 0600))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	must(t, os.WriteFile(outside, []byte("private"), 0600))
	must(t, os.Symlink(outside, filepath.Join(dir, "escape.txt")))
	opts := f.s.opts
	opts.WebDir = dir
	var err error
	f.s, err = New(opts)
	must(t, err)
	for _, tt := range []struct {
		path string
		want int
	}{{"/", 200}, {"/my-services", 200}, {"/assets/app.js", 200}, {"/assets/", 404}, {"/.secret", 404}, {"/escape.txt", 404}, {"/missing.js", 404}, {"/api/unknown", 404}, {"/auth/unknown", 404}, {"/internal/unknown", 404}} {
		w := f.call(t, "GET", tt.path, nil, nil, "")
		status(t, w, tt.want)
		if strings.Contains(w.Body.String(), "private") {
			t.Fatal("static file boundary exposed private data")
		}
	}
	must(t, os.Remove(filepath.Join(dir, "index.html")))
	status(t, f.call(t, "GET", "/unknown-spa", nil, nil, ""), 404)
}

func TestLoginCallbackRejectsMissingWrongBrowserAndReplayedState(t *testing.T) {
	f := newFixture(t)
	status(t, f.call(t, "GET", "/auth/complete?code=completion-code-opaque&state=unknown", nil, nil, ""), 400)
	w := f.call(t, "GET", "/auth/login", nil, nil, "")
	status(t, w, 302)
	var flow *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "cax_flow" {
			flow = c
		}
	}
	f.mu.Lock()
	state := f.login.State
	f.mu.Unlock()
	path := "/auth/complete?code=completion-code-opaque&state=" + url.QueryEscape(state)
	status(t, f.call(t, "GET", path, nil, &http.Cookie{Name: "cax_flow", Value: strings.Repeat("x", 52)}, ""), 400)
	status(t, f.call(t, "GET", path, nil, flow, ""), 303)
	status(t, f.call(t, "GET", path, nil, flow, ""), 400)
	for _, kind := range []string{"cancelled", "private-provider-error"} {
		w = f.call(t, "GET", "/auth/login", nil, nil, "")
		for _, c := range w.Result().Cookies() {
			if c.Name == "cax_flow" {
				flow = c
			}
		}
		f.mu.Lock()
		state = f.login.State
		f.mu.Unlock()
		w = f.call(t, "GET", "/auth/complete?state="+url.QueryEscape(state)+"&error="+kind, nil, flow, "")
		status(t, w, 303)
		if strings.Contains(w.Header().Get("Location"), "private") {
			t.Fatal("provider error escaped redaction")
		}
	}
	w = f.call(t, "GET", "/auth/login", nil, nil, "")
	for _, c := range w.Result().Cookies() {
		if c.Name == "cax_flow" {
			flow = c
		}
	}
	f.mu.Lock()
	state = f.login.State
	f.mu.Unlock()
	f.advance(5 * time.Minute)
	status(t, f.call(t, "GET", "/auth/complete?state="+url.QueryEscape(state)+"&code=completion-code-opaque", nil, flow, ""), 400)
}

func TestCacheCoalescingAndCircuitIsolation(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.mu.Lock()
	f.block = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	f.mu.Unlock()
	var pending sync.WaitGroup
	for range 8 {
		pending.Add(1)
		go func() { defer pending.Done(); status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200) }()
	}
	select {
	case <-f.entered:
	case <-time.After(time.Second):
		t.Fatal("refresh did not reach agency")
	}
	close(f.block)
	pending.Wait()
	if f.count("demo-a") != 1 {
		t.Fatal("same-session concurrent refreshes were not coalesced")
	}
	f = newFixture(t)
	cookie, csrf = f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	f.mu.Lock()
	f.statusMode = "outage"
	f.mu.Unlock()
	for range 4 {
		w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
		status(t, w, 200)
		var dashboard contracts.Dashboard
		decode(t, w, &dashboard)
		if len(dashboard.Statuses) != 2 || dashboard.Statuses[0].State != "unavailable" || dashboard.Statuses[1].State != "active" {
			t.Fatal("one agency outage suppressed another agency")
		}
	}
	if f.count("demo-a") != 3 || f.count("demo-b") != 1 {
		t.Fatal("per-agency circuit or successful cache failed")
	}
	f.advance(16 * time.Second)
	f.mu.Lock()
	f.statusMode = ""
	f.mu.Unlock()
	w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, w, 200)
	if f.count("demo-a") != 4 {
		t.Fatal("circuit did not permit recovery probe")
	}
}

// The second request captured its cache miss before the first fetch completed,
// but reaches singleflight only after that flight has already been retired.
func TestLateCapturedCacheMissReusesCompletedFlight(t *testing.T) {
	f := newFixture(t)
	f.s.opts.PerformanceMetrics = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	captured, ok := f.s.load(cookie.Value)
	if !ok {
		t.Fatal("session missing")
	}
	first := f.s.status(context.Background(), cookie.Value, captured, "demo-a", false)
	if first.State != contracts.ServiceStateActive || f.count("demo-a") != 1 {
		t.Fatalf("initial fetch failed: %v, calls %d", first.State, f.count("demo-a"))
	}
	late := f.s.status(context.Background(), cookie.Value, captured, "demo-a", false)
	if late.State != contracts.ServiceStateActive || f.count("demo-a") != 1 {
		t.Fatalf("late captured miss repeated completed fetch: %v, calls %d", late.State, f.count("demo-a"))
	}
	metrics := f.s.performanceSnapshot()["demo-a"]
	if metrics.CacheHits != 0 || metrics.CacheMisses != 2 || metrics.FetchExecutions != 1 || metrics.AgencyHTTPAttempts != 1 {
		t.Fatalf("late miss counters wrong: %+v", metrics)
	}
}

func TestLateCapturedMissCannotReuseCacheAfterAuthorityChanges(t *testing.T) {
	for _, change := range []string{"revision", "binding", "consent-withdrawn", "consent-expired", "session-removed", "service-not-ready"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			captured, ok := f.s.load(cookie.Value)
			if !ok {
				t.Fatal("session missing")
			}
			f.s.status(context.Background(), cookie.Value, captured, "demo-a", false)
			if f.count("demo-a") != 1 {
				t.Fatal("initial fetch failed")
			}
			switch change {
			case "session-removed":
				f.s.sessions.Delete(cookie.Value)
			case "service-not-ready":
				f.s.ready.Store(false)
			default:
				f.s.sessions.UpdatePassive(cookie.Value, func(current session, _ time.Time) session {
					current = clone(current)
					switch change {
					case "revision":
						current.Revisions["demo-a"]++
					case "binding":
						b := current.Bindings["demo-a"]
						b.Generation++
						current.Bindings["demo-a"] = b
					case "consent-withdrawn":
						delete(current.Consents, "demo-a")
					case "consent-expired":
						c := current.Consents["demo-a"]
						c.ExpiresAt = f.now()
						current.Consents["demo-a"] = c
					}
					return current
				})
			}
			result := f.s.status(context.Background(), cookie.Value, captured, "demo-a", false)
			if result.State != contracts.ServiceStateUnavailable || f.count("demo-a") != 1 {
				t.Fatalf("stale authority used: state %v, calls %d", result.State, f.count("demo-a"))
			}
		})
	}
}

func TestOlderFlightCannotOverwriteNewerManualResult(t *testing.T) {
	for _, newerFails := range []bool{false, true} {
		name := "newer-succeeds"
		if newerFails {
			name = "newer-fails"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			state, ok := f.s.load(cookie.Value)
			if !ok {
				t.Fatal("session missing")
			}
			f.mu.Lock()
			f.block = make(chan struct{})
			f.entered = make(chan struct{}, 1)
			block, entered := f.block, f.entered
			f.mu.Unlock()
			older := make(chan contracts.ServiceStatus, 1)
			go func() { older <- f.s.status(context.Background(), cookie.Value, state, "demo-a", false) }()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("older fetch did not enter agency")
			}
			f.mu.Lock()
			f.block = nil
			f.status.State = contracts.ServiceStateSuspended
			f.status.Effect = contracts.EffectDeny
			f.status.AllowedActions = []string{}
			if newerFails {
				f.statusMode = "outage"
			}
			f.mu.Unlock()
			newer := f.s.status(context.Background(), cookie.Value, state, "demo-a", true)
			want := contracts.ServiceStateSuspended
			if newerFails {
				want = contracts.ServiceStateActive
				if newer.State != contracts.ServiceStateUnavailable {
					t.Fatal("newer fetch did not fail")
				}
			} else if newer.State != want {
				t.Fatalf("newer state %v", newer.State)
			}
			close(block)
			select {
			case olderResult := <-older:
				if olderResult.State != want {
					t.Fatalf("older result after newer completion: got %v, want %v", olderResult.State, want)
				}
			case <-time.After(time.Second):
				t.Fatal("older fetch did not finish")
			}
			live, ok := f.s.load(cookie.Value)
			if !ok {
				t.Fatal("session missing")
			}
			result := f.s.status(context.Background(), cookie.Value, live, "demo-a", false)
			if result.State != want || f.count("demo-a") != 2 {
				t.Fatalf("wrong cached decision after out-of-order completion: got %v, want %v, calls %d", result.State, want, f.count("demo-a"))
			}
		})
	}
}

func TestOlderFlightCannotRestoreInvalidatedOrLoggedOutCache(t *testing.T) {
	for _, action := range []string{"revision", "logout"} {
		t.Run(action, func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			state, ok := f.s.load(cookie.Value)
			if !ok {
				t.Fatal("session missing")
			}
			f.mu.Lock()
			f.block = make(chan struct{})
			f.entered = make(chan struct{}, 1)
			block, entered := f.block, f.entered
			f.mu.Unlock()
			older := make(chan contracts.ServiceStatus, 1)
			go func() { older <- f.s.status(context.Background(), cookie.Value, state, "demo-a", false) }()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("older fetch did not enter agency")
			}
			f.mu.Lock()
			f.block = nil
			f.mu.Unlock()
			if result := f.s.status(context.Background(), cookie.Value, state, "demo-a", true); result.State != contracts.ServiceStateActive {
				t.Fatal("newer fetch failed")
			}
			if action == "logout" {
				f.s.sessions.Delete(cookie.Value)
			} else {
				f.s.sessions.UpdatePassive(cookie.Value, func(current session, _ time.Time) session {
					current = clone(current)
					current.Revisions["demo-a"]++
					delete(current.Cache, "demo-a")
					return current
				})
			}
			close(block)
			select {
			case result := <-older:
				if result.State != contracts.ServiceStateUnavailable {
					t.Fatal("stale flight returned private status")
				}
			case <-time.After(time.Second):
				t.Fatal("older fetch did not finish")
			}
			live, ok := f.s.load(cookie.Value)
			if action == "logout" && ok {
				t.Fatal("logout session restored")
			}
			if action == "revision" {
				if !ok {
					t.Fatal("session disappeared")
				}
				if _, ok := live.Cache["demo-a"]; ok {
					t.Fatal("invalidated cache restored")
				}
			}
		})
	}
}

func TestStatusFetchSequenceExhaustionFailsClosed(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	state, ok := f.s.load(cookie.Value)
	if !ok {
		t.Fatal("session missing")
	}
	f.s.statusSequenceMu.Lock()
	f.s.statusSequence = ^uint64(0)
	f.s.statusSequenceMu.Unlock()
	for range 2 {
		result := f.s.status(context.Background(), cookie.Value, state, "demo-a", false)
		if result.State != contracts.ServiceStateUnavailable || f.count("demo-a") != 0 {
			t.Fatal("sequence exhaustion did not fail closed")
		}
	}
}

func TestManualRefreshDoesNotJoinCacheReuseFlight(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	state, ok := f.s.load(cookie.Value)
	if !ok {
		t.Fatal("session missing")
	}
	first := f.s.status(context.Background(), cookie.Value, state, "demo-a", false)
	f.mu.Lock()
	f.status.State = contracts.ServiceStateSuspended
	f.status.Effect = contracts.EffectDeny
	f.status.AllowedActions = []string{}
	f.mu.Unlock()
	key := cookie.Value + ":" + strconv.FormatUint(state.Generation, 10) + ":demo-a:" + strconv.FormatUint(state.Bindings["demo-a"].Generation, 10) + ":" + strconv.FormatUint(state.Revisions["demo-a"], 10)
	entered, release := make(chan struct{}), make(chan struct{})
	flight := f.s.group.DoChan(key, func() (any, error) { close(entered); <-release; return first, nil })
	<-entered
	defer func() { close(release); <-flight }()
	result := make(chan contracts.ServiceStatus, 1)
	go func() { result <- f.s.status(context.Background(), cookie.Value, state, "demo-a", true) }()
	select {
	case got := <-result:
		if got.State != contracts.ServiceStateSuspended || f.count("demo-a") != 2 {
			t.Fatalf("manual refresh reused cached flight: %v, calls %d", got.State, f.count("demo-a"))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("manual refresh joined cache-reuse flight")
	}
}

func TestLateCacheRecheckDoesNotExtendSessionIdle(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	state, ok := f.s.load(cookie.Value)
	if !ok {
		t.Fatal("session missing")
	}
	f.advance(14 * time.Minute)
	f.mu.Lock()
	f.status.CheckedAt = f.now()
	f.status.ValidUntil = f.now().Add(2 * time.Minute)
	f.mu.Unlock()
	first := f.s.status(context.Background(), cookie.Value, state, "demo-a", false)
	late := f.s.status(context.Background(), cookie.Value, state, "demo-a", false)
	if first.State != contracts.ServiceStateActive || late.State != contracts.ServiceStateActive || f.count("demo-a") != 1 {
		t.Fatalf("cache recheck did not reuse successful fetch: first %v, late %v, calls %d", first.State, late.State, f.count("demo-a"))
	}
	f.advance(time.Minute)
	if _, ok := f.s.load(cookie.Value); ok {
		t.Fatal("cache recheck extended idle session")
	}
}

func TestManualRefreshBypassesCachedAgencyDecision(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	f.mu.Lock()
	f.status.State = contracts.ServiceStateSuspended
	f.status.Effect = contracts.EffectDeny
	f.status.AllowedActions = []string{}
	f.mu.Unlock()
	w := f.headers(t, "GET", "/api/my-services", nil, cookie, "", map[string]string{"Cache-Control": "no-cache"})
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].State != "suspended" || f.count("demo-a") != 2 {
		t.Fatal("manual refresh hid the agency's current decision behind an old cached tile")
	}
}

func TestCacheIsBoundedByConsentAndSessionExpiry(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.s.sessions.Update(cookie.Value, func(current session) session {
		current = clone(current)
		bound := current.Consents["demo-a"]
		bound.ExpiresAt = f.now().Add(10 * time.Second)
		current.Consents["demo-a"] = bound
		return current
	})
	w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if !dashboard.Statuses[0].ValidUntil.Equal(f.now().Add(10 * time.Second)) {
		t.Fatal("cache outlived consent")
	}
	f.advance(10 * time.Second)
	w = f.call(t, "GET", "/api/my-services", nil, cookie, "")
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 0 || f.count("demo-a") != 1 {
		t.Fatal("expired consent restored cached status")
	}
	f.advance(15 * time.Minute)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 401)
	f = newFixture(t)
	cookie, _ = f.loggedIn(t)
	for range 4 {
		f.advance(14 * time.Minute)
		status(t, f.call(t, "GET", "/api/session", nil, cookie, ""), 200)
	}
	f.advance(4 * time.Minute)
	w = f.call(t, "GET", "/api/session", nil, cookie, "")
	var state contracts.Session
	decode(t, w, &state)
	if state.Authenticated {
		t.Fatal("activity extended absolute session lifetime")
	}
}

func fixedClient(code int, body string) *http.Client {
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if code == 0 {
			return nil, errors.New("private-network-error")
		}
		w := httptest.NewRecorder()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.WriteString(body)
		return w.Result(), nil
	})}
}
func TestRoutingFailuresAreSafeAndNeverBlindlyRetried(t *testing.T) {
	for _, code := range []int{0, 400, 401, 403, 404, 409, 500} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			f.s.agencies["demo-a"].client = fixedClient(code, "private response body")
			w := f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": strings.Repeat("k", 32)})
			want := code
			if code == 0 || code >= 500 {
				want = 503
			}
			status(t, w, want)
			if strings.Contains(w.Body.String(), "private") {
				t.Fatal("upstream diagnostics escaped redaction")
			}
		})
	}
	for _, body := range []string{"{", `{"payload":"x","extra":"private"}`, `{"payload":"x"} {}`, strings.Repeat("x", 65537)} {
		f := newFixture(t)
		cookie, csrf := f.loggedIn(t)
		f.consent(t, cookie, csrf, "demo-a")
		f.s.agencies["demo-a"].client = fixedClient(200, body)
		w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
		status(t, w, 200)
		var dashboard contracts.Dashboard
		decode(t, w, &dashboard)
		if dashboard.Statuses[0].State != "unavailable" {
			t.Fatal("malformed upstream response accepted")
		}
	}
	f := newFixture(t)
	f.s.gateway = fixedClient(500, "private")
	status(t, f.call(t, "GET", "/auth/login", nil, nil, ""), 503)
}

func TestExpiredConfigurationLeavesPublicCatalogAvailable(t *testing.T) {
	f := newFixture(t)
	f.s.opts.ValidUntil = f.now()
	status(t, f.call(t, "GET", "/healthz", nil, nil, ""), 200)
	status(t, f.call(t, "GET", "/readyz", nil, nil, ""), 503)
	status(t, f.call(t, "GET", "/api/catalog", nil, nil, ""), 200)
	status(t, f.call(t, "GET", "/auth/login", nil, nil, ""), 503)
}

func TestConfigurationExpiryRejectsAnOutstandingAgencyReply(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.s.opts.ValidUntil = f.now().Add(time.Second)
	f.s.agencies["demo-a"].client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		response, err := f.transport(r)
		f.advance(2 * time.Second)
		return response, err
	})}
	w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 0 {
		t.Fatal("expired trust configuration returned private status or actions")
	}
	status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": "expired-config-request-key"}), 503)
}

func TestCancelledRefreshStopsWaitingForAgency(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("GET", "https://portal.example/api/my-services", nil).WithContext(ctx)
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	status(t, w, 200)
}
