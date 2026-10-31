package portal

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/contracts"
)

func TestMutationRequiresCSRFOriginAndExplicitConsent(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	input := contracts.ConsentInput{ServiceIds: []string{"demo-a"}, Purpose: "status"}
	status(t, f.call(t, "POST", "/api/consents", input, nil, csrf), 401)
	status(t, f.call(t, "POST", "/api/consents", input, cookie, ""), 403)
	status(t, f.headers(t, "POST", "/api/consents", input, cookie, csrf, map[string]string{"Origin": "https://attacker.example"}), 403)
	for _, bad := range []any{map[string]any{"service_ids": []string{"demo-a"}, "purpose": "status", "sub": "private"}, contracts.ConsentInput{ServiceIds: []string{}, Purpose: "status"}, contracts.ConsentInput{ServiceIds: []string{"demo-a", "demo-a"}, Purpose: "status"}, contracts.ConsentInput{ServiceIds: []string{"unknown"}, Purpose: "status"}, contracts.ConsentInput{ServiceIds: []string{"demo-a"}, Purpose: "launch"}} {
		status(t, f.call(t, "POST", "/api/consents", bad, cookie, csrf), 400)
	}
	status(t, f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: "launch"}, cookie, csrf), 403)
	if f.count("demo-a") != 0 {
		t.Fatal("invalid/unconsented input called agency")
	}
}

func TestRequestOperationsPreserveIdempotencyAndOwnedReference(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	input := contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}
	status(t, f.call(t, "POST", "/api/services/demo-a/requests", input, cookie, csrf), 400)
	status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: false, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": strings.Repeat("k", 32)}), 400)
	for range 2 {
		w := f.headers(t, "POST", "/api/services/demo-a/requests", input, cookie, csrf, map[string]string{"Idempotency-Key": strings.Repeat("k", 32)})
		status(t, w, 200)
		var result contracts.AccessRequest
		decode(t, w, &result)
		if result.State != "pending" {
			t.Fatal("request was not agency-owned pending state")
		}
	}
	f.mu.Lock()
	last := f.last
	f.mu.Unlock()
	if last.IdempotencyKey == nil || *last.IdempotencyKey != strings.Repeat("k", 32) || last.Confirmed == nil || !*last.Confirmed {
		t.Fatal("operation confirmation/idempotency key changed")
	}
	id := strings.Repeat("r", 32)
	w := f.call(t, "GET", "/api/services/demo-a/requests/"+id, nil, cookie, "")
	status(t, w, 200)
	f.mu.Lock()
	last = f.last
	f.mu.Unlock()
	if last.RequestId == nil || *last.RequestId != id || last.Action != "read_request" {
		t.Fatal("read did not bind exact owned request")
	}
	w = f.call(t, "DELETE", "/api/services/demo-a/requests/"+id, nil, cookie, csrf)
	status(t, w, 200)
	var result contracts.AccessRequest
	decode(t, w, &result)
	if result.State != "cancelled" {
		t.Fatal("cancel response ignored agency state")
	}
	status(t, f.call(t, "GET", "/api/services/demo-a/requests/short", nil, cookie, ""), 400)
	status(t, f.call(t, "GET", "/api/services/unknown/requests/"+id, nil, cookie, ""), 404)
}

func TestLaunchUsesFreshAuthorizationAndBrowserBoundSingleUseHandoff(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	w := f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: "launch"}, cookie, csrf)
	status(t, w, 200)
	var result contracts.Launch
	decode(t, w, &result)
	start, err := url.Parse(result.Url)
	must(t, err)
	if start.Host != "portal.example" || start.Path != "/launch/demo-a" || start.Query().Get("intent") == "" {
		t.Fatal("launch did not remain on portal allowlist")
	}
	status(t, f.call(t, "GET", start.RequestURI(), nil, nil, ""), 401)
	w = f.call(t, "GET", start.RequestURI(), nil, cookie, "")
	status(t, w, 303)
	agency, err := url.Parse(w.Header().Get("Location"))
	must(t, err)
	state := agency.Query().Get("state")
	if agency.Host != "agency-a.example" || agency.Path != "/launch/start" || state == "" {
		t.Fatal("agency start destination changed")
	}
	status(t, f.call(t, "GET", start.RequestURI(), nil, cookie, ""), 400)
	challenge := hash("agency-browser-secret")
	complete := "/launch/complete?service_id=demo-a&state=" + url.QueryEscape(state) + "&challenge=" + challenge
	status(t, f.call(t, "GET", strings.Replace(complete, "demo-a", "demo-b", 1), nil, cookie, ""), 400)
	status(t, f.call(t, "GET", strings.Replace(complete, challenge, "invalid", 1), nil, cookie, ""), 400)
	w = f.call(t, "GET", complete, nil, cookie, "")
	status(t, w, 303)
	destination, err := url.Parse(w.Header().Get("Location"))
	must(t, err)
	if destination.Host != "agency-a.example" || destination.Path != "/launch/complete" || destination.Query().Get("code") != strings.Repeat("i", 43) {
		t.Fatal("unapproved completion destination")
	}
	f.mu.Lock()
	last := f.last
	authorizeCount := f.agencyCalls["demo-a:/federation/v1/authorize"]
	f.mu.Unlock()
	if authorizeCount != 1 || last.BrowserChallenge == nil || *last.BrowserChallenge != challenge || last.Action != "launch" {
		t.Fatal("launch bypassed fresh decision or browser challenge")
	}
	status(t, f.call(t, "GET", complete, nil, cookie, ""), 400)
}

func TestCachedActiveTileCannotLaunchAfterAgencyRevocation(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	f.mu.Lock()
	f.status.Effect = contracts.EffectDeny
	f.status.AllowedActions = []string{}
	f.mu.Unlock()
	status(t, f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: "launch"}, cookie, csrf), 403)
	if f.s.launches.Len() != 0 {
		t.Fatal("revoked agency grant created launch intent")
	}
}

func TestLaunchExpiryAndConsentGenerationPreventReplay(t *testing.T) {
	for _, kind := range []string{"expiry", "withdraw", "other-browser"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			w := f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: "launch"}, cookie, csrf)
			status(t, w, 200)
			var result contracts.Launch
			decode(t, w, &result)
			u, err := url.Parse(result.Url)
			must(t, err)
			switch kind {
			case "expiry":
				f.advance(30 * time.Second)
			case "withdraw":
				status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
			case "other-browser":
				cookie, _ = f.loggedIn(t)
			}
			want := 400
			if kind == "other-browser" {
				want = 400
			}
			status(t, f.call(t, "GET", u.RequestURI(), nil, cookie, ""), want)
		})
	}
}

func TestLogoutClearsSessionAndCallsGateway(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	w := f.call(t, "POST", "/api/logout", nil, cookie, csrf)
	status(t, w, 204)
	expired := false
	for _, c := range w.Result().Cookies() {
		if c.Name == "cax_session" && c.MaxAge < 0 {
			expired = true
		}
	}
	if !expired {
		t.Fatal("session cookie not expired")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 401)
	f.mu.Lock()
	calls := f.gatewayCalls["/internal/v1/logout"]
	f.mu.Unlock()
	if calls != 1 {
		t.Fatal("gateway root context was not revoked")
	}
	w = f.call(t, "GET", "/api/session", nil, cookie, "")
	var session contracts.Session
	decode(t, w, &session)
	if session.Authenticated {
		t.Fatal("logout restored session")
	}
}

func TestFailedGatewayLogoutRetainsTheBrowserForRevocationRetry(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	original := f.s.gateway
	f.s.gateway = fixedClient(503, "private failure")
	w := f.call(t, "POST", "/api/logout", nil, cookie, csrf)
	status(t, w, 503)
	for _, expired := range w.Result().Cookies() {
		if expired.Name == "cax_session" && expired.MaxAge < 0 {
			t.Fatal("failed remote revocation erased the browser's ability to retry")
		}
	}
	w = f.call(t, "GET", "/api/session", nil, cookie, "")
	var session contracts.Session
	decode(t, w, &session)
	if !session.Authenticated || session.CsrfToken != csrf {
		t.Fatal("failed remote revocation erased retryable portal state")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 403)
	status(t, f.call(t, "POST", "/api/consents", contracts.ConsentInput{ServiceIds: []string{"demo-a"}, Purpose: "status"}, cookie, csrf), 403)
	f.s.gateway = original
	status(t, f.call(t, "POST", "/api/logout", nil, cookie, csrf), 204)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 401)
}
