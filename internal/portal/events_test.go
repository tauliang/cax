package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/transient"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

func eventFixture(t *testing.T) (*fixture, *http.Cookie, string, func(federation.LifecycleInvalidation) int, federation.LifecycleInvalidation) {
	t.Helper()
	f := newFixture(t)
	f.s.opts.LifecycleEvents = true
	f.s.opts.FederationV2 = true
	for _, r := range f.s.agencies {
		r.client = subscriptionTransport(t, f, nil, nil, false)
	}
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	state, _ := f.s.sessions.Peek(cookie.Value)
	root := t.TempDir()
	must(t, transport.Provision(root))
	cax, err := transport.LoadIdentity(root, "cax")
	must(t, err)
	agency, err := transport.LoadIdentity(root, "agency-a")
	must(t, err)
	srv := httptest.NewUnstartedServer(f.s.EventHandler())
	srv.TLS = cax.ServerTLS()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	client := agency.Client("cax")
	send := func(e federation.LifecycleInvalidation) int {
		signed, err := trust.Sign(e, f.agency.Signing, "cax-lifecycle+jws")
		if err != nil {
			t.Error(err)
			return 0
		}
		b, _ := json.Marshal(federation.Envelope{Payload: signed})
		r, err := client.Post(srv.URL+"/internal/v1/events", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Error(err)
			return 0
		}
		defer r.Body.Close()
		return r.StatusCode
	}
	e := federation.LifecycleInvalidation{Id: strings.Repeat("e", 32), Version: "1.0.0", Issuer: "agency-a", Audience: "cax", ServiceId: "demo-a", Type: "request-changed", OccurredAt: f.now(), ExpiresAt: f.now().Add(time.Minute), AggregateVersion: 20, SubscriptionHandle: state.Subscriptions["demo-a"].Handle, ConsentGeneration: 1}
	return f, cookie, csrf, send, e
}

func TestEventInvalidationAtomicDuplicateOrderingAndServiceIsolation(t *testing.T) {
	f, cookie, _, send, e := eventFixture(t)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	before, _ := f.s.sessions.Peek(cookie.Value)
	if len(before.Cache) != 2 {
		t.Fatal("cache not warm")
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code := send(e); code != 204 {
				t.Errorf("event not processed: %d", code)
			}
		}()
	}
	wg.Wait()
	after, _ := f.s.sessions.Peek(cookie.Value)
	if after.Revisions["demo-a"] != before.Revisions["demo-a"]+1 || len(after.Cache) != 1 || !reflect.DeepEqual(after.Cache["demo-b"], before.Cache["demo-b"]) {
		t.Fatal("invalidation not atomic/service-scoped")
	}
	if after.Generation != before.Generation || after.Bindings["demo-a"] != before.Bindings["demo-a"] {
		t.Fatal("event changed authority")
	}
	older := e
	older.Id = strings.Repeat("o", 32)
	older.AggregateVersion = 19
	if send(older) != 204 {
		t.Fatal("reorder not acknowledged")
	}
	after, _ = f.s.sessions.Peek(cookie.Value)
	if after.Revisions["demo-a"] != before.Revisions["demo-a"]+1 {
		t.Fatal("older event reapplied")
	}
	grant := e
	grant.Id = strings.Repeat("g", 32)
	grant.Type = "grant-changed"
	grant.AggregateVersion = 1
	if send(grant) != 204 {
		t.Fatal("grant failed")
	}
	after, _ = f.s.sessions.Peek(cookie.Value)
	if after.Revisions["demo-a"] != before.Revisions["demo-a"]+2 {
		t.Fatal("request version suppressed grant")
	}
}
func TestMatchingEventDoesNotTouchIdleAndRetiredGeneration(t *testing.T) {
	f, cookie, csrf, send, e := eventFixture(t)
	f.advance(14 * time.Minute)
	e.OccurredAt = f.now()
	e.ExpiresAt = f.now().Add(30 * time.Second)
	if send(e) != 204 {
		t.Fatal("live event failed")
	}
	f.advance(time.Minute)
	if _, ok := f.s.sessions.Peek(cookie.Value); ok {
		t.Fatal("event extended idle clock")
	}
	if send(e) == 204 {
		t.Fatal("expired event authenticated")
	}
	_ = csrf
}

func TestEventWarmCacheNextOrdinaryInteractionIsAuthoritative(t *testing.T) {
	f, cookie, _, send, e := eventFixture(t)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	count := func(service string) int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.agencyCalls[service+":/federation/v2/access-status:batch"]
	}
	a, b := count("demo-a"), count("demo-b")
	f.mu.Lock()
	f.status.State = contracts.ServiceStateSuspended
	f.status.Effect = contracts.EffectDeny
	f.status.AllowedActions = []string{"request_access"}
	f.mu.Unlock()
	warm := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, warm, 200)
	if count("demo-a") != a || !strings.Contains(warm.Body.String(), `"state":"active"`) {
		t.Fatal("warm cache bypassed")
	}
	if send(e) != 204 {
		t.Fatal("event failed")
	}
	fresh := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, fresh, 200)
	if count("demo-a") != a+1 || count("demo-b") != b || !strings.Contains(fresh.Body.String(), `"state":"suspended"`) {
		t.Fatal("ordinary cacheable request did not fetch affected authority", fresh.Body.String())
	}
}
func TestLateStatusCannotOverwriteInvalidation(t *testing.T) {
	f, cookie, _, send, e := eventFixture(t)
	block, entered := make(chan struct{}), make(chan struct{}, 2)
	for _, route := range f.s.agencies {
		original := route.client.Transport
		route.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			response, err := original.RoundTrip(r)
			if r.URL.Path == "/federation/v2/access-status:batch" {
				entered <- struct{}{}
				select {
				case <-block:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			return response, err
		})
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	for range 2 {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("both status responses were not captured")
		}
	}
	f.mu.Lock()
	f.status.State = contracts.ServiceStateSuspended
	f.status.Effect = contracts.EffectDeny
	f.status.AllowedActions = []string{"request_access"}
	f.mu.Unlock()
	if send(e) != 204 {
		t.Fatal("event failed")
	}
	close(block)
	<-done
	after, _ := f.s.sessions.Peek(cookie.Value)
	if current, ok := after.Cache["demo-a"]; !ok || current.Status.State != contracts.ServiceStateSuspended {
		t.Fatal("affected cache was not refreshed to the new authority")
	}
	if other, ok := after.Cache["demo-b"]; !ok || other.Status.State != contracts.ServiceStateActive {
		t.Fatal("unrelated service reply changed")
	}
	f.mu.Lock()
	a, b := f.agencyCalls["demo-a:/federation/v2/access-status:batch"], f.agencyCalls["demo-b:/federation/v2/access-status:batch"]
	f.mu.Unlock()
	if a != 2 || b != 1 {
		t.Fatalf("expected affected retry only, got A=%d B=%d", a, b)
	}
}
func TestEventDedupSaturationRejectsWithoutApplyingAndRecovers(t *testing.T) {
	f, cookie, _, send, e := eventFixture(t)
	f.s.eventMu.Lock()
	f.s.eventReceipts = make(map[string]eventReceipt)
	for i := range 10000 {
		f.s.eventReceipts[strconv.Itoa(i)] = eventReceipt{expires: f.now().Add(time.Second)}
	}
	f.s.eventMu.Unlock()
	before, _ := f.s.sessions.Peek(cookie.Value)
	if send(e) != 503 {
		t.Fatal("saturation ACK")
	}
	after, _ := f.s.sessions.Peek(cookie.Value)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("rejected event changed session")
	}
	f.advance(time.Second)
	if send(e) != 204 {
		t.Fatal("expired dedup did not recover")
	}
	f.s.eventMu.Lock()
	n := len(f.s.eventReceipts)
	f.s.eventMu.Unlock()
	if n != 1 {
		t.Fatal("dedup TTL", n)
	}
	changed := e
	changed.AggregateVersion++
	if send(changed) != 403 {
		t.Fatal("event ID payload substitution accepted")
	}
}
func TestOldEventCannotAffectRetiredReconnectedOrRestartedSession(t *testing.T) {
	for _, action := range []string{"withdraw", "logout", "restart", "expired-consent", "old-context", "unresolved"} {
		t.Run(action, func(t *testing.T) {
			f, cookie, csrf, send, e := eventFixture(t)
			switch action {
			case "withdraw":
				status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
				f.consent(t, cookie, csrf, "demo-a")
			case "logout":
				status(t, f.call(t, "POST", "/api/logout", nil, cookie, csrf), 204)
				cookie, csrf = f.loggedIn(t)
				f.consent(t, cookie, csrf, "demo-a")
			case "restart":
				f.s.sessions.Clear()
			case "expired-consent":
				f.s.sessions.Update(cookie.Value, func(v session) session {
					v = clone(v)
					c := v.Consents["demo-a"]
					c.ExpiresAt = f.now()
					v.Consents["demo-a"] = c
					return v
				})
			case "old-context":
				f.s.sessions.Update(cookie.Value, func(v session) session {
					v = clone(v)
					v.Context = "replacement"
					v.Generation++
					v.Subscriptions = map[string]federation.Subscription{}
					return v
				})
			case "unresolved":
				f.s.sessions.Update(cookie.Value, func(v session) session {
					v.UnresolvedVerification = verificationRecovery{Handle: "unresolved"}
					return v
				})
			}
			before, existed := f.s.sessions.Peek(cookie.Value)
			if send(e) != 204 {
				t.Fatal("retired event not discarded")
			}
			after, exists := f.s.sessions.Peek(cookie.Value)
			if exists != existed || !reflect.DeepEqual(before, after) {
				t.Fatal("stale event mutated session")
			}
		})
	}
}

func TestRetiredEventReplaysCannotSuppressReplacementEvent(t *testing.T) {
	f, original, csrf, send, old := eventFixture(t)
	status(t, f.call(t, "POST", "/api/logout", nil, original, csrf), 204)
	replacement, csrf := f.loggedIn(t)
	f.consent(t, replacement, csrf, "demo-a", "demo-b")
	status(t, f.call(t, "GET", "/api/my-services", nil, replacement, ""), 200)
	before, ok := f.s.sessions.Peek(replacement.Value)
	if !ok || len(before.Cache) != 2 || before.Subscriptions["demo-a"].Handle == old.SubscriptionHandle {
		t.Fatal("replacement session did not have its own warm subscriptions")
	}
	for range 2 {
		if send(old) != http.StatusNoContent {
			t.Fatal("retired delivery was not acknowledged")
		}
	}
	after, ok := f.s.sessions.Peek(replacement.Value)
	if !ok || !reflect.DeepEqual(before, after) {
		t.Fatal("retired delivery modified the replacement session")
	}
	current := old
	current.Id = strings.Repeat("n", 32)
	current.AggregateVersion = 1
	current.SubscriptionHandle = before.Subscriptions["demo-a"].Handle
	current.ConsentGeneration = before.Subscriptions["demo-a"].Generation
	if send(current) != http.StatusNoContent {
		t.Fatal("current delivery was not acknowledged")
	}
	after, ok = f.s.sessions.Peek(replacement.Value)
	if !ok || after.Revisions["demo-a"] != before.Revisions["demo-a"]+1 || len(after.Cache) != 1 ||
		!reflect.DeepEqual(after.Cache["demo-b"], before.Cache["demo-b"]) {
		t.Fatal("current event did not invalidate only its service")
	}
}

func TestEventBeforeLostResponseKeepsCanonicalRetryAndOtherServiceOperation(t *testing.T) {
	for _, service := range []string{"demo-a", "demo-b"} {
		t.Run(service, func(t *testing.T) {
			f, cookie, csrf, send, e := eventFixture(t)
			f.s.opts.InformationResponse = true
			original := f.s.agencies[service].client.Transport
			var keys []string
			var versions []int64
			f.s.agencies[service].client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/cancel") {
					data, _ := io.ReadAll(r.Body)
					var input federation.AgencyRequest
					_ = json.Unmarshal(data, &input)
					keys = append(keys, *input.IdempotencyKey)
					versions = append(versions, *input.ExpectedVersion)
					if len(keys) == 1 {
						if send(e) != 204 {
							t.Error("event not processed before lost response")
						}
						return nil, context.DeadlineExceeded
					}
					r.Body = io.NopCloser(bytes.NewReader(data))
				}
				return original.RoundTrip(r)
			})
			path := "/api/v2/services/" + service + "/requests/" + strings.Repeat("r", 32)
			status(t, f.headers(t, "DELETE", path, contracts.VersionPrecondition{ExpectedVersion: 2}, cookie, csrf, map[string]string{"Idempotency-Key": "original-cancel-key"}), 503)
			status(t, f.call(t, "GET", "/api/selections", nil, cookie, ""), 200)
			status(t, f.headers(t, "DELETE", path, contracts.VersionPrecondition{ExpectedVersion: 4}, cookie, csrf, map[string]string{"Idempotency-Key": "browser-reload-key", "X-CAX-Operation-Intent": "retry", "X-CAX-Operation-Generation": "1"}), 200)
			if len(keys) != 2 || keys[0] != keys[1] || versions[0] != 2 || versions[1] != 2 {
				t.Fatal("event lost original retry authority")
			}
		})
	}
}

func TestEventExpiresWhileWaitingForSessionMutation(t *testing.T) {
	for _, boundary := range []string{"event", "config", "consent", "subscription", "session", "idle", "absolute", "dedup"} {
		t.Run(boundary, func(t *testing.T) {
			f, cookie, _, _, event := eventFixture(t)
			event.ExpiresAt = f.now().Add(4 * time.Minute)
			if boundary == "event" {
				event.ExpiresAt = f.now().Add(time.Minute)
			}
			if boundary == "config" {
				f.s.opts.ValidUntil = f.now().Add(time.Minute)
			}
			if boundary == "consent" || boundary == "subscription" || boundary == "session" {
				f.s.sessions.Update(cookie.Value, func(v session) session {
					v = clone(v)
					switch boundary {
					case "consent":
						c := v.Consents["demo-a"]
						c.ExpiresAt = f.now().Add(time.Minute)
						v.Consents["demo-a"] = c
					case "subscription":
						sub := v.Subscriptions["demo-a"]
						sub.ExpiresAt = f.now().Add(time.Minute)
						v.Subscriptions["demo-a"] = sub
					case "session":
						v.ExpiresAt = f.now().Add(time.Minute)
					}
					return v
				})
			}
			if boundary == "idle" || boundary == "absolute" {
				state, _ := f.s.sessions.Peek(cookie.Value)
				options := transient.Options{Now: f.now, Lifetime: time.Hour}
				if boundary == "idle" {
					options.Idle = time.Minute
				} else {
					options.Lifetime = time.Minute
				}
				f.s.sessions = transient.New[session](options)
				must(t, f.s.sessions.Put(cookie.Value, state))
			}
			if boundary == "dedup" {
				f.s.eventReceipts = make(map[string]eventReceipt)
				for i := range 10000 {
					f.s.eventReceipts[strconv.Itoa(i)] = eventReceipt{expires: f.now().Add(time.Minute)}
				}
			}
			before, _ := f.s.sessions.Peek(cookie.Value)
			entered, release, updated := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				f.s.sessions.UpdateMatchingPassive(func(session) bool { return true }, func(v session, _ time.Time) session { close(entered); <-release; return v })
				close(updated)
			}()
			<-entered
			done := make(chan int, 1)
			go func() { done <- f.s.applyEvent(event) }()
			deadline := time.Now().Add(time.Second)
			for f.s.eventMu.TryLock() {
				f.s.eventMu.Unlock()
				if time.Now().After(deadline) {
					close(release)
					t.Fatal("event never reached atomic processing")
				}
				time.Sleep(time.Millisecond)
			}
			f.advance(2 * time.Minute)
			close(release)
			<-updated
			expected := 204
			if boundary == "config" {
				expected = 503
			}
			if code := <-done; code != expected {
				t.Fatal("wrong result at application boundary", code, expected)
			}
			after, exists := f.s.sessions.Peek(cookie.Value)
			if boundary == "idle" || boundary == "absolute" {
				if exists {
					t.Fatal("passive store revived expired parent")
				}
				return
			}
			want := before.Revisions["demo-a"]
			if boundary == "dedup" {
				want++
			}
			if after.Revisions["demo-a"] != want {
				t.Fatal("supporting validity or receipt expiry evaluated before waiting")
			}
		})
	}
}
