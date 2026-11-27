package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transient"
	"github.com/tauliang/cax/internal/trust"
)

func TestNewRejectsInvalidDeploymentBoundaries(t *testing.T) {
	f := setup(t)
	other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	check(t, err)
	cases := []struct {
		name   string
		mutate func(*Options)
	}{
		{"portal relative", func(o *Options) { o.PortalURL = "/portal" }},
		{"portal scheme", func(o *Options) { o.PortalURL = "ftp://portal.example" }},
		{"portal userinfo", func(o *Options) { o.PortalURL = "https://user:secret@portal.example" }},
		{"portal query", func(o *Options) { o.PortalURL = "https://portal.example?next=attacker" }},
		{"portal fragment", func(o *Options) { o.PortalURL = "https://portal.example#fragment" }},
		{"portal path", func(o *Options) { o.PortalURL = "https://portal.example/other" }},
		{"public invalid", func(o *Options) { o.PublicURL = "https://%" }},
		{"signer missing", func(o *Options) { o.Keys.Signing = nil }},
		{"CAX verifier missing", func(o *Options) { o.CAXSigning = nil }},
		{"CAX curve", func(o *Options) { o.CAXSigning = &other.PublicKey }},
		{"no agencies", func(o *Options) { o.Agencies = nil }},
		{"unknown agency", func(o *Options) { o.Agencies = map[string]Agency{"other": f.g.opts.Agencies["agency-a"]} }},
		{"short derivation root", func(o *Options) {
			a := f.g.opts.Agencies["agency-a"]
			a.Derivation = []byte("short")
			o.Agencies = map[string]Agency{"agency-a": a}
		}},
		{"missing encryption", func(o *Options) {
			a := f.g.opts.Agencies["agency-a"]
			a.Encryption = nil
			o.Agencies = map[string]Agency{"agency-a": a}
		}},
		{"missing service", func(o *Options) {
			a := f.g.opts.Agencies["agency-a"]
			a.ServiceID = ""
			o.Agencies = map[string]Agency{"agency-a": a}
		}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			opts := f.g.opts
			tt.mutate(&opts)
			if _, err := New(opts); err == nil {
				t.Fatal("accepted unsafe deployment configuration")
			}
		})
	}
	opts := f.g.opts
	opts.Now = nil
	opts.PortalURL += "/"
	opts.PublicURL += "/"
	if _, err := New(opts); err != nil {
		t.Fatal(err)
	}
}

func TestMissingProviderIsUnavailableAndLocalCookieIsNotSecure(t *testing.T) {
	f := setup(t)
	opts := f.g.opts
	opts.Client = nil
	var err error
	f.g, err = New(opts)
	check(t, err)
	wantStatus(t, f.call(t, "", "GET", "/healthz", nil), 200)
	wantStatus(t, f.call(t, "", "GET", "/readyz", nil), 503)
	wantStatus(t, f.call(t, "", "GET", "/auth/start?transaction=opaque", nil), 503)
	wantStatus(t, f.call(t, "", "GET", "/auth/idme/callback?state=opaque", nil), 503)
	opts.Client = f.p
	opts.PublicURL = "http://gateway.localhost:8081"
	f.g, err = New(opts)
	check(t, err)
	wantStatus(t, f.call(t, "", "GET", "/readyz", nil), 200)
	if f.g.flowCookie("value", false).Secure {
		t.Fatal("HTTP development cookie cannot be secure")
	}
}

func TestTypedNilProviderIsUnavailable(t *testing.T) {
	f := setup(t)
	opts := f.g.opts
	opts.Client = (*provider)(nil)
	var err error
	f.g, err = New(opts)
	check(t, err)
	wantStatus(t, f.call(t, "", "GET", "/readyz", nil), 503)
}

func TestLoginExpiryIsNotExtendedByChangingPhases(t *testing.T) {
	f := setup(t)
	w := f.call(t, "cax", "POST", "/internal/v1/login-transactions", federation.LoginRequest{State: "state", Binding: "binding", ReturnURL: "https://portal.example/auth/complete"})
	wantStatus(t, w, 200)
	var started federation.LoginStart
	decode(t, w, &started)
	f.now = f.now.Add(5 * time.Minute)
	wantStatus(t, f.call(t, "", "GET", "/auth/start?transaction="+started.Transaction, nil), 400)
	f = setup(t)
	_, cookie := begin(t, f, "state", "binding")
	f.now = f.now.Add(4 * time.Minute)
	w = f.call(t, "", "GET", "/auth/idme/callback?state="+url.QueryEscape(f.p.state)+"&code=provider-code", nil, cookie)
	wantStatus(t, w, 303)
	u, err := url.Parse(w.Header().Get("Location"))
	check(t, err)
	f.now = f.now.Add(time.Minute)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/redeem", federation.RedeemRequest{Code: u.Query().Get("code"), State: "state", Binding: "binding"}), 400)
}

func TestRedemptionIsBoundToAuthenticatedCAXCertificate(t *testing.T) {
	f := setup(t)
	redeem := complete(t, f, "state", "binding")
	f.caller.Raw = []byte("different-cax-certificate")
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/redeem", redeem), 400)
}

func TestCallbackRejectsEmptyIdentityWithoutCreatingContext(t *testing.T) {
	f := setup(t)
	f.p.identity.Subject = ""
	_, cookie := begin(t, f, "state", "binding")
	w := f.call(t, "", "GET", "/auth/idme/callback?state="+url.QueryEscape(f.p.state)+"&code=provider-code", nil, cookie)
	wantStatus(t, w, 303)
	u, err := url.Parse(w.Header().Get("Location"))
	check(t, err)
	if u.Query().Get("error") != "authentication_failed" || f.g.contexts.Len() != 0 || f.g.completions.Len() != 0 {
		t.Fatal("invalid identity created an authenticated context")
	}
}

func TestInternalJSONBoundariesRejectUnknownIdentityAndOversizedBodies(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/internal/v1/login-transactions", "/internal/v1/redeem", "/internal/v1/assertions", "/internal/v1/logout", "/internal/v1/context-status"} {
		role := "cax"
		if strings.HasSuffix(path, "context-status") {
			role = "agency-a"
		}
		for _, body := range []string{`{"sub":"injected-identity"}`, `{`, strings.Repeat("x", 65537)} {
			w := rawCall(t, f, path, role, body)
			wantStatus(t, w, 400)
			if strings.Contains(w.Body.String(), "injected-identity") {
				t.Fatal("decoder error echoed private request data")
			}
		}
	}
}

func TestGatewayBoundedStoresFailClosedAtCapacity(t *testing.T) {
	f := setup(t)
	f.g.transactions = transient.New[loginTransaction](transient.Options{Capacity: 1, Lifetime: loginLifetime, Now: func() time.Time { return f.now }})
	request := federation.LoginRequest{State: "state", Binding: "binding", ReturnURL: "https://portal.example/auth/complete"}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/login-transactions", request), 200)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/login-transactions", request), 503)
	f = setup(t)
	f.g.providerTransactions = transient.New[providerTransaction](transient.Options{Capacity: 1, Lifetime: loginLifetime, Now: func() time.Time { return f.now }})
	_, _ = begin(t, f, "state", "binding")
	w := f.call(t, "cax", "POST", "/internal/v1/login-transactions", request)
	wantStatus(t, w, 200)
	var started federation.LoginStart
	decode(t, w, &started)
	wantStatus(t, f.call(t, "", "GET", "/auth/start?transaction="+started.Transaction, nil), 503)
}

func TestAllSupportedCitizenActionsCanBeAuthorized(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	for _, action := range []string{"status", "request_access", "read_request", "cancel_request", "launch", "view_resource", "logout"} {
		request := requestFor(t, f, session, "agency-a")
		var consent federation.ConsentManifest
		check(t, trust.Verify(request.ConsentManifest, &f.signing.PublicKey, "cax-consent+jws", &consent))
		request.Action = action
		consent.Action = action
		var err error
		request.ConsentManifest, err = trust.Sign(consent, f.signing, "cax-consent+jws")
		check(t, err)
		wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", request), 200)
	}
}

// Exercise the actual handler decoder using literal malformed JSON rather than
// requiring a network listener; certificate verification is supplied by TLS.
func rawCall(t *testing.T, f *fixture, path, role, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "https://gateway.example"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	cert := f.caller
	if role != "cax" {
		uri, err := url.Parse("spiffe://cax/local/" + role)
		check(t, err)
		cert = &x509.Certificate{Raw: []byte(role), URIs: []*url.URL{uri}}
	}
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	w := httptest.NewRecorder()
	f.g.Handler().ServeHTTP(w, r)
	return w
}
