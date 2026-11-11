package portal

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fixture struct {
	s                         *Server
	clock                     atomic.Int64
	cax, agency               trust.Keys
	mu                        sync.Mutex
	gatewayCalls, agencyCalls map[string]int
	login                     federation.LoginRequest
	redeem                    federation.RedeemRequest
	last                      federation.AgencyRequest
	status                    contracts.ServiceStatus
	statusMode                string
	block, entered            chan struct{}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{gatewayCalls: map[string]int{}, agencyCalls: map[string]int{}}
	f.clock.Store(time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC).Unix())
	var err error
	f.cax, err = trust.NewKeys()
	must(t, err)
	f.agency, err = trust.NewKeys()
	must(t, err)
	uri, _ := url.Parse("spiffe://cax/local/cax")
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: f.now().Add(-time.Hour), NotAfter: f.now().Add(time.Hour), URIs: []*url.URL{uri}, DNSNames: []string{"cax.localhost"}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &f.cax.Signing.PublicKey, f.cax.Signing)
	must(t, err)
	cert, err := x509.ParseCertificate(der)
	must(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	catalog := contracts.Catalog{Services: []contracts.Service{{Id: "demo-a", Name: "Retirement Services Demo", Agency: "Agency A", Description: "Synthetic service", SupportUrl: "https://agency-a.example/support", Simulation: true, AllowedActions: []string{"launch", "request_access"}}, {Id: "demo-b", Name: "Health Coverage Demo", Agency: "Agency B", Description: "Synthetic service", SupportUrl: "https://agency-b.example/support", Simulation: true, AllowedActions: []string{"launch", "request_access"}}}, Bundles: []contracts.Bundle{}}
	f.s, err = New(Options{Keys: f.cax, Identity: transport.Identity{Certificate: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: f.cax.Signing}, Roots: roots, Role: "cax"}, GatewayURL: "https://gateway.internal", GatewayPublicURL: "https://gateway.example", PortalURL: "https://portal.example", Agencies: map[string]Agency{"demo-a": {ID: "agency-a", ServiceID: "demo-a", PublicURL: "https://agency-a.example", InternalURL: "https://agency-a.internal", Signing: &f.agency.Signing.PublicKey}, "demo-b": {ID: "agency-b", ServiceID: "demo-b", PublicURL: "https://agency-b.example", InternalURL: "https://agency-b.internal", Signing: &f.agency.Signing.PublicKey}}, Catalog: catalog, ValidUntil: f.now().Add(24 * time.Hour), Now: f.now})
	must(t, err)
	client := &http.Client{Transport: roundTrip(f.transport)}
	f.s.gateway = client
	for service := range f.s.agencies {
		f.s.agencies[service].client = client
	}
	must(t, f.s.Bootstrap(context.Background()))
	f.gatewayCalls = map[string]int{}
	f.status = contracts.ServiceStatus{ServiceId: "demo-a", State: contracts.ServiceStateActive, Effect: contracts.EffectAllow, AllowedActions: []string{"launch", "request_access"}, ReasonCode: "current_grant", PolicyVersion: "v1", DecisionRef: "decision", CheckedAt: f.now(), ValidUntil: f.now().Add(2 * time.Minute)}
	return f
}
func (f *fixture) now() time.Time          { return time.Unix(f.clock.Load(), 0).UTC() }
func (f *fixture) advance(d time.Duration) { f.clock.Add(int64(d / time.Second)) }
func (f *fixture) transport(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	if r.URL.Host == "gateway.internal" {
		f.mu.Lock()
		f.gatewayCalls[r.URL.Path]++
		f.mu.Unlock()
		switch r.URL.Path {
		case "/internal/v1/reset-contexts", "/internal/v1/consents":
			w.WriteHeader(204)
		case "/internal/v1/login-transactions":
			var in federation.LoginRequest
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.mu.Lock()
			f.login = in
			f.mu.Unlock()
			transport.JSON(w, 200, federation.LoginStart{Transaction: strings.Repeat("t", 43)})
		case "/internal/v1/redeem":
			var in federation.RedeemRequest
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.mu.Lock()
			f.redeem = in
			f.mu.Unlock()
			transport.JSON(w, 200, federation.GatewaySession{ContextHandle: strings.Repeat("c", 43), ExpiresAt: f.now().Add(time.Hour)})
		case "/internal/v1/assertions":
			var in federation.AssertionRequest
			_ = json.NewDecoder(r.Body).Decode(&in)
			var consent federation.ConsentManifest
			if trust.Verify(in.ConsentManifest, &f.cax.Signing.PublicKey, "cax-consent+jws", &consent) != nil || consent.ContextHandle != in.ContextHandle || consent.AgencyID != in.AgencyId || consent.ServiceID != in.ServiceId || consent.Action != in.Action || consent.Purpose != in.Purpose {
				transport.Error(w, 400, "bad_manifest", "Invalid.")
			} else {
				transport.JSON(w, 200, federation.Envelope{Payload: "opaque-encrypted-assertion"})
			}
		case "/internal/v1/logout":
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
		return w.Result(), nil
	}
	var in federation.AgencyRequest
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.mu.Lock()
	f.agencyCalls[in.ServiceId+":"+r.URL.Path]++
	f.last = in
	mode := f.statusMode
	status := f.status
	block, entered := f.block, f.entered
	f.mu.Unlock()
	if block != nil && (r.URL.Path == "/federation/v1/access-status:batch" || r.URL.Path == "/federation/v2/information-intents") {
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		select {
		case <-block:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	if mode == "outage" && in.ServiceId == "demo-a" {
		return nil, context.DeadlineExceeded
	}
	status.ServiceId = in.ServiceId
	var value any = status
	switch {
	case strings.HasPrefix(r.URL.Path, "/federation/v2/access-requests/"):
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			value = contracts.AccessRequestV2{Id: *in.RequestId, State: "cancelled", Version: 3, PromptVersion: 1}
		} else {
			value = contracts.AccessRequestV2{Id: *in.RequestId, State: "information_required", Version: 2, PromptVersion: 1}
		}
	case strings.Contains(r.URL.Path, "/access-requests"):
		state := contracts.AccessRequestStatePending
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			state = contracts.AccessRequestStateCancelled
		}
		id := strings.Repeat("r", 32)
		if in.RequestId != nil {
			id = *in.RequestId
		}
		value = contracts.AccessRequest{Id: id, ServiceId: in.ServiceId, State: state, CreatedAt: f.now(), UpdatedAt: f.now()}
	case r.URL.Path == "/federation/v1/launch-intents" || r.URL.Path == "/federation/v2/information-intents":
		value = federation.LaunchResult{Intent: strings.Repeat("i", 43), ExpiresAt: f.now().Add(30 * time.Second)}
	}
	data, _ := json.Marshal(value)
	if mode == "extra" {
		data = []byte(`{"service_id":"demo-a","sub":"private-identity"}`)
	}
	if mode == "unknown" {
		data = bytes.Replace(data, []byte(`"active"`), []byte(`"unknown"`), 1)
	}
	reply := federation.Response{Issuer: "agency-a", Audience: "cax", Nonce: in.Nonce, ServiceID: in.ServiceId, IssuedAt: f.now(), ExpiresAt: f.now().Add(2 * time.Minute), Data: data}
	if in.ServiceId == "demo-b" {
		reply.Issuer = "agency-b"
	}
	switch mode {
	case "nonce":
		reply.Nonce = "wrong"
	case "issuer":
		reply.Issuer = "other"
	case "audience":
		reply.Audience = "other"
	case "service":
		reply.ServiceID = "other"
	case "expired":
		reply.ExpiresAt = f.now()
	case "future":
		reply.IssuedAt = f.now().Add(time.Second)
	case "long":
		reply.ExpiresAt = f.now().Add(121 * time.Second)
	}
	key := f.agency.Signing
	if mode == "key" {
		key = f.cax.Signing
	}
	token, _ := trust.Sign(reply, key, "cax-agency-response+jws")
	transport.JSON(w, 200, federation.Envelope{Payload: token})
	return w.Result(), nil
}
func (f *fixture) call(t *testing.T, method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	return f.headers(t, method, path, body, cookie, csrf, nil)
}
func (f *fixture) headers(t *testing.T, method, path string, body any, cookie *http.Cookie, csrf string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		must(t, err)
		reader = bytes.NewReader(data)
	}
	r := httptest.NewRequest(method, "https://portal.example"+path, reader)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	return w
}
func (f *fixture) loggedIn(t *testing.T) (*http.Cookie, string) {
	t.Helper()
	w := f.call(t, "GET", "/auth/login", nil, nil, "")
	status(t, w, 302)
	var flow *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "cax_flow" {
			flow = c
		}
	}
	if flow == nil || !flow.HttpOnly || !flow.Secure || flow.SameSite != http.SameSiteLaxMode {
		t.Fatal("unsafe login flow cookie")
	}
	f.mu.Lock()
	state, binding := f.login.State, f.login.Binding
	f.mu.Unlock()
	w = f.call(t, "GET", "/auth/complete?code=completion-code-opaque&state="+url.QueryEscape(state), nil, flow, "")
	status(t, w, 303)
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "cax_session" {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure {
		t.Fatal("missing opaque private session cookie")
	}
	f.mu.Lock()
	redeem := f.redeem
	f.mu.Unlock()
	if redeem.Binding != binding || redeem.State != state {
		t.Fatal("gateway redemption binding changed")
	}
	w = f.call(t, "GET", "/api/session", nil, cookie, "")
	status(t, w, 200)
	var session contracts.Session
	decode(t, w, &session)
	if !session.Authenticated || len(session.CsrfToken) < 32 || strings.Contains(w.Body.String(), "context_handle") || strings.Contains(w.Body.String(), "private-upstream") {
		t.Fatal("session API leaked identity or omitted CSRF")
	}
	return cookie, session.CsrfToken
}
func (f *fixture) consent(t *testing.T, cookie *http.Cookie, csrf string, services ...string) {
	t.Helper()
	status(t, f.call(t, "POST", "/api/consents", contracts.ConsentInput{ServiceIds: services, Purpose: "status"}, cookie, csrf), 200)
}
func (f *fixture) count(service string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.agencyCalls[service+":/federation/v1/access-status:batch"]
}
func TestPublicCatalogAndSanitizedSessionWorkWithoutIdentity(t *testing.T) {
	f := newFixture(t)
	status(t, f.call(t, "GET", "/api/catalog", nil, nil, ""), 200)
	w := f.call(t, "GET", "/api/session", nil, nil, "")
	status(t, w, 200)
	var session contracts.Session
	decode(t, w, &session)
	if session.Authenticated || session.CsrfToken != "" {
		t.Fatal("anonymous session gained authority")
	}
	if len(f.gatewayCalls) != 0 || len(f.agencyCalls) != 0 {
		t.Fatal("public reads called private services")
	}
}
func TestConsentControlsRoutingAndCache(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, w, 200)
	if f.count("demo-a") != 0 {
		t.Fatal("unconsented agency queried")
	}
	f.consent(t, cookie, csrf, "demo-a")
	if f.count("demo-a") != 0 {
		t.Fatal("consent creation called agency")
	}
	w = f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].State != "active" || f.count("demo-b") != 0 {
		t.Fatal("consent scope not respected")
	}
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	if f.count("demo-a") != 1 {
		t.Fatal("valid cache missed")
	}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	w = f.call(t, "GET", "/api/my-services", nil, cookie, "")
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 0 || f.count("demo-a") != 1 {
		t.Fatal("withdrawn service queried or restored")
	}
}
func TestLateResponseCannotRestoreWithdrawnConsent(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.mu.Lock()
	f.block = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	f.mu.Unlock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	select {
	case <-f.entered:
	case <-time.After(time.Second):
		t.Fatal("agency was not called")
	}
	status(t, f.call(t, "DELETE", "/api/consents/demo-a", nil, cookie, csrf), 204)
	close(f.block)
	w := <-done
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 0 {
		t.Fatal("late response restored withdrawn tile")
	}
}
func TestSignedAgencySubstitutionFailsAsUnavailable(t *testing.T) {
	for _, mode := range []string{"nonce", "issuer", "audience", "service", "expired", "future", "long", "key", "extra", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			cookie, csrf := f.loggedIn(t)
			f.consent(t, cookie, csrf, "demo-a")
			f.statusMode = mode
			w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
			status(t, w, 200)
			var dashboard contracts.Dashboard
			decode(t, w, &dashboard)
			if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].State != "unavailable" || dashboard.Statuses[0].Effect != "indeterminate" || strings.Contains(w.Body.String(), "private-identity") {
				t.Fatal("invalid response became identity data or decision")
			}
		})
	}
}
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status=%d want=%d body=%s", w.Code, want, w.Body.String())
	}
}
func decode(t *testing.T, w *httptest.ResponseRecorder, value any) {
	t.Helper()
	must(t, json.Unmarshal(w.Body.Bytes(), value))
}

func TestFiveBundleCatalogAnonymousZeroCalls(t *testing.T) {
	dir := t.TempDir()
	manifest, err := deployment.SetupLocal(filepath.Join(dir, "keys"), filepath.Join(dir, "manifest.jws"))
	must(t, err)
	f := newFixture(t)
	f.s.opts.Catalog = manifest.Catalog
	w := f.call(t, "GET", "/api/catalog", nil, nil, "")
	status(t, w, http.StatusOK)
	var catalog contracts.Catalog
	decode(t, w, &catalog)
	if len(catalog.Bundles) != 5 {
		t.Fatalf("got %d bundles", len(catalog.Bundles))
	}
	if len(f.gatewayCalls) != 0 || len(f.agencyCalls) != 0 {
		t.Fatal("anonymous discovery contacted a private service")
	}
}

func TestNegotiatedV2StatusDoesNotFallBack(t *testing.T) {
	f := newFixture(t)
	f.s.opts.FederationV2 = true
	f.statusMode = "outage"
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].Effect != contracts.EffectIndeterminate {
		t.Fatalf("unexpected status: %+v", dashboard)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.agencyCalls["demo-a:/federation/v2/access-status:batch"] != 1 || f.agencyCalls["demo-a:/federation/v1/access-status:batch"] != 0 {
		t.Fatalf("unexpected negotiation: %+v", f.agencyCalls)
	}
}

func TestLaunchReturnsSanitizedAssuranceRequirement(t *testing.T) {
	f := newFixture(t)
	f.s.opts.FederationV2 = true
	reqs := []contracts.VerificationRequirement{{Kind: contracts.AuthenticationAssurance}}
	steps := []contracts.NextStep{{Kind: contracts.ContactAgency}}
	f.status.Effect = contracts.EffectAssuranceRequired
	f.status.AllowedActions = []string{}
	f.status.VerificationRequirements = &reqs
	f.status.NextSteps = &steps
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	w := f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: contracts.TransactionInputPurposeLaunch}, cookie, csrf)
	status(t, w, 403)
	if !strings.Contains(w.Body.String(), `"code":"assurance_required"`) || !strings.Contains(w.Body.String(), `"kind":"contact_agency"`) || strings.Contains(w.Body.String(), "private-upstream") {
		t.Fatalf("unsafe or missing guidance: %s", w.Body)
	}
}

func TestRequestReturnsAssuranceRequirementBeforeMutation(t *testing.T) {
	f := newFixture(t)
	f.s.opts.FederationV2 = true
	reqs := []contracts.VerificationRequirement{{Kind: contracts.IdentityAssurance}}
	steps := []contracts.NextStep{{Kind: contracts.ContactAgency}}
	f.status.Effect = contracts.EffectAssuranceRequired
	f.status.AllowedActions = []string{}
	f.status.VerificationRequirements = &reqs
	f.status.NextSteps = &steps
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	w := f.headers(t, "POST", "/api/services/demo-a/requests", contracts.TransactionInput{Confirmed: true, Purpose: contracts.TransactionInputPurposeRequestAccess}, cookie, csrf, map[string]string{"Idempotency-Key": strings.Repeat("k", 32)})
	status(t, w, 403)
	if !strings.Contains(w.Body.String(), `"code":"assurance_required"`) {
		t.Fatalf("missing requirement: %s", w.Body)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.agencyCalls["demo-a:/federation/v1/access-requests"] != 0 {
		t.Fatal("mutation sent despite missing assurance")
	}
}

func TestStatusCacheExpiresAtAgencyFreshnessDeadline(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	deadline := f.now().Add(2 * time.Second)
	f.status.ValidUntil = deadline
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	f.advance(time.Second)
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	if f.count("demo-a") != 1 {
		t.Fatal("valid decision was not cached")
	}
	f.advance(time.Second)
	f.status.ValidUntil = f.now().Add(time.Minute)
	f.status.CheckedAt = f.now()
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	if f.count("demo-a") != 2 {
		t.Fatal("decision reused at exclusive freshness deadline")
	}
}

func TestPendingStatusCacheStopsAtFreshnessDeadline(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	ref := strings.Repeat("r", 32)
	f.status.State = contracts.ServiceStatePending
	f.status.Effect = contracts.EffectActionRequired
	f.status.RequestRef = &ref
	f.status.ValidUntil = f.now().Add(time.Second)
	first := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, first, 200)
	var before contracts.Dashboard
	decode(t, first, &before)
	if len(before.Statuses) != 1 || before.Statuses[0].RequestRef == nil {
		t.Fatal("pending reference missing")
	}
	f.advance(time.Second)
	f.status.Effect = contracts.EffectAssuranceRequired
	f.status.State = contracts.ServiceStateActionRequired
	f.status.RequestRef = nil
	f.status.AllowedActions = []string{}
	f.status.CheckedAt = f.now()
	f.status.ValidUntil = f.now().Add(time.Minute)
	next := f.call(t, "GET", "/api/my-services", nil, cookie, "")
	status(t, next, 200)
	var after contracts.Dashboard
	decode(t, next, &after)
	if len(after.Statuses) != 1 || after.Statuses[0].Effect != contracts.EffectAssuranceRequired || after.Statuses[0].RequestRef != nil || f.count("demo-a") != 2 {
		t.Fatalf("stale pending result reused: %+v", after)
	}
}

func TestTimedGrantDisplayFieldsRequireNegotiation(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		f := newFixture(t)
		f.s.opts.FederationV2 = true
		f.s.opts.TimedGrants = enabled
		deadline := time.Now().UTC().Add(time.Hour)
		next := contracts.GrantContactAgency
		f.status.GrantDeadline = &deadline
		f.status.GrantNextAction = &next
		cookie, csrf := f.loggedIn(t)
		f.consent(t, cookie, csrf, "demo-a")
		w := f.call(t, "GET", "/api/my-services", nil, cookie, "")
		var dashboard contracts.Dashboard
		decode(t, w, &dashboard)
		if len(dashboard.Statuses) != 1 {
			t.Fatal("missing status")
		}
		if (dashboard.Statuses[0].GrantDeadline != nil) != enabled {
			t.Fatalf("feature=%t: %+v", enabled, dashboard)
		}
	}
}

func TestDashboardRefetchesStatusAfterConcurrentInvalidation(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a")
	f.mu.Lock()
	f.block = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	block := f.block
	entered := f.entered
	f.mu.Unlock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("agency not reached")
	}
	f.s.sessions.Update(cookie.Value, func(current session) session { current = clone(current); current.Revisions["demo-a"]++; return current })
	f.mu.Lock()
	f.block = nil
	f.mu.Unlock()
	close(block)
	w := <-done
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].State != "active" || f.count("demo-a") != 2 {
		t.Fatalf("invalidated status was not refreshed: %+v calls=%d", dashboard, f.count("demo-a"))
	}
}

func TestDashboardDropsCachedStatusWhenConsentExpiresDuringSiblingCall(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	f.s.sessions.Update(cookie.Value, func(current session) session {
		current = clone(current)
		bound := current.Consents["demo-a"]
		bound.ExpiresAt = f.now().Add(10 * time.Second)
		current.Consents["demo-a"] = bound
		return current
	})
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	f.s.sessions.Update(cookie.Value, func(current session) session {
		current = clone(current)
		delete(current.Cache, "demo-b")
		return current
	})
	f.mu.Lock()
	f.block = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	block, entered := f.block, f.entered
	f.mu.Unlock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("sibling status did not start")
	}
	f.advance(10 * time.Second)
	close(block)
	w := <-done
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].ServiceId != "demo-b" {
		t.Fatalf("expired consent returned a cached private status: %+v", dashboard)
	}
}

func TestDashboardRefetchesCachedStatusExpiredDuringSiblingCall(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	f.mu.Lock()
	f.status.ValidUntil = f.now().Add(10 * time.Second)
	f.mu.Unlock()
	status(t, f.call(t, "GET", "/api/my-services", nil, cookie, ""), 200)
	f.s.sessions.Update(cookie.Value, func(current session) session {
		current = clone(current)
		delete(current.Cache, "demo-b")
		return current
	})
	f.mu.Lock()
	f.status.State = contracts.ServiceStatePending
	f.status.Effect = contracts.EffectActionRequired
	f.status.ValidUntil = f.now().Add(time.Minute)
	f.block = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	block, entered := f.block, f.entered
	f.mu.Unlock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("sibling status did not start")
	}
	f.advance(10 * time.Second)
	f.mu.Lock()
	f.block = nil
	f.mu.Unlock()
	close(block)
	w := <-done
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 2 || dashboard.Statuses[0].ServiceId != "demo-a" || dashboard.Statuses[0].State != contracts.ServiceStatePending || dashboard.Statuses[1].ServiceId != "demo-b" || f.count("demo-a") != 2 || f.count("demo-b") != 2 {
		t.Fatalf("expired A was not refreshed with current authority: %+v calls A=%d B=%d", dashboard, f.count("demo-a"), f.count("demo-b"))
	}
}

func TestDashboardRechecksEarlierStatusAfterSiblingRetry(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	aEntered, releaseA := make(chan struct{}), make(chan struct{})
	bFirstDone, bSecondEntered, releaseB := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var bCalls atomic.Int32
	wrapper := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/federation/v1/access-status:batch" {
			switch r.URL.Host {
			case "agency-a.internal":
				close(aEntered)
				<-releaseA
			case "agency-b.internal":
				if bCalls.Add(1) == 2 {
					close(bSecondEntered)
					<-releaseB
				} else {
					defer close(bFirstDone)
				}
			}
		}
		return f.transport(r)
	})
	client := &http.Client{Transport: wrapper}
	f.s.agencies["demo-a"].client = client
	f.s.agencies["demo-b"].client = client
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	for _, ch := range []<-chan struct{}{aEntered, bFirstDone} {
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("initial agency call did not reach barrier")
		}
	}
	f.s.sessions.Update(cookie.Value, func(current session) session {
		current = clone(current)
		current.Revisions["demo-b"]++
		// The first call can already have cached its result. Invalidation removes it.
		delete(current.Cache, "demo-b")
		return current
	})
	close(releaseA)
	select {
	case <-bSecondEntered:
	case <-time.After(time.Second):
		t.Fatal("B retry did not reach barrier")
	}
	f.s.sessions.Update(cookie.Value, func(current session) session {
		current = clone(current)
		delete(current.Consents, "demo-a")
		delete(current.Cache, "demo-a")
		current.Revisions["demo-a"]++
		return current
	})
	close(releaseB)
	w := <-done
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 1 || dashboard.Statuses[0].ServiceId != "demo-b" {
		t.Fatalf("withdrawn A returned after sibling retry: %+v", dashboard)
	}
	status(t, f.call(t, "POST", "/api/services/demo-a/launch", contracts.TransactionInput{Confirmed: true, Purpose: "launch"}, cookie, csrf), 403)
}

func TestDashboardRefetchesEarlierStatusExpiredDuringSiblingRetry(t *testing.T) {
	f := newFixture(t)
	cookie, csrf := f.loggedIn(t)
	f.consent(t, cookie, csrf, "demo-a", "demo-b")
	f.mu.Lock()
	f.status.ValidUntil = f.now().Add(10 * time.Second)
	f.mu.Unlock()
	aEntered, releaseA := make(chan struct{}), make(chan struct{})
	bFirstDone, bSecondEntered, releaseB := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var aCalls, bCalls atomic.Int32
	wrapper := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/federation/v1/access-status:batch" {
			switch r.URL.Host {
			case "agency-a.internal":
				if aCalls.Add(1) == 1 {
					close(aEntered)
					<-releaseA
				}
			case "agency-b.internal":
				if bCalls.Add(1) == 2 {
					close(bSecondEntered)
					<-releaseB
				} else {
					defer close(bFirstDone)
				}
			}
		}
		return f.transport(r)
	})
	client := &http.Client{Transport: wrapper}
	f.s.agencies["demo-a"].client = client
	f.s.agencies["demo-b"].client = client
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.call(t, "GET", "/api/my-services", nil, cookie, "") }()
	for _, ch := range []<-chan struct{}{aEntered, bFirstDone} {
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("initial agency call did not reach barrier")
		}
	}
	f.s.sessions.Update(cookie.Value, func(current session) session {
		current = clone(current)
		current.Revisions["demo-b"]++
		delete(current.Cache, "demo-b")
		return current
	})
	close(releaseA)
	select {
	case <-bSecondEntered:
	case <-time.After(time.Second):
		t.Fatal("B retry did not reach barrier")
	}
	f.advance(10 * time.Second)
	f.mu.Lock()
	f.status.State = contracts.ServiceStatePending
	f.status.Effect = contracts.EffectActionRequired
	f.status.CheckedAt = f.now()
	f.status.ValidUntil = f.now().Add(time.Minute)
	f.mu.Unlock()
	close(releaseB)
	w := <-done
	status(t, w, 200)
	var dashboard contracts.Dashboard
	decode(t, w, &dashboard)
	if len(dashboard.Statuses) != 2 || dashboard.Statuses[0].ServiceId != "demo-a" || dashboard.Statuses[0].State != contracts.ServiceStatePending || dashboard.Statuses[1].ServiceId != "demo-b" || aCalls.Load() != 2 || bCalls.Load() != 2 {
		t.Fatalf("earlier expired A was not refreshed: %+v calls A=%d B=%d", dashboard, aCalls.Load(), bCalls.Load())
	}
}
