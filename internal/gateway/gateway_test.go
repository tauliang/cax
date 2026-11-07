package gateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/idme"
	"github.com/tauliang/cax/internal/trust"
)

type provider struct {
	identity               idme.Identity
	fail                   bool
	calls                  int
	state, nonce, verifier string
	entered, release       chan struct{}
}

func (p *provider) AuthURL(state, nonce, verifier string) string {
	p.state, p.nonce, p.verifier = state, nonce, verifier
	return "https://id.example/authorize?state=" + url.QueryEscape(state)
}
func (p *provider) Complete(ctx context.Context, code, nonce, verifier string) (idme.Identity, error) {
	p.calls++
	if p.release != nil {
		if p.entered != nil {
			select {
			case p.entered <- struct{}{}:
			default:
			}
		}
		select {
		case <-p.release:
		case <-ctx.Done():
			return idme.Identity{}, ctx.Err()
		}
	}
	if p.fail || code != "provider-code" || nonce != p.nonce || verifier != p.verifier {
		return idme.Identity{}, errors.New("private provider failure")
	}
	return p.identity, nil
}

type fixture struct {
	g                *Gateway
	now              time.Time
	p                *provider
	signing          *ecdsa.PrivateKey
	agencyA, agencyB trust.Keys
	caller           *x509.Certificate
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{now: time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)}
	keys, err := trust.NewKeys()
	check(t, err)
	cax, err := trust.NewKeys()
	check(t, err)
	f.signing = cax.Signing
	f.agencyA, err = trust.NewKeys()
	check(t, err)
	f.agencyB, err = trust.NewKeys()
	check(t, err)
	f.p = &provider{identity: idme.Identity{Issuer: "https://id.example", Subject: "private-upstream-subject", Assurance: federation.Assurance{Provenance: "idme:https://id.example", MappingVersion: "unknown"}}}
	uri, err := url.Parse("spiffe://cax/local/cax")
	check(t, err)
	f.caller = &x509.Certificate{Raw: []byte("cax-certificate"), DNSNames: []string{"cax.localhost"}, URIs: []*url.URL{uri}}
	f.g, err = New(Options{Client: f.p, Keys: keys, CAXSigning: &cax.Signing.PublicKey, Agencies: map[string]Agency{
		"agency-a": {ServiceID: "demo-a", Encryption: &f.agencyA.Encryption.PublicKey, Derivation: f.agencyA.Derivation},
		"agency-b": {ServiceID: "demo-b", Encryption: &f.agencyB.Encryption.PublicKey, Derivation: f.agencyB.Derivation},
	}, PortalURL: "https://portal.example", PublicURL: "https://gateway.example", Now: func() time.Time { return f.now }})
	check(t, err)
	return f
}

func (f *fixture) call(t *testing.T, role, method, path string, value any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if value != nil {
		data, err := json.Marshal(value)
		check(t, err)
		body = strings.NewReader(string(data))
	}
	r := httptest.NewRequest(method, "https://gateway.example"+path, body)
	if value != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if role != "" {
		cert := f.caller
		if role != "cax" {
			uri, err := url.Parse("spiffe://cax/local/" + role)
			check(t, err)
			cert = &x509.Certificate{Raw: []byte(role + "-certificate"), DNSNames: []string{role + ".localhost"}, URIs: []*url.URL{uri}}
		}
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	}
	for _, cookie := range cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.g.Handler().ServeHTTP(w, r)
	return w
}

func begin(t *testing.T, f *fixture, state, binding string) (string, *http.Cookie) {
	t.Helper()
	w := f.call(t, "cax", "POST", "/internal/v1/login-transactions", federation.LoginRequest{State: state, Binding: binding, ReturnURL: "https://portal.example/auth/complete"})
	wantStatus(t, w, 200)
	var started federation.LoginStart
	decode(t, w, &started)
	if len(started.Transaction) < 40 {
		t.Fatal("weak transaction handle")
	}
	w = f.call(t, "", "GET", "/auth/start?transaction="+url.QueryEscape(started.Transaction), nil)
	wantStatus(t, w, 303)
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "gw_login" {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/auth" {
		t.Fatal("unsafe gateway flow cookie")
	}
	if len(f.p.state) < 40 || len(f.p.nonce) < 40 || len(f.p.verifier) < 43 || f.p.state == state {
		t.Fatal("missing independent provider transaction binding")
	}
	return started.Transaction, cookie
}

func complete(t *testing.T, f *fixture, state, binding string) federation.RedeemRequest {
	t.Helper()
	_, cookie := begin(t, f, state, binding)
	w := f.call(t, "", "GET", "/auth/"+f.g.opts.CSPID+"/callback?state="+url.QueryEscape(f.p.state)+"&code=provider-code", nil, cookie)
	wantStatus(t, w, 303)
	u, err := url.Parse(w.Header().Get("Location"))
	check(t, err)
	if u.Scheme != "https" || u.Host != "portal.example" || u.Path != "/auth/complete" || u.Query().Get("state") != state || len(u.Query().Get("code")) < 40 {
		t.Fatalf("unsafe completion redirect: %s", u.Redacted())
	}
	return federation.RedeemRequest{Code: u.Query().Get("code"), State: state, Binding: binding}
}

func login(t *testing.T, f *fixture) federation.GatewaySession {
	t.Helper()
	redeem := complete(t, f, "portal-state", "flow-cookie")
	w := f.call(t, "cax", "POST", "/internal/v1/redeem", redeem)
	wantStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "private-upstream-subject") || strings.Contains(w.Body.String(), "id_token") || strings.Contains(w.Body.String(), "access_token") {
		t.Fatal("identity escaped gateway context")
	}
	var session federation.GatewaySession
	decode(t, w, &session)
	if len(session.ContextHandle) < 40 || !session.ExpiresAt.After(f.now) {
		t.Fatal("missing opaque expiring gateway context")
	}
	return session
}

func TestGatewayLoginCompletionIsBoundAndSingleUse(t *testing.T) {
	f := setup(t)
	request := complete(t, f, "portal-state", "flow-cookie")
	for _, bad := range []federation.RedeemRequest{{Code: request.Code, State: "other", Binding: request.Binding}, {Code: request.Code, State: request.State, Binding: "other"}} {
		wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/redeem", bad), 400)
	}
	w := f.call(t, "cax", "POST", "/internal/v1/redeem", request)
	wantStatus(t, w, 200)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/redeem", request), 400)
	if f.p.calls != 1 {
		t.Fatal("provider callback executed more than once")
	}
}

func TestGatewayLoginRejectsStateCookieMixupAndExpiredTransactions(t *testing.T) {
	f := setup(t)
	transaction, cookie := begin(t, f, "portal-state", "binding")
	wantStatus(t, f.call(t, "", "GET", "/auth/start?transaction="+transaction, nil), 400)
	path := "/auth/idme/callback?state=" + url.QueryEscape(f.p.state) + "&code=provider-code"
	wantStatus(t, f.call(t, "", "GET", path, nil), 400)
	wantStatus(t, f.call(t, "", "GET", path, nil, &http.Cookie{Name: "gw_login", Value: "other-browser"}), 400)
	wantStatus(t, f.call(t, "", "GET", "/auth/idme/callback?state=wrong&code=provider-code", nil, cookie), 400)
	wantStatus(t, f.call(t, "", "GET", path, nil, cookie), 303)
	wantStatus(t, f.call(t, "", "GET", path, nil, cookie), 400)
	f = setup(t)
	_, cookie = begin(t, f, "portal-state", "binding")
	f.now = f.now.Add(5 * time.Minute)
	wantStatus(t, f.call(t, "", "GET", "/auth/"+f.g.opts.CSPID+"/callback?state="+url.QueryEscape(f.p.state)+"&code=provider-code", nil, cookie), 400)
}

func TestGatewayLoginErrorRedirectsAreFixedAndRedacted(t *testing.T) {
	for _, kind := range []string{"access_denied", "server_error", "exchange_failure", "missing_code"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			_, cookie := begin(t, f, "portal-state", "binding")
			query := url.Values{"state": {f.p.state}}
			switch kind {
			case "exchange_failure":
				f.p.fail = true
				query.Set("code", "provider-code")
			case "missing_code":
			default:
				query.Set("error", kind)
				query.Set("error_description", "private-provider-details")
			}
			w := f.call(t, "", "GET", "/auth/idme/callback?"+query.Encode(), nil, cookie)
			wantStatus(t, w, 303)
			u, err := url.Parse(w.Header().Get("Location"))
			check(t, err)
			want := "authentication_failed"
			if kind == "access_denied" {
				want = "cancelled"
			}
			if u.Host != "portal.example" || u.Query().Get("error") != want || u.Query().Get("state") != "portal-state" || strings.Contains(w.Body.String()+w.Header().Get("Location"), "private") {
				t.Fatal("unsafe provider error redirect")
			}
		})
	}
}

func TestGatewayRejectsUnapprovedLoginDestinationsAndCallers(t *testing.T) {
	f := setup(t)
	request := federation.LoginRequest{State: "s", Binding: "b", ReturnURL: "https://attacker.example/auth/complete"}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/login-transactions", request), 400)
	for _, role := range []string{"", "agency-a", "operator"} {
		wantStatus(t, f.call(t, role, "POST", "/internal/v1/login-transactions", request), 403)
		wantStatus(t, f.call(t, role, "POST", "/internal/v1/redeem", federation.RedeemRequest{}), 403)
		wantStatus(t, f.call(t, role, "POST", "/internal/v1/assertions", federation.AssertionRequest{}), 403)
		wantStatus(t, f.call(t, role, "POST", "/internal/v1/logout", federation.ContextRequest{}), 403)
	}
	for _, role := range []string{"", "cax", "operator"} {
		wantStatus(t, f.call(t, role, "POST", "/internal/v1/context-status", federation.AgencySessionRequest{}), 403)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func wantStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status=%d want=%d body=%s", w.Code, want, w.Body.String())
	}
}
func decode(t *testing.T, w *httptest.ResponseRecorder, value any) {
	t.Helper()
	check(t, json.Unmarshal(w.Body.Bytes(), value))
}

func TestRedeemResponseKeepsEvidenceGatewayPrivate(t *testing.T) {
	f := setup(t)
	f.p.identity.Assurance = federation.Assurance{IAL: 2, AAL: 2, FAL: 2, Provenance: "private-issuer", MappingVersion: "private-mapping", AuthTime: &f.now, VerifiedAt: &f.now}
	req := complete(t, f, "portal-state", "flow-cookie")
	w := f.call(t, "cax", "POST", "/internal/v1/redeem", req)
	wantStatus(t, w, 200)
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload) != 2 || payload["context_handle"] == nil || payload["expires_at"] == nil {
		t.Fatalf("private evidence in redeem response: %s", w.Body.String())
	}
	var session federation.GatewaySession
	decode(t, w, &session)
	assertion := issue(t, f, session, "agency-a")
	if assertion.Assurance.Provenance != "private-issuer" || assertion.Assurance.MappingVersion != "private-mapping" || assertion.Assurance.VerifiedAt == nil || !assertion.Assurance.VerifiedAt.Equal(f.now) {
		t.Fatal("evidence missing from agency-encrypted assertion")
	}
}
