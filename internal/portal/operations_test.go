package portal

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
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

func TestInformationStartRejectsEvidenceAndUnavailableCapability(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	path := "/api/v2/services/demo-a/requests/" + strings.Repeat("r", 32) + "/information"
	status(t, f.call(t, "POST", path, map[string]any{"confirmed": true, "expected_version": 2}, cookie, csrf), 404)
	f.s.opts.InformationResponse = true
	for _, field := range []string{"evidence", "attachment", "notes", "response"} {
		status(t, f.call(t, "POST", path, map[string]any{"confirmed": true, "expected_version": 2, field: "secret"}, cookie, csrf), 400)
	}
	if f.count("demo-a") != 0 {
		t.Fatal("invalid body reached agency")
	}
}

func TestInformationHandoffIsSessionAndConsentBound(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	id := strings.Repeat("r", 32)
	path := "/api/v2/services/demo-a/requests/" + id + "/information"
	w := f.call(t, "POST", path, contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf)
	status(t, w, 200)
	var result contracts.Launch
	decode(t, w, &result)
	u, err := url.Parse(result.Url)
	if err != nil {
		t.Fatal(err)
	}
	first := f.call(t, "GET", u.RequestURI(), nil, cookie, "")
	status(t, first, 303)
	target, err := url.Parse(first.Header().Get("Location"))
	if err != nil || target.Path != "/information/start" {
		t.Fatalf("first redirect: %s %v", first.Header().Get("Location"), err)
	}
	callback := "/information/complete?" + url.Values{"state": {target.Query().Get("state")}, "service_id": {"demo-a"}, "challenge": {strings.Repeat("A", 43)}}.Encode()
	done := f.call(t, "GET", callback, nil, cookie, "")
	status(t, done, 303)
	loc, err := url.Parse(done.Header().Get("Location"))
	if err != nil || loc.Path != "/information/complete" {
		t.Fatalf("agency redirect: %s %v", done.Header().Get("Location"), err)
	}
	status(t, f.call(t, "GET", callback, nil, cookie, ""), 400)
}

func TestInformationHandoffWithdrawalRetiresPendingState(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	id := strings.Repeat("r", 32)
	path := "/api/v2/services/demo-a/requests/" + id + "/information"
	w := f.call(t, "POST", path, contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf)
	status(t, w, 200)
	var result contracts.Launch
	decode(t, w, &result)
	u, _ := url.Parse(result.Url)
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	status(t, f.call(t, "GET", u.RequestURI(), nil, cookie, ""), 400)
}

func TestVersionedRequestReadShowsSanitizedInformationState(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	id := strings.Repeat("r", 32)
	w := f.call(t, "GET", "/api/v2/services/demo-a/requests/"+id, nil, cookie, "")
	status(t, w, 200)
	var got contracts.AccessRequestV2
	decode(t, w, &got)
	if got.Id != id || got.State != "information_required" || got.Version != 2 {
		t.Fatalf("v2 view: %+v", got)
	}
}

func TestVersionedCancellationRequiresVersionAndKey(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	id := strings.Repeat("r", 32)
	path := "/api/v2/services/demo-a/requests/" + id
	status(t, f.call(t, "DELETE", path, map[string]any{"expected_version": 2}, cookie, csrf), 400)
	w := f.headers(t, "DELETE", path, map[string]any{"expected_version": 2}, cookie, csrf, map[string]string{"Idempotency-Key": strings.Repeat("k", 32)})
	status(t, w, 200)
	var got contracts.AccessRequestV2
	decode(t, w, &got)
	if got.State != "cancelled" || got.Version != 3 {
		t.Fatalf("cancel: %+v", got)
	}
}

func TestInformationHandoffDenialAndExpiry(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	path := "/api/v2/services/demo-a/requests/" + strings.Repeat("r", 32) + "/information"
	reqs := []contracts.VerificationRequirement{{Kind: contracts.AuthenticationAssurance}}
	steps := []contracts.NextStep{{Kind: contracts.ContactAgency}}
	f.status.Effect = contracts.EffectAssuranceRequired
	f.status.AllowedActions = []string{}
	f.status.VerificationRequirements = &reqs
	f.status.NextSteps = &steps
	w := f.call(t, "POST", path, contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf)
	status(t, w, 403)
	if !strings.Contains(w.Body.String(), "assurance_required") {
		t.Fatalf("missing safe assurance message: %s", w.Body)
	}
	f.status.Effect = contracts.EffectDeny
	f.status.VerificationRequirements = nil
	f.status.NextSteps = nil
	status(t, f.call(t, "POST", path, contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf), 403)
	f.status.Effect = contracts.EffectAllow
	status(t, f.call(t, "POST", path, contracts.InformationStartInput{Confirmed: false, ExpectedVersion: 2}, cookie, csrf), 400)
	w = f.call(t, "POST", path, contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf)
	status(t, w, 200)
	var launch contracts.Launch
	decode(t, w, &launch)
	u, _ := url.Parse(launch.Url)
	token := u.Query().Get("intent")
	callback := "/information/complete?" + url.Values{"state": {token}, "service_id": {"demo-a"}, "challenge": {strings.Repeat("A", 43)}}.Encode()
	status(t, f.call(t, "GET", callback, nil, cookie, ""), 400)
	f.advance(31 * time.Second)
	status(t, f.call(t, "GET", u.RequestURI(), nil, cookie, ""), 400)
}

func TestLateInformationIntentCannotSurviveWithdrawal(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	id := strings.Repeat("r", 32)
	start := f.call(t, "POST", "/api/v2/services/demo-a/requests/"+id+"/information", contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf)
	status(t, start, 200)
	var launch contracts.Launch
	decode(t, start, &launch)
	u, _ := url.Parse(launch.Url)
	first := f.call(t, "GET", u.RequestURI(), nil, cookie, "")
	status(t, first, 303)
	target, _ := url.Parse(first.Header().Get("Location"))
	f.block = make(chan struct{})
	release := sync.OnceFunc(func() { close(f.block) })
	defer release()
	f.entered = make(chan struct{}, 1)
	callback := "/information/complete?" + url.Values{"state": {target.Query().Get("state")}, "service_id": {"demo-a"}, "challenge": {strings.Repeat("A", 43)}}.Encode()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", callback, nil, cookie, "") }()
	select {
	case <-f.entered:
	case <-time.After(time.Second):
		t.Fatal("intent call did not start")
	}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	release()
	result := <-done
	status(t, result, 403)
	if result.Header().Get("Location") != "" {
		t.Fatal("late response restored handoff")
	}
}

func TestInformationHandoffRejectsFutureAgencyDecision(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	f.status.CheckedAt = f.now().Add(time.Minute)
	f.status.ValidUntil = f.now().Add(2 * time.Minute)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	path := "/api/v2/services/demo-a/requests/" + strings.Repeat("r", 32) + "/information"
	status(t, f.call(t, "POST", path, contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf), 503)
}

func TestInformationFeatureCannotStartWithoutV2(t *testing.T) {
	f := newFixture(t)
	opts := f.s.opts
	opts.InformationResponse = true
	opts.FederationV2 = false
	if _, err := New(opts); err == nil {
		t.Fatal("information feature without v2 accepted")
	}
}

func TestVersionedReadSharesCompositionDeadline(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	remaining := make(chan time.Duration, 1)
	f.s.agencies["demo-a"].client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/federation/v2/authorize" {
			select {
			case <-time.After(1300 * time.Millisecond):
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return f.transport(r)
		}
		if strings.HasPrefix(r.URL.Path, "/federation/v2/access-requests/") {
			deadline, ok := r.Context().Deadline()
			if !ok {
				return nil, errors.New("missing deadline")
			}
			remaining <- time.Until(deadline)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return f.transport(r)
	})}
	start := time.Now()
	w := f.call(t, "GET", "/api/v2/services/demo-a/requests/"+strings.Repeat("r", 32), nil, cookie, "")
	elapsed := time.Since(start)
	status(t, w, 503)
	if elapsed > 3800*time.Millisecond {
		t.Fatalf("composition exceeded 3 seconds: %s", elapsed)
	}
	select {
	case left := <-remaining:
		if left > 1900*time.Millisecond || left <= 0 {
			t.Fatalf("second call did not inherit remaining budget: %s", left)
		}
	default:
		t.Fatal("second call not reached")
	}
}

func TestSequentialOperationsUseRemainingCompositionBudget(t *testing.T) {
	for _, kind := range []string{"cancel", "complete", "legacy-read"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			f.s.opts.InformationResponse = true
			f.s.opts.FederationV2 = true
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			id := strings.Repeat("r", 32)
			path := "/api/v2/services/demo-a/requests/" + id
			method := "DELETE"
			var body any = map[string]any{"expected_version": 2}
			headers := map[string]string{"Idempotency-Key": strings.Repeat("k", 32)}
			if kind == "legacy-read" {
				path = "/api/services/demo-a/requests/" + id
				method = "GET"
				body = nil
				headers = nil
			}
			if kind == "complete" {
				w := f.call(t, "POST", path+"/information", contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf)
				status(t, w, 200)
				var launch contracts.Launch
				decode(t, w, &launch)
				u, _ := url.Parse(launch.Url)
				first := f.call(t, "GET", u.RequestURI(), nil, cookie, "")
				status(t, first, 303)
				target, _ := url.Parse(first.Header().Get("Location"))
				path = "/information/complete?" + url.Values{"state": {target.Query().Get("state")}, "service_id": {"demo-a"}, "challenge": {strings.Repeat("A", 43)}}.Encode()
				method = "GET"
				body = nil
				headers = nil
			}
			remaining := make(chan time.Duration, 1)
			f.s.agencies["demo-a"].client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/federation/v2/authorize" {
					select {
					case <-time.After(1300 * time.Millisecond):
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
					return f.transport(r)
				}
				deadline, ok := r.Context().Deadline()
				if !ok {
					t.Error("missing deadline")
				}
				remaining <- time.Until(deadline)
				return nil, context.Canceled
			})}
			w := f.headers(t, method, path, body, cookie, csrf, headers)
			status(t, w, 503)
			select {
			case d := <-remaining:
				if d > 1900*time.Millisecond || d <= 0 {
					t.Fatalf("second call deadline: %s", d)
				}
			default:
				t.Fatal("second call not made")
			}
		})
	}
}

func TestCompositionHonorsCallerCancellation(t *testing.T) {
	f := newFixture(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	entered := make(chan struct{})
	f.s.agencies["demo-a"].client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/federation/v2/access-requests/") {
			close(entered)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return f.transport(r)
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("GET", "https://portal.example/api/v2/services/demo-a/requests/"+strings.Repeat("r", 32), nil).WithContext(ctx)
	r.AddCookie(cookie)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { w := httptest.NewRecorder(); f.s.Handler().ServeHTTP(w, r); done <- w }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("agency call not reached")
	}
	cancel()
	select {
	case w := <-done:
		status(t, w, 503)
	case <-time.After(time.Second):
		t.Fatal("caller cancellation did not stop agency call")
	}
}
