package portal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tauliang/cax/internal/contracts"
)

func TestBootstrapKeepsCatalogPublicAndLoginUnavailableUntilReset(t *testing.T) {
	f := newFixture(t)
	fresh, err := New(f.s.opts)
	must(t, err)
	f.s = fresh
	status(t, f.call(t, "GET", "/api/catalog", nil, nil, ""), 200)
	status(t, f.call(t, "GET", "/healthz", nil, nil, ""), 200)
	status(t, f.call(t, "GET", "/readyz", nil, nil, ""), 503)
	status(t, f.call(t, "GET", "/auth/login", nil, nil, ""), 503)
	f.s.gateway = fixedClient(503, "private failure")
	if f.s.Bootstrap(context.Background()) == nil {
		t.Fatal("failed singleton reset reported ready")
	}
	status(t, f.call(t, "GET", "/readyz", nil, nil, ""), 503)
	var instances []string
	f.s.gateway = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var input struct {
			InstanceID string `json:"instance_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		instances = append(instances, input.InstanceID)
		w := httptest.NewRecorder()
		w.WriteHeader(204)
		return w.Result(), nil
	})}
	must(t, f.s.Bootstrap(context.Background()))
	must(t, f.s.Bootstrap(context.Background()))
	if len(instances) != 1 || !opaque(instances[0], 32, 128) {
		t.Fatal("bootstrap did not use one opaque idempotent process identifier")
	}
	status(t, f.call(t, "GET", "/readyz", nil, nil, ""), 200)
}

func TestBootstrapRetriesTheSameInstanceIDAfterLostResponse(t *testing.T) {
	f := newFixture(t)
	fresh, err := New(f.s.opts)
	must(t, err)
	f.s = fresh
	var instances []string
	f.s.gateway = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var input struct {
			InstanceID string `json:"instance_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		instances = append(instances, input.InstanceID)
		w := httptest.NewRecorder()
		if len(instances) == 1 {
			w.WriteHeader(503)
		} else {
			w.WriteHeader(204)
		}
		return w.Result(), nil
	})}
	if f.s.Bootstrap(context.Background()) == nil {
		t.Fatal("lost reset response reported success")
	}
	must(t, f.s.Bootstrap(context.Background()))
	if len(instances) != 2 || instances[0] != instances[1] {
		t.Fatal("bootstrap retry changed instance and would revoke newly issued roots")
	}
}

func TestGatewayRestartInvalidatesPortalSessionOnNextPrivateOperation(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.s.gateway = fixedClient(401, `{"code":"session_expired","message":"Sign in again."}`)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 401)
	var session contracts.Session
	decode(t, f.call(t, "GET", "/api/session", nil, cookie, ""), &session)
	if session.Authenticated || strings.Contains(session.CsrfToken, "private") {
		t.Fatal("gateway context loss left portal session authenticated")
	}
}

func TestRetiredPortalBootstrapCannotEnableNewLogins(t *testing.T) {
	f := newFixture(t)
	fresh, err := New(f.s.opts)
	must(t, err)
	f.s = fresh
	resets, loginTransactions := 0, 0
	f.s.gateway = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		if r.URL.Path == "/internal/v1/reset-contexts" {
			resets++
			if resets == 1 {
				w.WriteHeader(503)
			} else {
				w.WriteHeader(409)
			}
		} else {
			loginTransactions++
			w.WriteHeader(204)
		}
		return w.Result(), nil
	})}
	// The first reset may have succeeded but lost its response. A different
	// process then supersedes it; the old process's retry must stay unready.
	for range 3 {
		if f.s.Bootstrap(context.Background()) == nil {
			t.Fatal("superseded portal instance became ready")
		}
	}
	status(t, f.call(t, "GET", "/readyz", nil, nil, ""), 503)
	status(t, f.call(t, "GET", "/auth/login", nil, nil, ""), 503)
	if loginTransactions != 0 {
		t.Fatal("pending retired bootstrap issued a new login transaction")
	}
}
