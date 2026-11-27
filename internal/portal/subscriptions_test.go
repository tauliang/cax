package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEventReceiverNeverAcknowledgesBeforeProcessing(t *testing.T) {
	f := newFixture(t)
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "https://portal.example/internal/v1/events", strings.NewReader(`{}`)))
	if w.Code != 403 {
		t.Fatalf("event route must authenticate caller before payload: %d", w.Code)
	}
}

func subscriptionTransport(t *testing.T, f *fixture, entered, release chan struct{}, fail bool) *http.Client {
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/federation/v2/subscriptions" {
			var input federation.SubscribeRequest
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Fatal(err)
			}
			if entered != nil {
				close(entered)
				<-release
			}
			w := httptest.NewRecorder()
			if fail {
				w.WriteHeader(503)
			} else {
				data, _ := json.Marshal(input.Subscription)
				issuer := "agency-a"
				if input.ServiceId == "demo-b" {
					issuer = "agency-b"
				}
				signed, err := trust.Sign(federation.Response{Issuer: issuer, Audience: "cax", Nonce: input.Nonce, ServiceID: input.ServiceId, IssuedAt: f.now(), ExpiresAt: f.now().Add(time.Minute), Data: data}, f.agency.Signing, "cax-agency-response+jws")
				if err != nil {
					t.Fatal(err)
				}
				transport.JSON(w, 200, federation.Envelope{Payload: signed})
			}
			return w.Result(), nil
		}
		if r.URL.Path == "/federation/v2/subscriptions/unsubscribe" {
			w := httptest.NewRecorder()
			w.WriteHeader(204)
			return w.Result(), nil
		}
		return f.transport(r)
	})}
}
func TestConsentSubscriptionsStayIndependentAndRetireOnWithdrawalLogout(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	for _, route := range f.s.agencies {
		route.client = subscriptionTransport(t, f, nil, nil, false)
	}
	cookie, csrf := f.loggedIn(t)
	state, _ := f.s.sessions.Peek(cookie.Value)
	if len(state.Subscriptions) != 0 {
		t.Fatal("registered before consent")
	}
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	state, _ = f.s.sessions.Peek(cookie.Value)
	a, b := state.Subscriptions["demo-a"], state.Subscriptions["demo-b"]
	if a.Handle == "" || b.Handle == "" || a.Handle == b.Handle || a.Generation != 1 || a.ExpiresAt.After(f.now().Add(15*time.Minute)) {
		t.Fatal("scoped subscription absent")
	}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	state, _ = f.s.sessions.Peek(cookie.Value)
	if _, ok := state.Subscriptions["demo-a"]; ok || state.Subscriptions["demo-b"] != b {
		t.Fatal("wrong service retired")
	}
	status(t, f.call(t, "POST", "/api/logout", nil, cookie, csrf), 204)
	if _, ok := f.s.sessions.Peek(cookie.Value); ok {
		t.Fatal("logout kept routing")
	}
}
func TestLateRegistrationCannotRestoreWithdrawnGeneration(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	entered, release := make(chan struct{}), make(chan struct{})
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, entered, release, false)
	cookie, csrf := f.loggedIn(t)
	done := make(chan struct{})
	go func() { defer close(done); f.consent(t, cookie, csrf, "demo-a") }()
	<-entered
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	close(release)
	<-done
	state, _ := f.s.sessions.Peek(cookie.Value)
	if len(state.Subscriptions) != 0 || len(state.Consents) != 0 || state.Bindings["demo-a"].Generation != 2 {
		t.Fatal("late subscription restored authority")
	}
}
func TestRegistrationFailureLeavesAuthoritativeFallback(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, true)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	state, _ := f.s.sessions.Peek(cookie.Value)
	if len(state.Subscriptions) != 0 || len(state.Consents) != 1 {
		t.Fatal("registration failure changed consent")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
}
func TestEventReceiverActualMutualTLSAndPinnedSignature(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	root := t.TempDir()
	must(t, transport.Provision(root))
	cax, err := transport.LoadIdentity(root, "cax")
	must(t, err)
	agency, err := transport.LoadIdentity(root, "agency-a")
	must(t, err)
	other, err := transport.LoadIdentity(root, "agency-b")
	must(t, err)
	srv := httptest.NewUnstartedServer(f.s.EventHandler())
	srv.TLS = cax.ServerTLS()
	srv.StartTLS()
	defer srv.Close()
	event := federation.LifecycleInvalidation{Id: strings.Repeat("e", 32), Version: "1.0.0", Issuer: "agency-a", Audience: "cax", ServiceId: "demo-a", Type: "request-changed", OccurredAt: f.now(), ExpiresAt: f.now().Add(time.Minute), AggregateVersion: 1, SubscriptionHandle: strings.Repeat("h", 43), ConsentGeneration: 1}
	signed, err := trust.Sign(event, f.agency.Signing, "cax-lifecycle+jws")
	must(t, err)
	send := func(client *http.Client, payload string) int {
		b, _ := json.Marshal(federation.Envelope{Payload: payload})
		r, err := client.Post(srv.URL+"/internal/v1/events", "application/json", bytes.NewReader(b))
		must(t, err)
		defer r.Body.Close()
		return r.StatusCode
	}
	if got := send(agency.Client("cax"), signed); got != 204 {
		t.Fatalf("unroutable valid event not discarded: %d", got)
	}
	if got := send(other.Client("cax"), signed); got != 403 {
		t.Fatalf("caller substitution: %d", got)
	}
	if got := send(agency.Client("cax"), "bad"); got != 403 {
		t.Fatalf("signature: %d", got)
	}
	if got := send(agency.Client("cax"), strings.Repeat("x", 65537)); got != 400 {
		t.Fatalf("payload bound: %d", got)
	}
	// Processing cannot refresh citizen idle lifetime.
	cookie, _ := f.loggedIn(t)
	f.advance(14 * time.Minute)
	event.OccurredAt = f.now()
	event.ExpiresAt = f.now().Add(time.Minute)
	signed, _ = trust.Sign(event, f.agency.Signing, "cax-lifecycle+jws")
	send(agency.Client("cax"), signed)
	f.advance(time.Minute)
	if _, ok := f.s.sessions.Peek(cookie.Value); ok {
		t.Fatal("event kept citizen session alive")
	}
}

func TestAgencyRetirementOutageCannotDelayGatewayRevocation(t *testing.T) {
	for _, action := range []string{"withdraw", "logout"} {
		t.Run(action, func(t *testing.T) {
			f := newFixture(t)
			f.s.opts.LifecycleEvents = true
			f.s.opts.FederationV2 = true
			for _, route := range f.s.agencies {
				route.client = subscriptionTransport(t, f, nil, nil, false)
			}
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a", "demo-b")
			captured, _ := f.s.sessions.Peek(cookie.Value)
			other := captured.Subscriptions["demo-b"]
			gatewayPath := "/internal/v1/consents"
			if action == "logout" {
				gatewayPath = "/internal/v1/logout"
			}
			before := f.gatewayCalls[gatewayPath]
			attempted := false
			f.s.agencies["demo-a"].client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				attempted = true
				if f.gatewayCalls[gatewayPath] <= before {
					t.Error("agency outage can consume deadline before gateway revocation")
				}
				<-r.Context().Done()
				return nil, r.Context().Err()
			})}
			started := time.Now()
			if action == "withdraw" {
				status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
			} else {
				status(t, f.call(t, "POST", "/api/logout", nil, cookie, csrf), 204)
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("retirement exceeded composition budget: %v", elapsed)
			}
			if !attempted {
				t.Fatal("agency retirement not attempted")
			}
			if state, ok := f.s.sessions.Peek(cookie.Value); ok {
				if _, active := state.Consents["demo-a"]; active {
					t.Fatal("outage restored local authority")
				}
				if _, pending := state.PendingConsents["demo-a"]; pending {
					t.Fatal("confirmed gateway retirement held pending by agency cleanup")
				}
				if action == "withdraw" && (state.Subscriptions["demo-b"] != other || state.Bindings["demo-b"] != captured.Bindings["demo-b"]) {
					t.Fatal("agency A outage disturbed service B")
				}
			}
		})
	}
}

func TestReviewSubscriptionAckEquivalentUTCInstant(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	f.s.opts.Now = func() time.Time { return f.now().In(time.FixedZone("LocalUTC", 0)) }
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, false)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	state, _ := f.s.sessions.Peek(cookie.Value)
	if len(state.Subscriptions) != 1 {
		t.Fatal("successful subscription was retired after equivalent UTC JSON round-trip")
	}
}

func TestWithdrawalRemovesActiveRoutingBeforeBlockedCleanupAndUnknownOutcome(t *testing.T) {
	for _, blocked := range []string{"gateway", "agency"} {
		t.Run(blocked, func(t *testing.T) {
			f := newFixture(t)
			f.s.opts.LifecycleEvents = true
			f.s.opts.FederationV2 = true
			for _, route := range f.s.agencies {
				route.client = subscriptionTransport(t, f, nil, nil, false)
			}
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a", "demo-b")
			before, _ := f.s.sessions.Peek(cookie.Value)
			entered, release := make(chan struct{}), make(chan struct{})
			if blocked == "gateway" {
				f.s.gateway = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/internal/v1/consents" {
						close(entered)
						<-release
						w := httptest.NewRecorder()
						w.WriteHeader(503)
						return w.Result(), nil
					}
					return f.transport(r)
				})}
			} else {
				f.s.agencies["demo-a"].client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					close(entered)
					<-release
					w := httptest.NewRecorder()
					w.WriteHeader(503)
					return w.Result(), nil
				})}
			}
			done := make(chan int, 1)
			go func() { done <- f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf).Code }()
			<-entered
			during, _ := f.s.sessions.Peek(cookie.Value)
			if _, active := during.Subscriptions["demo-a"]; active {
				t.Error("withdrawn handle remains in active routing while cleanup blocked")
			}
			if !sameSubscription(during.RetiredSubscriptions["demo-a"], before.Subscriptions["demo-a"]) {
				t.Error("retired retry receipt missing during blocked cleanup")
			}
			if during.Subscriptions["demo-b"] != before.Subscriptions["demo-b"] || during.Bindings["demo-b"] != before.Bindings["demo-b"] {
				t.Error("retirement disturbed service B")
			}
			close(release)
			code := <-done
			expected := 204
			if blocked == "gateway" {
				expected = 503
			}
			if code != expected {
				t.Fatalf("retirement status=%d want=%d", code, expected)
			}
			after, _ := f.s.sessions.Peek(cookie.Value)
			if _, active := after.Subscriptions["demo-a"]; active {
				t.Fatal("unknown outcome retained active routing")
			}
		})
	}
}

func TestRetiredReceiptRetriesOldHandleWithoutTouchingReconnectedRoute(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	for _, route := range f.s.agencies {
		route.client = subscriptionTransport(t, f, nil, nil, false)
	}
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	original, _ := f.s.sessions.Peek(cookie.Value)
	old := original.Subscriptions["demo-a"]
	f.s.gateway = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		w.WriteHeader(503)
		return w.Result(), nil
	})}
	var retired []string
	normal := subscriptionTransport(t, f, nil, nil, false)
	f.s.agencies["demo-a"].client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/unsubscribe") {
			var sub federation.Subscription
			if err := json.NewDecoder(r.Body).Decode(&sub); err != nil {
				t.Fatal(err)
			}
			retired = append(retired, sub.Handle)
			w := httptest.NewRecorder()
			w.WriteHeader(204)
			return w.Result(), nil
		}
		return normal.Transport.RoundTrip(r)
	})}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 503)
	captured, _ := f.s.sessions.Peek(cookie.Value)
	if _, active := captured.Subscriptions["demo-a"]; active || !sameSubscription(captured.RetiredSubscriptions["demo-a"], old) {
		t.Fatal("unknown retirement lacks separate old-handle receipt")
	}
	f.s.gateway = &http.Client{Transport: roundTrip(f.transport)}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	f.consent(t, cookie, csrf, "demo-a")
	reconnected, _ := f.s.sessions.Peek(cookie.Value)
	fresh := reconnected.Subscriptions["demo-a"]
	if fresh.Handle == old.Handle || fresh.Handle == "" {
		t.Fatal("reconnect reused retired handle")
	}
	if err := f.s.finishRetirement(context.Background(), cookie.Value, captured, "demo-a"); err != nil {
		t.Fatal(err)
	}
	live, _ := f.s.sessions.Peek(cookie.Value)
	if !sameSubscription(live.Subscriptions["demo-a"], fresh) || !sameSubscription(live.Subscriptions["demo-b"], original.Subscriptions["demo-b"]) {
		t.Fatal("stale receipt altered active routing")
	}
	for _, handle := range retired {
		if handle != old.Handle {
			t.Fatal("cleanup targeted reconnected handle")
		}
	}
	if len(retired) != 3 {
		t.Fatalf("expected initial, retry and stale cleanup; got %d", len(retired))
	}
	if len(live.RetiredSubscriptions) != 0 {
		t.Fatal("acknowledged receipt retained")
	}
}

func TestForegroundDashboardRetriesFailedSubscriptionAndRenewsActiveLease(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, true)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	before, _ := f.s.sessions.Peek(cookie.Value)
	if len(before.Subscriptions) != 0 {
		t.Fatal("failure installed subscription")
	}
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, false)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	first, _ := f.s.sessions.Peek(cookie.Value)
	if first.Subscriptions["demo-a"].Handle == "" {
		t.Fatal("foreground did not retry")
	}
	f.advance(10 * time.Minute)
	status(t, f.call(t, "GET", "/api/session", nil, cookie, ""), 200)
	f.advance(5 * time.Minute)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	renewed, _ := f.s.sessions.Peek(cookie.Value)
	if renewed.Subscriptions["demo-a"].Handle == "" || renewed.Subscriptions["demo-a"].Handle == first.Subscriptions["demo-a"].Handle || !renewed.Subscriptions["demo-a"].ExpiresAt.After(f.now()) {
		t.Fatal("active session did not renew expired lease")
	}
}

func TestForegroundRegistrationCoalescesAndLogoutRetiresLateResult(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, true)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	entered, release := make(chan struct{}), make(chan struct{})
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, entered, release, false)
	done := make(chan struct{})
	go func() { defer close(done); f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	<-entered
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	status(t, f.call(t, "POST", "/api/logout", nil, cookie, csrf), 204)
	close(release)
	<-done
	if _, ok := f.s.sessions.Peek(cookie.Value); ok {
		t.Fatal("late registration restored logged-out session")
	}
}

func TestLateRegistrationDoesNotExtendIdle(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	entered, release := make(chan struct{}), make(chan struct{})
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, entered, release, false)
	cookie, csrf := f.loggedIn(t)
	done := make(chan struct{})
	go func() { defer close(done); f.consent(t, cookie, csrf, "demo-a") }()
	<-entered
	f.advance(15 * time.Minute)
	close(release)
	<-done
	if _, ok := f.s.sessions.Peek(cookie.Value); ok {
		t.Fatal("late registration extended idle session")
	}
}

func TestRenewalInvalidatesStatusCachedBeforeMissedEvent(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, false)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.advance(13*time.Minute + 59*time.Second)
	status(t, f.call(t, "GET", "/api/session", nil, cookie, ""), 200)
	f.mu.Lock()
	f.status.CheckedAt = f.now()
	f.status.ValidUntil = f.now().Add(2 * time.Minute)
	f.mu.Unlock()
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	f.advance(61 * time.Second)
	f.mu.Lock()
	f.status.State = contracts.ServiceStateSuspended
	f.status.Effect = contracts.EffectDeny
	f.status.AllowedActions = []string{}
	f.status.CheckedAt = f.now()
	f.status.ValidUntil = f.now().Add(2 * time.Minute)
	f.mu.Unlock()
	w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, w, 200)
	var result contracts.Dashboard
	decode(t, w, &result)
	if len(result.Statuses) != 1 || result.Statuses[0].State != contracts.ServiceStateSuspended {
		t.Fatalf("stale cached state after renewal: %+v", result.Statuses)
	}
}

func TestFailedEarlyRenewalPreservesUnexpiredLease(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, false)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	first, _ := f.s.sessions.Peek(cookie.Value)
	old := first.Subscriptions["demo-a"]
	f.advance(14*time.Minute + 30*time.Second)
	status(t, f.call(t, "GET", "/api/session", nil, cookie, ""), 200)
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, true)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	after, _ := f.s.sessions.Peek(cookie.Value)
	if !sameSubscription(after.Subscriptions["demo-a"], old) {
		t.Fatal("failed renewal discarded still-live lease")
	}
}

func TestWithdrawalDuringForegroundRenewalCannotRestoreSubscription(t *testing.T) {
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, nil, nil, false)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.advance(14*time.Minute + 30*time.Second)
	status(t, f.call(t, "GET", "/api/session", nil, cookie, ""), 200)
	entered, release := make(chan struct{}), make(chan struct{})
	f.s.agencies["demo-a"].client = subscriptionTransport(t, f, entered, release, false)
	done := make(chan struct{})
	go func() { defer close(done); f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	<-entered
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	close(release)
	<-done
	after, _ := f.s.sessions.Peek(cookie.Value)
	if _, ok := after.Subscriptions["demo-a"]; ok {
		t.Fatal("late renewal restored withdrawn subscription")
	}
	if _, ok := after.Consents["demo-a"]; ok {
		t.Fatal("late renewal restored consent")
	}
}
