package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWithdrawALeavesBInFlightAndConsentValid(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	f.block = make(chan struct{})
	f.entered = make(chan struct{}, 2)
	release := sync.OnceFunc(func() { close(f.block) })
	defer release()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	for i := 0; i < 2; i++ {
		select {
		case <-f.entered:
		case <-time.After(time.Second):
			t.Fatal("status did not start")
		}
	}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	release()
	w := <-done
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].ServiceId != "demo-b" || dashboard.Statuses[0].State != "active" {
		t.Fatalf("withdrawing A discarded B's live result: %+v", dashboard.Statuses)
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	if f.count("demo-b") != 1 {
		t.Fatal("withdrawing A invalidated B's cache")
	}
}

func TestUnknownWithdrawalRetainsTombstoneAndBlocksReconnect(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	original := f.s.gateway.Transport
	f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v1/consents" {
			return nil, context.DeadlineExceeded
		}
		return original.RoundTrip(r)
	})
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 503)
	before, _ := f.s.load(cookie.Value)
	status(t, f.call(t, "POST", "/api/consents", contracts.ConsentInput{ServiceIds: []string{"demo-a"}, Purpose: "status"}, cookie, csrf), 409)
	w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].ServiceId != "demo-b" || f.count("demo-a") != 0 {
		t.Fatal("unknown withdrawal restored A or affected B")
	}
	f.s.gateway.Transport = original
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	retired, _ := f.s.load(cookie.Value)
	if retired.Bindings["demo-a"] != before.Bindings["demo-a"] {
		t.Fatal("withdrawal retry changed tombstone")
	}
	f.consent(t, cookie, csrf, "demo-a")
	reconnected, _ := f.s.load(cookie.Value)
	if reconnected.Bindings["demo-a"].Generation <= retired.Bindings["demo-a"].Generation || reconnected.Generation != before.Generation || reconnected.Bindings["demo-b"] != before.Bindings["demo-b"] {
		t.Fatal("generation reuse or cross-service invalidation")
	}
}

func TestRequestInvalidatesOnlyServiceDataNotConsent(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	before, _ := f.s.load(cookie.Value)
	status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": "fresh-logical-request"}), 200)
	after, _ := f.s.load(cookie.Value)
	if after.Generation != before.Generation || after.Bindings["demo-a"] != before.Bindings["demo-a"] || after.Revisions["demo-a"] <= before.Revisions["demo-a"] || after.Revisions["demo-b"] != before.Revisions["demo-b"] {
		t.Fatal("data mutation changed consent authority or unrelated data")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	if f.count("demo-a") != 2 || f.count("demo-b") != 1 {
		t.Fatal("data invalidation crossed service boundary")
	}
}

func TestLateActivationCannotRestoreWithdrawnConsent(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	original := f.s.gateway.Transport
	entered, release := make(chan struct{}), make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()
	f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v1/consents" {
			var envelope federation.Envelope
			if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
				return nil, err
			}
			var update federation.ConsentUpdate
			if err := trust.Verify(envelope.Payload, &f.cax.Signing.PublicKey, "cax-consent-update+jws", &update); err != nil {
				return nil, err
			}
			if update.Active {
				close(entered)
				select {
				case <-release:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			w := httptest.NewRecorder()
			w.WriteHeader(204)
			return w.Result(), nil
		}
		return original.RoundTrip(r)
	})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- f.call(t, "POST", "/api/consents", contracts.ConsentInput{ServiceIds: []string{"demo-a"}, Purpose: "status"}, cookie, csrf)
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("activation did not start")
	}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	releaseOnce()
	status(t, <-done, 403)
	state, _ := f.s.load(cookie.Value)
	if len(state.Consents) != 0 || len(state.PendingConsents) != 0 || state.Bindings["demo-a"].Generation != 2 {
		t.Fatal("late activation restored private consent")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	if f.count("demo-a") != 0 {
		t.Fatal("unconsented service called")
	}
}

func TestSessionSelectionOwnershipSurvivesReloadAndOverlapRemoval(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.s.opts.Catalog.Bundles = []contracts.Bundle{{Id: "one", ServiceIds: []string{"demo-a", "demo-b"}}, {Id: "two", ServiceIds: []string{"demo-a"}}}
	save := func(rev int, bundles map[string][]string, manual []string) {
		t.Helper()
		status(t, f.call(t, "PUT", "/api/selections", map[string]any{"expected_revision": rev, "bundles": bundles, "manual_service_ids": manual}, cookie, csrf), 200)
	}
	save(0, map[string][]string{"one": {"demo-a"}, "two": {"demo-a"}}, []string{"demo-b"})
	if f.count("demo-a") != 0 {
		t.Fatal("choice activated service")
	}
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	before, _ := f.s.load(cookie.Value)
	w := f.call(t, "GET", "/api/selections", nil, cookie, "")
	status(t, w, 200)
	var snapshot map[string]any
	decode(t, w, &snapshot)
	if len(snapshot["connected_service_ids"].([]any)) != 2 {
		t.Fatal("reload lost explicit consents")
	}
	save(int(before.SelectionRevision), map[string][]string{"two": {"demo-a"}}, []string{"demo-b"})
	after, _ := f.s.load(cookie.Value)
	if len(after.Consents) != 2 || after.Consents["demo-a"] != before.Consents["demo-a"] {
		t.Fatal("overlap removal renewed or withdrew shared consent")
	}
	save(int(after.SelectionRevision), map[string][]string{}, []string{"demo-b"})
	after, _ = f.s.load(cookie.Value)
	if len(after.Consents) != 1 || after.Consents["demo-b"] != before.Consents["demo-b"] {
		t.Fatal("last bundle removal lost manual owner")
	}
	status(t, f.call(t, "PUT", "/api/selections", map[string]any{"expected_revision": 1, "bundles": map[string][]string{}, "manual_service_ids": []string{}}, cookie, csrf), 409)
}

func TestUnknownOperationRetainsOriginalServerScopedKeyAcrossReload(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	original := f.s.agencies["demo-a"].client.Transport
	attempts := 0
	keys := []string{}
	f.s.agencies["demo-a"].client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/federation/v1/access-requests" {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			var in federation.AgencyRequest
			_ = json.Unmarshal(data, &in)
			keys = append(keys, *in.IdempotencyKey)
			attempts++
			if attempts == 1 {
				return nil, context.DeadlineExceeded
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		return original.RoundTrip(r)
	})
	call := func(key, intent, generation string) *httptest.ResponseRecorder {
		return f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": key, "X-CAX-Operation-Intent": intent, "X-CAX-Operation-Generation": generation})
	}
	status(t, call("original-request-key", "new", "0"), 503)
	status(t, f.call(t, "GET", "/api/selections", nil, cookie, ""), 200)
	status(t, call("new-browser-page-key", "retry", "1"), 200)
	if len(keys) != 2 || keys[0] != keys[1] {
		t.Fatal("unknown outcome changed logical key after reload")
	}
	status(t, call("new-confirmed-request", "new", "1"), 200)
	if keys[2] == keys[0] {
		t.Fatal("known completed attempt retained old logical key")
	}
}

func TestMutationALeavesBInFlightAndRejectsLateAStatus(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	before, _ := f.s.load(cookie.Value)
	f.block = make(chan struct{})
	f.entered = make(chan struct{}, 2)
	release := sync.OnceFunc(func() { close(f.block) })
	defer release()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	for i := 0; i < 2; i++ {
		select {
		case <-f.entered:
		case <-time.After(time.Second):
			t.Fatal("status did not start")
		}
	}
	status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": "mutation-original-key"}), 200)
	f.mu.Lock()
	f.status.State = contracts.ServiceStatePending
	f.status.Effect = contracts.EffectDeny
	f.mu.Unlock()
	release()
	w := <-done
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 2 || dashboard.Statuses[0].ServiceId != "demo-a" || dashboard.Statuses[0].State != "pending" || dashboard.Statuses[1].ServiceId != "demo-b" || dashboard.Statuses[1].State != "active" {
		t.Fatal("mutation did not refresh A while preserving B")
	}
	after, _ := f.s.load(cookie.Value)
	if cached, ok := after.Cache["demo-a"]; !ok || cached.Status.State != "pending" {
		t.Fatal("A cache retained the pre-mutation status")
	}
	if after.Generation != before.Generation || after.Bindings["demo-a"] != before.Bindings["demo-a"] || after.Bindings["demo-b"] != before.Bindings["demo-b"] {
		t.Fatal("data changed consent authority")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	if f.count("demo-a") != 2 || f.count("demo-b") != 1 {
		t.Fatal("revision invalidation affected unrelated cache")
	}
}

func TestHandoffsBindServiceConsentAcrossDisconnectReconnect(t *testing.T) {
	for _, information := range []bool{false, true} {
		t.Run(fmt.Sprint(information), func(t *testing.T) {
			f := newFixture(t)
			f.s.opts.InformationResponse = information
			f.s.opts.FederationV2 = information
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a", "demo-b")
			links := map[string]string{}
			for _, service := range []string{"demo-a", "demo-b"} {
				path := "/api/services/" + service + "/launch"
				var body any = contracts.TransactionInput{Confirmed: true, Purpose: "launch"}
				if information {
					path = "/api/v2/services/" + service + "/requests/" + strings.Repeat("r", 32) + "/information"
					body = contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}
				}
				w := f.call(t, "POST", path, body, cookie, csrf)
				status(t, w, 200)
				var result contracts.Launch
				decode(t, w, &result)
				u, _ := url.Parse(result.Url)
				links[service] = u.RequestURI()
			}
			status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
			f.consent(t, cookie, csrf, "demo-a")
			status(t, f.call(t, "GET", links["demo-a"], nil, cookie, ""), 400)
			status(t, f.call(t, "GET", links["demo-b"], nil, cookie, ""), 303)
		})
	}
}

func TestPartialConsentSnapshotAndRetryPreserveUnaffectedBinding(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	original := f.s.gateway.Transport
	fail := true
	updates := map[string]int{}
	f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v1/consents" {
			var envelope federation.Envelope
			_ = json.NewDecoder(r.Body).Decode(&envelope)
			var update federation.ConsentUpdate
			if err := trust.Verify(envelope.Payload, &f.cax.Signing.PublicKey, "cax-consent-update+jws", &update); err != nil {
				return nil, err
			}
			updates[update.ServiceID]++
			if update.ServiceID == "demo-b" && fail {
				return nil, context.DeadlineExceeded
			}
			w := httptest.NewRecorder()
			w.WriteHeader(204)
			return w.Result(), nil
		}
		return original.RoundTrip(r)
	})
	input := contracts.ConsentInput{ServiceIds: []string{"demo-a", "demo-b"}, Purpose: "status"}
	status(t, f.call(t, "POST", "/api/consents", input, cookie, csrf), 503)
	before, _ := f.s.load(cookie.Value)
	w := f.call(t, "GET", "/api/selections", nil, cookie, "")
	status(t, w, 200)
	var snapshot contracts.SelectionState
	decode(t, w, &snapshot)
	if !slices.Equal(snapshot.ConnectedServiceIds, []string{"demo-a"}) || !slices.Equal(snapshot.PendingActivations, []string{"demo-b"}) {
		t.Fatalf("partial state not reported: %+v", snapshot)
	}
	fail = false
	status(t, f.call(t, "POST", "/api/consents", input, cookie, csrf), 200)
	after, _ := f.s.load(cookie.Value)
	if before.Consents["demo-a"] != after.Consents["demo-a"] || before.Bindings["demo-b"] != after.Bindings["demo-b"] || updates["demo-a"] != 1 || updates["demo-b"] != 2 {
		t.Fatal("partial retry churned an existing binding")
	}
}

func TestSelectionsValidateOwnersAndExposePendingRetirement(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.s.opts.Catalog.Bundles = []contracts.Bundle{{Id: "one", ServiceIds: []string{"demo-a"}}}
	for _, input := range []any{map[string]any{"extra": true}, map[string]any{"expected_revision": 0, "bundles": map[string][]string{"unknown": {"demo-a"}}, "manual_service_ids": []string{}}, map[string]any{"expected_revision": 0, "bundles": map[string][]string{"one": {"demo-b"}}, "manual_service_ids": []string{}}, map[string]any{"expected_revision": 0, "bundles": map[string][]string{}, "manual_service_ids": []string{"unknown"}}} {
		status(t, f.call(t, "PUT", "/api/selections", input, cookie, csrf), 400)
	}
	status(t, f.call(t, "GET", "/api/selections", nil, nil, ""), 401)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	before, _ := f.s.load(cookie.Value)
	original := f.s.gateway.Transport
	f.s.gateway.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v1/consents" {
			return nil, context.DeadlineExceeded
		}
		return original.RoundTrip(r)
	})
	input := contracts.SelectionInput{ExpectedRevision: before.SelectionRevision, Bundles: map[string][]string{}, ManualServiceIds: []string{"demo-b"}}
	status(t, f.call(t, "PUT", "/api/selections", input, cookie, csrf), 503)
	w := f.call(t, "GET", "/api/selections", nil, cookie, "")
	var snapshot contracts.SelectionState
	decode(t, w, &snapshot)
	if !slices.Equal(snapshot.PendingWithdrawals, []string{"demo-a"}) || !slices.Equal(snapshot.ConnectedServiceIds, []string{"demo-b"}) {
		t.Fatal("retirement unknown was reported active or lost unrelated B")
	}
	input.ExpectedRevision = snapshot.Revision
	status(t, f.call(t, "PUT", "/api/selections", input, cookie, csrf), 200)
	// A pending retirement does not make unrelated B's selection update fail.
}

func TestLateHandoffResultCannotOutliveServiceDataRevision(t *testing.T) {
	for _, information := range []bool{false, true} {
		t.Run(fmt.Sprint(information), func(t *testing.T) {
			f := newFixture(t)
			f.s.opts.InformationResponse = information
			f.s.opts.FederationV2 = information
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			path := "/api/services/demo-a/launch"
			callbackPath := "/launch/complete"
			var body any = contracts.TransactionInput{Confirmed: true, Purpose: "launch"}
			if information {
				path = "/api/v2/services/demo-a/requests/" + strings.Repeat("r", 32) + "/information"
				callbackPath = "/information/complete"
				body = contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}
			}
			w := f.call(t, "POST", path, body, cookie, csrf)
			status(t, w, 200)
			var result contracts.Launch
			decode(t, w, &result)
			u, _ := url.Parse(result.Url)
			status(t, f.call(t, "GET", u.RequestURI(), nil, cookie, ""), 303)
			original := f.s.agencies["demo-a"].client.Transport
			entered, release := make(chan struct{}), make(chan struct{})
			once := sync.OnceFunc(func() { close(release) })
			defer once()
			f.s.agencies["demo-a"].client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "-intents") {
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
				}
				return original.RoundTrip(r)
			})
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				done <- f.call(t, "GET", callbackPath+"?"+url.Values{"state": {u.Query().Get("intent")}, "service_id": {"demo-a"}, "challenge": {strings.Repeat("A", 43)}}.Encode(), nil, cookie, "")
			}()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("handoff not started")
			}
			status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": "fresh-data-mutation"}), 200)
			once()
			status(t, <-done, 503)
		})
	}
}

func TestVersionedCancellationUnknownOutcomeKeepsOriginalVersionAndKey(t *testing.T) {
	f := newFixture(t)
	f.s.opts.FederationV2 = true
	f.s.opts.InformationResponse = true
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	original := f.s.agencies["demo-b"].client.Transport
	var keys []string
	var versions []int64
	f.s.agencies["demo-b"].client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			data, _ := io.ReadAll(r.Body)
			var in federation.AgencyRequest
			_ = json.Unmarshal(data, &in)
			keys = append(keys, *in.IdempotencyKey)
			versions = append(versions, *in.ExpectedVersion)
			if len(keys) == 1 {
				return nil, context.DeadlineExceeded
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		return original.RoundTrip(r)
	})
	path := "/api/v2/services/demo-b/requests/" + strings.Repeat("r", 32)
	status(t, f.headers(t, "DELETE", path, contracts.VersionPrecondition{ExpectedVersion: 2}, cookie, csrf, map[string]string{"Idempotency-Key": "original-cancel-key"}), 503)
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	status(t, f.headers(t, "DELETE", path, contracts.VersionPrecondition{ExpectedVersion: 4}, cookie, csrf, map[string]string{"Idempotency-Key": "browser-reload-key", "X-CAX-Operation-Intent": "retry", "X-CAX-Operation-Generation": "1"}), 200)
	if len(keys) != 2 || keys[0] != keys[1] || versions[0] != 2 || versions[1] != 2 {
		t.Fatal("B cancellation retry changed after A withdrawal or page reload")
	}
}

func TestStartingReplacementLoginRetiresPriorChoicesBeforeCancellation(t *testing.T) {
	f := newFixture(t)
	old, csrf := f.loggedIn(t)
	f.consent(t, old, csrf, "demo-a")
	w := f.call(t, "GET", "/auth/login", nil, old, "")
	status(t, w, 302)
	status(t, f.call(t, "GET", "/api/selections", nil, old, ""), 401)
	var flow *http.Cookie
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "cax_flow" {
			flow = cookie
		}
	}
	f.mu.Lock()
	state := f.login.State
	f.mu.Unlock()
	status(t, f.call(t, "GET", "/auth/complete?state="+url.QueryEscape(state)+"&error=cancelled", nil, flow, ""), 303)
	status(t, f.call(t, "GET", "/api/selections", nil, old, ""), 401)
}

func TestSelectionEditsAndRemovedServicesMakeZeroAssertionCalls(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.s.opts.InformationResponse = true
	f.s.opts.FederationV2 = true
	f.s.opts.Catalog.Bundles = []contracts.Bundle{{Id: "one", ServiceIds: []string{"demo-a", "demo-b"}}}
	status(t, f.call(t, "PUT", "/api/selections", contracts.SelectionInput{ExpectedRevision: 0, Bundles: map[string][]string{"one": {"demo-b"}}, ManualServiceIds: []string{}}, cookie, csrf), 200)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	status(t, f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: "request_access"}, cookie, csrf, map[string]string{"Idempotency-Key": "unselected-request-key"}), 403)
	status(t, f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: "launch"}, cookie, csrf), 403)
	status(t, f.call(t, "POST", "/api/v2/services/demo-a/requests/"+strings.Repeat("r", 32)+"/information", contracts.InformationStartInput{Confirmed: true, ExpectedVersion: 2}, cookie, csrf), 403)
	f.consent(t, cookie, csrf, "demo-b")
	status(t, f.call(t, "DELETE", "/api/consents/demo-b", nil, cookie, csrf), 204)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gatewayCalls["/internal/v1/assertions"] != 0 || len(f.agencyCalls) != 0 {
		t.Fatal("selection or removed consent requested private authority")
	}
}
