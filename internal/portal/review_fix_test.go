package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
)

func TestRetryCanonicalKeySurvivesTwoResponseLosses(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "creation", true: "cancellation"}[cancel], func(t *testing.T) {
			f := newFixture(t)
			f.s.opts.FederationV2 = cancel
			f.s.opts.InformationResponse = cancel
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			original := f.s.agencies["demo-a"].client.Transport
			var keys []string
			var versions []int64
			f.s.agencies["demo-a"].client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "/access-requests") {
					data, _ := io.ReadAll(r.Body)
					var in federation.AgencyRequest
					_ = json.Unmarshal(data, &in)
					keys = append(keys, *in.IdempotencyKey)
					if in.ExpectedVersion != nil {
						versions = append(versions, *in.ExpectedVersion)
					}
					if len(keys) == 1 {
						return nil, context.DeadlineExceeded
					}
					r.Body = io.NopCloser(bytes.NewReader(data))
				}
				return original.RoundTrip(r)
			})
			for i, key := range []string{"original-client-key", "reloaded-client-key", "reloaded-client-key", "another-reload-key"} {
				method, path := "POST", "/api/services/demo-a/requests"
				var body any = contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}
				if cancel {
					method = "DELETE"
					path = "/api/v2/services/demo-a/requests/" + strings.Repeat("r", 32)
					body = contracts.VersionPrecondition{ExpectedVersion: int64(2 + i)}
				}
				headers := map[string]string{"Idempotency-Key": key, "X-CAX-Operation-Intent": "retry", "X-CAX-Operation-Generation": "1"}
				if i == 0 {
					headers["X-CAX-Operation-Intent"] = "new"
					headers["X-CAX-Operation-Generation"] = "0"
				}
				w := f.headers(t, method, path, body, cookie, csrf, headers)
				if i == 0 {
					status(t, w, 503)
				} else {
					status(t, w, 200)
				}
				// Browser does not receive the successful second response; another reload/retry follows.
			}
			for _, key := range keys {
				if key != "original-client-key" {
					t.Fatalf("response loss created a new operation: %v", keys)
				}
			}
			for _, version := range versions {
				if version != 2 {
					t.Fatalf("response loss replaced original version: %v", versions)
				}
			}
		})
	}
}

func TestDefinitiveGatewayExpiryClearsMatchingPortalSession(t *testing.T) {
	for _, retire := range []bool{false, true} {
		t.Run(map[bool]string{false: "activation", true: "retirement"}[retire], func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-b")
			original := f.s.gateway.Transport
			f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/internal/v1/consents" {
					return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
				}
				return original.RoundTrip(r)
			})
			if retire {
				status(t, f.call(t, "DELETE", "/api/consents/demo-b", nil, cookie, csrf), 401)
			} else {
				status(t, f.call(t, "POST", "/api/consents", contracts.ConsentInput{ServiceIds: []string{"demo-a"}, Purpose: "status"}, cookie, csrf), 401)
			}
			var session contracts.Session
			decode(t, f.call(t, "GET", "/api/session", nil, cookie, ""), &session)
			if session.Authenticated {
				t.Fatal("expired gateway parent left a restorable portal session")
			}
			status(t, f.call(t, "GET", "/api/selections", nil, cookie, ""), 401)
		})
	}
}

func TestOperationGenerationSeparatesConfirmationFromRetry(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	call := func(key, intent, generation string, want int) {
		t.Helper()
		status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": key, "X-CAX-Operation-Intent": intent, "X-CAX-Operation-Generation": generation}), want)
	}
	call("initial-request-key", "new", "0", 200)
	call("initial-request-key", "new", "0", 200)
	call("initial-request-key", "", "", 200)
	call("legacy-new-alias-key", "", "", 403)
	call("reload-browser-key", "retry", "1", 200)
	call("initial-request-key", "new", "1", 403)
	call("explicit-next-key", "new", "1", 200)
	f.mu.Lock()
	before := len(f.agencyCalls)
	calls := f.agencyCalls["demo-a:/federation/v1/access-requests"]
	f.mu.Unlock()
	call("reload-browser-key", "retry", "1", 403)
	call("initial-request-key", "", "", 403)
	call("initial-request-key", "new", "0", 403)
	call("malformed-protocol", "new", "01", 400)
	call("malformed-protocol", "other", "2", 400)
	f.mu.Lock()
	if f.agencyCalls["demo-a:/federation/v1/access-requests"] != calls || len(f.agencyCalls) != before {
		t.Fatal("stale retry became a new mutation")
	}
	f.mu.Unlock()
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	f.consent(t, cookie, csrf, "demo-a")
	call("old-first-confirmation", "new", "0", 403)
	call("new-consent-request", "new", "3", 200)
}

func TestDelayedFirstConfirmationCannotMatchReconnectedConsent(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	f.consent(t, cookie, csrf, "demo-a")
	status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": "delayed-first-key", "X-CAX-Operation-Intent": "new", "X-CAX-Operation-Generation": "0"}), 403)
	// Legacy key changes cannot bypass the retained generation tombstone either.
	status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": "delayed-first-key"}), 403)
	if f.count("demo-a") != 0 {
		t.Fatal("delayed operation called agency")
	}
}

func TestGatewayExpiryResponseCannotDeleteReplacementContext(t *testing.T) {
	for _, path := range []string{"activation", "retirement", "assertion"} {
		t.Run(path, func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-b")
			original := f.s.gateway.Transport
			f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/internal/v1/consents" || r.URL.Path == "/internal/v1/assertions" {
					f.s.sessions.Update(cookie.Value, func(current session) session {
						current = clone(current)
						current.Context = "replacement-context"
						current.Generation++
						return current
					})
					return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
				}
				return original.RoundTrip(r)
			})
			switch path {
			case "activation":
				status(t, f.call(t, "POST", "/api/consents", contracts.ConsentInput{ServiceIds: []string{"demo-a"}, Purpose: "status"}, cookie, csrf), 401)
			case "retirement":
				status(t, f.call(t, "DELETE", "/api/consents/demo-b", nil, cookie, csrf), 401)
			case "assertion":
				status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
			}
			current, ok := f.s.load(cookie.Value)
			if !ok || current.Context != "replacement-context" {
				t.Fatal("old 401 deleted replacement context")
			}
		})
	}
}

func TestRejectedCancellationPreservesRetryAndAllowsNewConfirmation(t *testing.T) {
	f := newFixture(t)
	f.s.opts.FederationV2, f.s.opts.InformationResponse = true, true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	original := f.s.agencies["demo-a"].client.Transport
	var keys []string
	var versions []int64
	f.s.agencies["demo-a"].client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			data, _ := io.ReadAll(r.Body)
			var in federation.AgencyRequest
			_ = json.Unmarshal(data, &in)
			keys = append(keys, *in.IdempotencyKey)
			versions = append(versions, *in.ExpectedVersion)
			if *in.ExpectedVersion == 2 {
				return &http.Response{StatusCode: 409, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		return original.RoundTrip(r)
	})
	call := func(key, intent, generation string, version int64, want int) {
		t.Helper()
		status(t, f.headers(t, "DELETE", "/api/v2/services/demo-a/requests/"+strings.Repeat("r", 32), contracts.VersionPrecondition{ExpectedVersion: version}, cookie, csrf, map[string]string{"Idempotency-Key": key, "X-CAX-Operation-Intent": intent, "X-CAX-Operation-Generation": generation}), want)
	}
	call("original-cancel-key", "new", "0", 2, 409)
	// Treat that response as lost. A reloaded retry still addresses version 2.
	call("reloaded-cancel-key", "retry", "1", 3, 409)
	call("confirmed-cancel-key", "new", "1", 3, 200)
	call("reloaded-cancel-key", "retry", "1", 3, 403)
	if len(keys) != 3 || keys[0] != keys[1] || keys[2] == keys[0] || versions[0] != 2 || versions[1] != 2 || versions[2] != 3 {
		t.Fatalf("conflict changed retry identity or blocked new confirmation: keys=%v versions=%v", keys, versions)
	}
}
