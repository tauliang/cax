package agency

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/fixtureidp"
	"github.com/tauliang/cax/internal/gateway"
	"github.com/tauliang/cax/internal/identity"
	"github.com/tauliang/cax/internal/idme"
	"github.com/tauliang/cax/internal/trust"
)

// This mapping exists only in a test. It validates the actual fixture-issued
// auth_time via the normal OIDC adapter; no runtime provider receives this map.
type validatedFixture struct {
	*idme.Client
	issuer string
	strong bool
}

func (c *validatedFixture) SupportsVerification(r federation.ActionRequirement) bool {
	return r.AAL <= 2 && r.IAL == 0 && r.FAL == 0
}
func (c *validatedFixture) Complete(ctx context.Context, code, nonce, verifier string) (identity.Identity, error) {
	i, err := c.Client.Complete(ctx, code, nonce, verifier)
	if err == nil && c.strong && i.Issuer == c.issuer && i.Assurance.AuthTime != nil {
		now := time.Now()
		i.Assurance.AAL = 2
		i.Assurance.Provenance = "synthetic:fixture"
		i.Assurance.MappingVersion = "synthetic-validated-v1"
		i.Assurance.VerifiedAt = &now
	}
	return i, err
}
func (c *validatedFixture) VerifiedEvidence(i identity.Identity, r federation.ActionRequirement, now time.Time) bool {
	return i.Issuer == c.issuer && i.Assurance.AAL >= r.AAL && i.Assurance.AuthTime != nil && now.Before(i.Assurance.AuthTime.Add(time.Minute)) && i.Assurance.MappingVersion == "synthetic-validated-v1"
}
func TestBoundVerificationOIDCReturnRequiresFreshAgencyDecision(t *testing.T) {
	ctx := context.Background()
	rule := federation.ActionRequirement{Version: "2.0.0", Action: "request_access", AcceptedCSPs: []string{"idme"}, AAL: 2, MaxAuthAgeSeconds: 60, VerificationCapability: "provider_continuation"}
	st := store(t, "demo-a", Options{CSPID: "idme", AllowSyntheticEvidence: true, ActionRequirements: []federation.ActionRequirement{rule}})
	providerServer := httptest.NewServer(http.NotFoundHandler())
	defer providerServer.Close()
	secret := rand.Text() + rand.Text()
	provider, err := fixtureidp.New(fixtureidp.Options{Issuer: providerServer.URL, ClientID: "verification-fixture", ClientSecret: secret, RedirectURI: "http://gateway.localhost:8081/auth/idme/callback"})
	if err != nil {
		t.Fatal(err)
	}
	providerServer.Config.Handler = provider.Handler()
	adapter, err := idme.New(ctx, config.Config{Mode: "local", AllowFixture: true, Issuer: providerServer.URL, ClientID: "verification-fixture", ClientSecret: secret, Scope: "openid fixture", GatewayURL: "http://gateway.localhost:8081", PublicURL: "http://cax.localhost:8080"})
	if err != nil {
		t.Fatal(err)
	}
	client := &validatedFixture{Client: adapter, issuer: providerServer.URL}
	gwKeys, _ := trust.NewKeys()
	caxKeys, _ := trust.NewKeys()
	agencyKeys, _ := trust.NewKeys()
	gw, err := gateway.New(gateway.Options{VerificationContinuation: true, Client: client, Keys: gwKeys, CAXSigning: &caxKeys.Signing.PublicKey, Agencies: map[string]gateway.Agency{"agency-a": {ServiceID: "demo-a", Encryption: &agencyKeys.Encryption.PublicKey, Derivation: agencyKeys.Derivation, ActionRequirements: []federation.ActionRequirement{rule}}}, PortalURL: "http://cax.localhost:8080", PublicURL: "http://gateway.localhost:8081"})
	if err != nil {
		t.Fatal(err)
	}
	uri, _ := url.Parse("spiffe://cax/local/cax")
	cert := &x509.Certificate{Raw: []byte("test-cax-certificate"), URIs: []*url.URL{uri}, DNSNames: []string{"cax.localhost"}}
	call := func(path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = strings.NewReader(string(b))
		}
		method := "GET"
		if body != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, "http://gateway.localhost:8081"+path, reader)
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
			r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		gw.Handler().ServeHTTP(w, r)
		return w
	}
	checkStatus := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("status %d want %d: %s", w.Code, want, w.Body.String())
		}
	}
	exchange := func(transaction, person string) string {
		t.Helper()
		w := call("/auth/start?transaction="+transaction, nil, nil)
		checkStatus(w, 303)
		cookie := w.Result().Cookies()[0]
		auth, _ := url.Parse(w.Header().Get("Location"))
		q := auth.Query()
		q.Set("person_id", person)
		auth.RawQuery = q.Encode()
		browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		response, err := browser.Get(auth.String())
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 302 {
			t.Fatal(response.StatusCode)
		}
		callback, _ := url.Parse(response.Header.Get("Location"))
		w = call(callback.RequestURI(), nil, cookie)
		checkStatus(w, 303)
		// OIDC code and callback are single use even though result retrieval is bounded.
		checkStatus(call(callback.RequestURI(), nil, cookie), 400)
		returned, _ := url.Parse(w.Header().Get("Location"))
		return returned.Query().Get("code")
	}
	w := call("/internal/v1/login-transactions", federation.LoginRequest{State: "initial", Binding: "browser-initial", ReturnURL: "http://cax.localhost:8080/auth/complete"}, nil)
	checkStatus(w, 200)
	var login federation.LoginStart
	_ = json.Unmarshal(w.Body.Bytes(), &login)
	code := exchange(login.Transaction, "person-a")
	w = call("/internal/v1/redeem", federation.RedeemRequest{Code: code, State: "initial", Binding: "browser-initial"}, nil)
	checkStatus(w, 200)
	var old federation.GatewaySession
	_ = json.Unmarshal(w.Body.Bytes(), &old)
	consent := federation.ConsentUpdate{ContextHandle: old.ContextHandle, AgencyID: "agency-a", ServiceID: "demo-a", ConsentID: "explicit-original-consent", Generation: 1, Active: true, IssuedAt: time.Now(), ExpiresAt: old.ExpiresAt}
	signed, _ := trust.Sign(consent, caxKeys.Signing, "cax-consent-update+jws")
	checkStatus(call("/internal/v1/consents", federation.Envelope{Payload: signed}, nil), 204)
	decision := func(session federation.GatewaySession) contracts.ServiceStatus {
		t.Helper()
		now := time.Now()
		manifest, _ := trust.Sign(federation.ConsentManifest{ContextHandle: session.ContextHandle, AgencyID: "agency-a", ServiceID: "demo-a", Action: "request_access", Purpose: "request_access", ConsentID: consent.ConsentID, Generation: 1, IssuedAt: now, ExpiresAt: now.Add(time.Minute)}, caxKeys.Signing, "cax-consent+jws")
		w := call("/internal/v1/assertions", federation.AssertionRequest{ContextHandle: session.ContextHandle, AgencyId: "agency-a", ServiceId: "demo-a", Action: "request_access", Purpose: "request_access", Nonce: "private-agency-nonce", ConsentManifest: manifest}, nil)
		checkStatus(w, 200)
		var envelope federation.Envelope
		_ = json.Unmarshal(w.Body.Bytes(), &envelope)
		claims, err := trust.Open(envelope.Payload, agencyKeys.Encryption, &gwKeys.Signing.PublicKey, trust.Expect{CSPID: "idme", Issuer: federation.GatewayIssuer, Audience: "agency-a", ServiceID: "demo-a", Action: "request_access", Purpose: "request_access", Nonce: "private-agency-nonce", CallerThumbprint: trust.Thumbprint(cert), Now: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		result, err := st.Authorize(ctx, claims.Subject, "request_access", claims.Assurance)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if decision(old).Effect != contracts.EffectAssuranceRequired {
		t.Fatal("unmapped initial evidence accepted")
	}
	w = call("/internal/v2/verifications", federation.VerificationBinding{ContextHandle: old.ContextHandle, AgencyID: "agency-a", ServiceID: "demo-a", Action: "request_access", ConsentID: consent.ConsentID, Generation: 1, Intent: "original-intent", State: "continuation", Binding: "browser-continuation", ExpiresAt: time.Now().Add(5 * time.Minute)}, nil)
	checkStatus(w, 200)
	var start federation.VerificationStart
	_ = json.Unmarshal(w.Body.Bytes(), &start)
	client.strong = true
	code = exchange(start.Transaction, "person-a")
	w = call("/internal/v2/verifications/complete", federation.VerificationComplete{Handle: start.Handle, Code: code, State: "continuation", Binding: "browser-continuation"}, nil)
	checkStatus(w, 200)
	var next federation.GatewaySession
	_ = json.Unmarshal(w.Body.Bytes(), &next)
	if decision(next).Effect != contracts.EffectAllow {
		t.Fatal("validated fixture return did not meet unchanged agency policy")
	}
	var count int
	if err := st.pool.QueryRow(ctx, "SELECT count(*) FROM requests").Scan(&count); err != nil || count != 0 {
		t.Fatalf("verification submitted a request: count=%d err=%v", count, err)
	}
}
