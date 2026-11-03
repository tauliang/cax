package portal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
)

func TestVerificationRecoveryIsExplicitAndSessionBound(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf), 404)
	f.s.opts.VerificationContinuation = true
	status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf), 400)
}
func offer(t *testing.T, f *fixture, cookie *http.Cookie, csrf string) string {
	f.s.opts.VerificationContinuation = true
	f.s.opts.FederationV2 = true
	f.status.Effect = contracts.EffectAssuranceRequired
	requirements := []contracts.VerificationRequirement{{Kind: contracts.AuthenticationAssurance}}
	steps := []contracts.NextStep{{Kind: "contact_agency"}}
	f.status.VerificationRequirements = &requirements
	f.status.NextSteps = &steps
	w := f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: "launch"}, cookie, csrf)
	status(t, w, 403)
	var response contracts.APIError
	decode(t, w, &response)
	if response.VerificationHandle == nil {
		t.Fatal("missing bound continuation")
	}
	return *response.VerificationHandle
}
func verificationTransport(f *fixture, mode string) {
	f.s.gateway = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch r.URL.Path {
		case "/internal/v2/verifications":
			if mode == "unsupported" {
				transport.Error(w, 403, "verification_unsupported", "Contact agency")
				break
			}
			if mode == "begin-network" {
				return nil, context.DeadlineExceeded
			}
			var in federation.VerificationBinding
			_ = json.NewDecoder(r.Body).Decode(&in)
			transport.JSON(w, 200, federation.VerificationStart{Handle: strings.Repeat("v", 43), Transaction: strings.Repeat("t", 43), ExpiresAt: in.ExpiresAt})
		case "/internal/v2/verifications/complete", "/internal/v2/verifications/recover":
			if mode == "unknown" && strings.HasSuffix(r.URL.Path, "complete") {
				return nil, context.DeadlineExceeded
			}
			if mode != "denied" {
				f.status.Effect = contracts.EffectAllow
			}
			transport.JSON(w, 200, federation.GatewaySession{ContextHandle: strings.Repeat("n", 43), ExpiresAt: f.now().Add(time.Hour)})
		default:
			return f.transport(r)
		}
		return w.Result(), nil
	})}
}
func TestVerificationReturnRequiresFreshDecisionAndExplicitConfirmation(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	old, _ := f.s.sessions.Peek(cookie.Value)
	original := pendingAttempt{Binding: old.Bindings["demo-a"], Key: "canonical-secret", Request: "original-request", Version: 2, Generation: 3}
	f.s.sessions.Update(cookie.Value, func(s session) session {
		s = clone(s)
		s.Attempts["demo-a/cancel_request"] = original
		s.OperationGenerations["demo-a/cancel_request"] = 3
		return s
	})
	handle := offer(t, f, cookie, csrf)
	verificationTransport(f, "")
	w := f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf)
	status(t, w, 200)
	var destination contracts.Launch
	decode(t, w, &destination)
	u, _ := url.Parse(destination.Url)
	status(t, f.call(t, "GET", u.RequestURI(), nil, cookie, ""), 303)
	status(t, f.call(t, "GET", u.RequestURI(), nil, cookie, ""), 400)
	callback := "/verification/complete?state=" + handle + "&code=" + strings.Repeat("k", 43)
	status(t, f.call(t, "GET", callback, nil, &http.Cookie{Name: "cax_session", Value: strings.Repeat("x", 43)}, ""), 401)
	before := f.agencyCalls["demo-a:/federation/v2/authorize"]
	status(t, f.call(t, "GET", callback, nil, cookie, ""), 303)
	if f.agencyCalls["demo-a:/federation/v2/authorize"] != before+1 {
		t.Fatal("missing fresh agency redecision")
	}
	for path, count := range f.agencyCalls {
		if strings.Contains(path, "launch-intents") && count > 0 {
			t.Fatal("automatic business replay")
		}
	}
	next, _ := f.s.sessions.Peek(cookie.Value)
	if next.Context == old.Context || next.Generation != old.Generation+1 || next.CSRF != old.CSRF || len(next.Consents) != 2 || next.Consents["demo-a"] != old.Consents["demo-a"] || next.Attempts["demo-a/cancel_request"] != original {
		t.Fatal("controlled rebind lost scope, key, version or original expiry")
	}
	status(t, f.call(t, "GET", callback, nil, cookie, ""), 400)
	w = f.call(t, "GET", "/api/v2/verifications", nil, cookie, "")
	status(t, w, 200)
	var state contracts.VerificationState
	decode(t, w, &state)
	if state.State != "reconfirm" {
		t.Fatal(state.State)
	}
	status(t, f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: "launch"}, cookie, csrf), 200)
	f.s.opts.InformationResponse = true
	w = f.headers(t, "DELETE", "/api/v2/services/demo-a/requests/original-request", contracts.VersionPrecondition{ExpectedVersion: 99}, cookie, csrf, map[string]string{"Idempotency-Key": "different-browser-key", "X-CAX-Operation-Intent": "retry", "X-CAX-Operation-Generation": "3"})
	status(t, w, 200)
	if f.last.IdempotencyKey == nil || *f.last.IdempotencyKey != "canonical-secret" || f.last.ExpectedVersion == nil || *f.last.ExpectedVersion != 2 {
		t.Fatal("reconfirmation changed canonical cancellation key/version")
	}

}
func TestVerificationFailureCancellationAndUnknownOutcome(t *testing.T) {
	for _, mode := range []string{"unsupported", "begin-network", "cancelled", "provider-error", "unknown", "denied", "local-cancel", "withdraw", "logout", "expiry"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			old, _ := f.s.sessions.Peek(cookie.Value)
			handle := offer(t, f, cookie, csrf)
			verificationTransport(f, mode)
			w := f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf)
			if mode == "unsupported" {
				status(t, w, 403)
				return
			}
			if mode == "begin-network" {
				status(t, w, 503)
				return
			}
			status(t, w, 200)
			query := "&code=" + strings.Repeat("k", 43)
			switch mode {
			case "cancelled":
				query = "&error=cancelled"
			case "provider-error":
				query = "&error=authentication_failed"
			case "local-cancel":
				status(t, f.call(t, "POST", "/api/v2/verifications/cancel", nil, cookie, csrf), 204)
			case "withdraw":
				status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
			case "logout":
				status(t, f.call(t, "POST", "/api/logout", nil, cookie, csrf), 204)
			case "expiry":
				f.advance(5 * time.Minute)
			}
			w = f.call(t, "GET", "/verification/complete?state="+handle+query, nil, cookie, "")
			if mode == "logout" {
				status(t, w, 401)
				return
			}
			if mode == "withdraw" || mode == "expiry" || mode == "local-cancel" {
				status(t, w, 400)
				return
			}
			status(t, w, 303)
			next, _ := f.s.sessions.Peek(cookie.Value)
			if mode == "cancelled" || mode == "provider-error" {
				if next.Context != old.Context || next.Consents["demo-a"] != old.Consents["demo-a"] {
					t.Fatal("cancel destroyed still-valid recovery")
				}
				return
			}
			if mode == "unknown" {
				status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 409)
				status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, "wrong-csrf"), 403)
				status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf), 200)
				next, _ = f.s.sessions.Peek(cookie.Value)
				if next.Context == old.Context {
					t.Fatal("unknown completion not recovered")
				}
			}
			w = f.call(t, "GET", "/api/v2/verifications", nil, cookie, "")
			status(t, w, 200)
			var result contracts.VerificationState
			decode(t, w, &result)
			expected := "reconfirm"
			if mode == "denied" {
				expected = "blocked"
			}
			if result.State != expected {
				t.Fatal(result.State)
			}
		})
	}
}
func TestStatusVerificationUsesOriginalActionAndExpiredConsentCannotReturn(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	_ = offer(t, f, cookie, csrf)
	w := f.call(t, "POST", "/api/v2/services/demo-a/verification", nil, cookie, csrf)
	status(t, w, 403)
	var errResult contracts.APIError
	decode(t, w, &errResult)
	v, ok := f.s.verifications.Peek(*errResult.VerificationHandle)
	if !ok || v.Operation.action != "status" {
		t.Fatal("status continuation became another action")
	}
	verificationTransport(f, "")
	status(t, f.call(t, "POST", "/api/v2/verifications/"+*errResult.VerificationHandle+"/begin", nil, cookie, csrf), 200)
	f.s.sessions.Update(cookie.Value, func(s session) session {
		s = clone(s)
		c := s.Consents["demo-a"]
		c.ExpiresAt = f.now()
		s.Consents["demo-a"] = c
		return s
	})
	status(t, f.call(t, "GET", "/verification/complete?state="+*errResult.VerificationHandle+"&code="+strings.Repeat("k", 43), nil, cookie, ""), 400)
}
func TestVerificationControlledRebindRejectsInFlightWithdrawalAndRetiresReplacement(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	handle := offer(t, f, cookie, csrf)
	verificationTransport(f, "")
	status(t, f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf), 200)
	original := f.s.gateway.Transport
	f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v2/verifications/complete" {
			f.s.sessions.Update(cookie.Value, func(s session) session { s = clone(s); retireService(&s, "demo-a"); return s })
		}
		return original.RoundTrip(r)
	})
	status(t, f.call(t, "GET", "/verification/complete?state="+handle+"&code="+strings.Repeat("k", 43), nil, cookie, ""), 303)
	if f.gatewayCalls["/internal/v1/logout"] != 1 {
		t.Fatal("abandoned replacement was not retired")
	}
	current, _ := f.s.sessions.Peek(cookie.Value)
	if _, ok := current.Consents["demo-a"]; ok {
		t.Fatal("withdrawal restored by late completion")
	}
}
func TestVerificationExpiryOffersExplicitSignInRecovery(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	_ = offer(t, f, cookie, csrf)
	f.advance(5 * time.Minute)
	w := f.call(t, "GET", "/api/v2/verifications", nil, cookie, "")
	status(t, w, 200)
	var result contracts.VerificationState
	decode(t, w, &result)
	if result.State != "expired" {
		t.Fatal("expired continuation did not offer explicit sign-in recovery:", result.State)
	}
}

// Concurrent exact-result retries must never retire the winner's live context.
func TestVerificationConcurrentRecoveryInstallsOnce(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	old, _ := f.s.sessions.Peek(cookie.Value)
	originalAttempt := pendingAttempt{Binding: old.Bindings["demo-a"], Key: "original-key", Request: "original-request", Version: 2, Generation: 3}
	f.s.sessions.Update(cookie.Value, func(s session) session {
		s = clone(s)
		s.Attempts["demo-a/cancel_request"] = originalAttempt
		s.OperationGenerations["demo-a/cancel_request"] = 3
		return s
	})
	handle := offer(t, f, cookie, csrf)
	verificationTransport(f, "unknown")
	status(t, f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf), 200)
	status(t, f.call(t, "GET", "/verification/complete?state="+handle+"&code="+strings.Repeat("k", 43), nil, cookie, ""), 303)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	original := f.s.gateway.Transport
	f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v2/verifications/recover" && calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return original.RoundTrip(r)
	})
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf) }()
	<-entered
	second := f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf)
	close(release)
	status(t, <-first, 200)
	status(t, second, 200)
	next, _ := f.s.sessions.Peek(cookie.Value)
	if next.Generation != old.Generation+1 || next.Context != strings.Repeat("n", 43) || f.gatewayCalls["/internal/v1/logout"] != 0 || calls.Load() != 1 {
		t.Fatalf("overlapping recovery must install once and leave replacement live: epoch=%d recover=%d logout=%d", next.Generation, calls.Load(), f.gatewayCalls["/internal/v1/logout"])
	}
	if next.Attempts["demo-a/cancel_request"] != originalAttempt || next.OperationGenerations["demo-a/cancel_request"] != 3 {
		t.Fatal("overlapping recovery lost canonical key/version/generation")
	}
	for path, count := range f.agencyCalls {
		if strings.Contains(path, "launch-intents") && count != 0 {
			t.Fatal("automatic business replay")
		}
	}
	if f.agencyCalls["demo-a:/federation/v2/authorize"] != 2 { // offer + fresh redecision
		t.Fatal("duplicate or missing fresh decision")
	}
}

func TestVerificationCancelSnapshotCannotOverwriteClaimedReceipt(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	handle := offer(t, f, cookie, csrf)
	verificationTransport(f, "unknown")
	status(t, f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf), 200)
	entered, release := make(chan struct{}), make(chan struct{})
	var nowCalls atomic.Int32
	// Pause the cancel's last current-consent check, after its receipt-free
	// snapshot. The callback then claims and commits; only its response is lost.
	f.s.opts.Now = func() time.Time {
		if nowCalls.Add(1) == 5 {
			close(entered)
			<-release
		}
		return f.now()
	}
	cancelled := make(chan *httptest.ResponseRecorder, 1)
	go func() { cancelled <- f.call(t, "POST", "/api/v2/verifications/cancel", nil, cookie, csrf) }()
	<-entered
	status(t, f.call(t, "GET", "/verification/complete?state="+handle+"&code="+strings.Repeat("k", 43), nil, cookie, ""), 303)
	close(release)
	status(t, <-cancelled, 400)
	v, ok := f.s.verifications.Peek(handle)
	if !ok || !v.Returned || v.Code == "" || v.State != "recovery_required" {
		t.Fatal("cancel destroyed claimed completion receipt")
	}
	status(t, f.call(t, "GET", "/api/selections", nil, cookie, ""), 409)
	status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf), 200)
}

func TestVerificationUnknownExpiryBlocksPrivateAPIsAndLateOtherServiceCache(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	handle := offer(t, f, cookie, csrf)
	verificationTransport(f, "unknown")
	status(t, f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf), 200)
	f.advance(4*time.Minute + 30*time.Second)
	// Another service's status was refreshed shortly before replacement commit.
	f.s.sessions.Update(cookie.Value, func(s session) session {
		s = clone(s)
		b := f.status
		b.ServiceId, b.Effect = "demo-b", contracts.EffectAllow
		b.CheckedAt, b.ValidUntil = f.now(), f.now().Add(2*time.Minute)
		s.Cache["demo-b"] = cachedStatus{Status: b, ExpiresAt: b.ValidUntil}
		return s
	})
	status(t, f.call(t, "GET", "/verification/complete?state="+handle+"&code="+strings.Repeat("k", 43), nil, cookie, ""), 303)
	f.advance(30 * time.Second)
	if _, ok := f.s.verifications.Peek(handle); ok {
		t.Fatal("receipt survived continuation TTL")
	}
	for _, path := range []string{"/api/selections", "/api/my-services", "/api/services/demo-b/requests/original-request"} {
		t.Run(path, func(t *testing.T) { status(t, f.call(t, "GET", path, nil, cookie, ""), 409) })
	}
	status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf), 400)
	status(t, f.call(t, "POST", "/api/consents", contracts.ConsentInput{ServiceIds: []string{"demo-a"}}, cookie, csrf), 409)
	w := f.call(t, "GET", "/api/v2/verifications", nil, cookie, "")
	status(t, w, 200)
	var state contracts.VerificationState
	decode(t, w, &state)
	if state.State != "expired" {
		t.Fatal(state.State)
	}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	status(t, f.call(t, "GET", "/api/selections", nil, cookie, ""), 409)
	status(t, f.call(t, "POST", "/api/logout", nil, cookie, csrf), 204)
	status(t, f.call(t, "GET", "/api/selections", nil, cookie, ""), 401)
}

func TestVerificationOlderCompletionCannotClearNewerBlock(t *testing.T) {
	for _, phase := range []string{"before-admission", "after-commit"} {
		t.Run(phase, func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			handle := offer(t, f, cookie, csrf)
			verificationTransport(f, "unknown")
			status(t, f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf), 200)
			status(t, f.call(t, "GET", "/verification/complete?state="+handle+"&code="+strings.Repeat("k", 43), nil, cookie, ""), 303)
			before, _ := f.s.sessions.Peek(cookie.Value)
			newer := verificationRecovery{Handle: "newer-flow", Context: before.Context, Epoch: before.Generation + 1}
			changeMarker := func() {
				f.s.sessions.Update(cookie.Value, func(s session) session { s.UnresolvedVerification = newer; return s })
			}
			original := f.s.gateway.Transport
			calls := 0
			f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/internal/v2/verifications/recover" {
					calls++
					changeMarker()
				}
				return original.RoundTrip(r)
			})
			if phase == "before-admission" {
				changeMarker()
			}
			status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf), 200)
			after, _ := f.s.sessions.Peek(cookie.Value)
			if after.UnresolvedVerification != newer || after.Context != before.Context || after.Generation != before.Generation {
				t.Fatal("older completion cleared or installed through newer block")
			}
			want := 0
			if phase == "after-commit" {
				want = 1
			}
			if calls != want || f.gatewayCalls["/internal/v1/logout"] != want {
				t.Fatal("admission called gateway or abandoned replacement not retired")
			}
			status(t, f.call(t, "GET", "/api/selections", nil, cookie, ""), 409)
		})
	}
}

func TestVerificationCancelWinsBeforeCallbackClaim(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	handle := offer(t, f, cookie, csrf)
	verificationTransport(f, "")
	status(t, f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf), 200)
	entered, release := make(chan struct{}), make(chan struct{})
	var nowCalls atomic.Int32
	// The callback has read the original record but has not claimed Returned.
	f.s.opts.Now = func() time.Time {
		if nowCalls.Add(1) == 5 {
			close(entered)
			<-release
		}
		return f.now()
	}
	returned := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		returned <- f.call(t, "GET", "/verification/complete?state="+handle+"&code="+strings.Repeat("k", 43), nil, cookie, "")
	}()
	<-entered
	status(t, f.call(t, "POST", "/api/v2/verifications/cancel", nil, cookie, csrf), 204)
	close(release)
	status(t, <-returned, 400)
	v, ok := f.s.verifications.Peek(handle)
	s, _ := f.s.sessions.Peek(cookie.Value)
	if !ok || v.State != "cancelled" || v.Code != "" || s.UnresolvedVerification != (verificationRecovery{}) {
		t.Fatal("preclaim cancellation did not preserve predecessor authority")
	}
	status(t, f.call(t, "GET", "/api/selections", nil, cookie, ""), 200)
}

func TestDashboardBlockedSiblingCannotDeliverCachedStatusAfterAuthorityLoss(t *testing.T) {
	for _, action := range []string{"unknown-verification", "recovered-before-release", "not-ready", "unchanged"} {
		t.Run(action, func(t *testing.T) {
			f := newFixture(t)
			f.s.opts.PerformanceMetrics = true
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a", "demo-b")
			handle := offer(t, f, cookie, csrf)
			verificationTransport(f, "unknown")
			status(t, f.call(t, "POST", "/api/v2/verifications/"+handle+"/begin", nil, cookie, csrf), 200)
			f.mu.Lock()
			f.status.Effect = contracts.EffectAllow
			f.status.VerificationRequirements = nil
			f.status.NextSteps = nil
			f.mu.Unlock()
			captured, ok := f.s.load(cookie.Value)
			if !ok {
				t.Fatal("missing session")
			}
			first := f.s.status(context.Background(), cookie.Value, captured, "demo-a", false)
			late := f.s.status(context.Background(), cookie.Value, captured, "demo-a", false)
			metrics := f.s.performanceSnapshot()["demo-a"]
			if first.State != contracts.ServiceStateActive || late.State != contracts.ServiceStateActive || metrics.CacheMisses != 2 || metrics.FetchExecutions != 1 {
				t.Fatalf("inside-flight cache reuse was not exercised: %+v", metrics)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var firstSibling atomic.Bool
			original := f.s.agencies["demo-b"].client.Transport
			f.s.agencies["demo-b"].client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "/access-status:batch") && firstSibling.CompareAndSwap(false, true) {
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
				}
				return original.RoundTrip(r)
			})}
			result := make(chan *httptest.ResponseRecorder, 1)
			go func() { result <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("sibling request did not block")
			}
			switch action {
			case "unknown-verification", "recovered-before-release":
				status(t, f.call(t, "GET", "/verification/complete?state="+handle+"&code="+strings.Repeat("k", 43), nil, cookie, ""), 303)
				current, ok := f.s.load(cookie.Value)
				if !ok || current.UnresolvedVerification == (verificationRecovery{}) || current.Generation != captured.Generation {
					t.Fatal("unknown completion did not retain predecessor block")
				}
				if action == "recovered-before-release" {
					status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf), 200)
					rebound, ok := f.s.load(cookie.Value)
					if !ok || rebound.UnresolvedVerification != (verificationRecovery{}) || rebound.Generation != captured.Generation+1 {
						t.Fatal("recovery did not rebind")
					}
				}
			case "not-ready":
				f.s.ready.Store(false)
			}
			close(release)
			var response *httptest.ResponseRecorder
			select {
			case response = <-result:
			case <-time.After(3 * time.Second):
				t.Fatal("dashboard did not finish")
			}
			switch action {
			case "unknown-verification":
				status(t, response, 409)
				if strings.Contains(response.Body.String(), "current_grant") || strings.Contains(response.Body.String(), "demo-a") {
					t.Fatal("cached private status escaped recovery block")
				}
				status(t, f.call(t, "POST", "/api/v2/verifications/recover", nil, cookie, csrf), 200)
				after, ok := f.s.load(cookie.Value)
				if !ok || after.UnresolvedVerification != (verificationRecovery{}) || after.Generation != captured.Generation+1 {
					t.Fatal("recovery did not rebind session")
				}
				status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
			case "recovered-before-release":
				status(t, response, 200)
				var dashboard contracts.Dashboard
				decode(t, response, &dashboard)
				if len(dashboard.Statuses) != 0 {
					t.Fatal("prior generation status survived recovery")
				}
				status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
			case "not-ready":
				status(t, response, 503)
			case "unchanged":
				status(t, response, 200)
				var dashboard contracts.Dashboard
				decode(t, response, &dashboard)
				if len(dashboard.Statuses) != 2 {
					t.Fatalf("valid dashboard lost statuses: %d", len(dashboard.Statuses))
				}
			}
		})
	}
}
