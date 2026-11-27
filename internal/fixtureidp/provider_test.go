package fixtureidp

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
)

type fixture struct {
	provider *Provider
	server   *httptest.Server
	client   *http.Client
	now      atomic.Int64
	opts     Options
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{}
	f.now.Store(time.Now().Unix())
	f.server = httptest.NewUnstartedServer(nil)
	f.opts = Options{Issuer: "http://" + f.server.Listener.Addr().String(), ClientID: "fixture-client", ClientSecret: "fixture-secret", RedirectURI: "http://gateway.localhost:8081/auth/idme/callback", Now: func() time.Time { return time.Unix(f.now.Load(), 0) }}
	var err error
	f.provider, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	f.server.Config.Handler = f.provider.Handler()
	f.server.Start()
	t.Cleanup(f.server.Close)
	f.client = &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return f
}
func authFields() url.Values {
	hash := sha256.Sum256([]byte(strings.Repeat("v", 43)))
	return url.Values{"response_type": {"code"}, "client_id": {"fixture-client"}, "redirect_uri": {"http://gateway.localhost:8081/auth/idme/callback"}, "scope": {"openid fixture"}, "state": {strings.Repeat("s", 43)}, "nonce": {strings.Repeat("n", 43)}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}, "code_challenge_method": {"S256"}}
}
func (f *fixture) authorize(t *testing.T, fields url.Values) *http.Response {
	t.Helper()
	r, err := f.client.Get(f.server.URL + "/authorize?" + fields.Encode())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Body.Close() })
	return r
}
func (f *fixture) code(t *testing.T, person string) string {
	t.Helper()
	q := authFields()
	q.Set("person_id", person)
	r := f.authorize(t, q)
	if r.StatusCode != 302 {
		b, _ := io.ReadAll(r.Body)
		t.Fatalf("authorize=%d %s", r.StatusCode, b)
	}
	u, err := url.Parse(r.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("state") != strings.Repeat("s", 43) {
		t.Fatal("state binding lost")
	}
	code := u.Query().Get("code")
	if len(code) < 32 {
		t.Fatal("code lacks entropy")
	}
	return code
}
func tokenFields(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "client_id": {"fixture-client"}, "client_secret": {"fixture-secret"}, "redirect_uri": {"http://gateway.localhost:8081/auth/idme/callback"}, "code": {code}, "code_verifier": {strings.Repeat("v", 43)}}
}
func (f *fixture) token(t *testing.T, fields url.Values) (int, map[string]any) {
	t.Helper()
	r, err := f.client.PostForm(f.server.URL+"/token", fields)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var result map[string]any
	if err = json.NewDecoder(r.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return r.StatusCode, result
}
func parsedForm(t *testing.T, r io.Reader) (url.Values, map[string]string, []string) {
	t.Helper()
	d := xml.NewDecoder(r)
	fields := url.Values{}
	buttons := map[string]string{}
	var text []string
	inButton := false
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local == "script" || value.Name.Local == "style" {
				t.Fatal("fixture selection contains active content")
			}
			attrs := map[string]string{}
			for _, a := range value.Attr {
				attrs[a.Name.Local] = a.Value
			}
			if value.Name.Local == "form" && (attrs["method"] != "get" || attrs["action"] != "/authorize") {
				t.Fatal("unsafe form")
			}
			if value.Name.Local == "input" {
				if attrs["type"] != "hidden" {
					t.Fatal("unexpected input")
				}
				fields.Set(attrs["name"], attrs["value"])
			}
			if value.Name.Local == "button" {
				buttons[attrs["value"]] = attrs["name"]
				inButton = true
			}
		case xml.EndElement:
			if value.Name.Local == "button" {
				inButton = false
			}
		case xml.CharData:
			if inButton {
				text = append(text, string(value))
			}
		}
	}
	return fields, buttons, text
}
func TestRealDiscoverySelectionPKCEAndSignedTokens(t *testing.T) {
	f := setup(t)
	provider, err := oidc.NewProvider(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if provider.Endpoint().AuthURL != f.server.URL+"/authorize" || provider.Endpoint().TokenURL != f.server.URL+"/token" {
		t.Fatal("discovery endpoints")
	}
	var discovery struct {
		Methods []string `json:"code_challenge_methods_supported"`
		Auth    []string `json:"token_endpoint_auth_methods_supported"`
	}
	if err := provider.Claims(&discovery); err != nil {
		t.Fatal(err)
	}
	if len(discovery.Methods) != 1 || discovery.Methods[0] != "S256" || len(discovery.Auth) != 1 || discovery.Auth[0] != "client_secret_post" {
		t.Fatal("discovery advertises unsafe methods")
	}
	page := f.authorize(t, authFields())
	if page.StatusCode != 200 {
		t.Fatalf("page=%d", page.StatusCode)
	}
	fields, buttons, text := parsedForm(t, page.Body)
	if fields.Encode() != authFields().Encode() {
		t.Fatal("hidden OAuth fields changed")
	}
	if buttons["person-a"] != "person_id" || buttons["person-b"] != "person_id" || buttons["true"] != "cancel" {
		t.Fatal("selection controls missing")
	}
	if strings.Join(text, "|") != "Sign in as Person A|Sign in as Person B|Cancel" {
		t.Fatalf("button labels=%v", text)
	}
	for _, person := range []string{"person-a", "person-b"} {
		code := f.code(t, person)
		status, tokens := f.token(t, tokenFields(code))
		if status != 200 {
			t.Fatalf("token=%d %v", status, tokens)
		}
		if tokens["token_type"] != "Bearer" || tokens["expires_in"] != float64(300) || tokens["refresh_token"] != nil || len(tokens["access_token"].(string)) < 32 {
			t.Fatal("unsafe token response")
		}
		token, err := provider.Verifier(&oidc.Config{ClientID: "fixture-client", SupportedSigningAlgs: []string{oidc.RS256}}).Verify(context.Background(), tokens["id_token"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if token.Issuer != f.server.URL || token.Subject != person || token.Nonce != strings.Repeat("n", 43) || token.Expiry.Sub(token.IssuedAt) != 5*time.Minute {
			t.Fatal("identity/token bindings")
		}
		var claims map[string]any
		if err := token.Claims(&claims); err != nil {
			t.Fatal(err)
		}
		if claims["auth_time"] != float64(f.now.Load()) || claims["email"] != nil || claims["name"] != nil {
			t.Fatal("unexpected identity data")
		}
		if status, _ := f.token(t, tokenFields(code)); status != 400 {
			t.Fatal("code replay accepted")
		}
	}
	keys, err := f.client.Get(f.server.URL + "/keys")
	if err != nil {
		t.Fatal(err)
	}
	defer keys.Body.Close()
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(keys.Body).Decode(&set); err != nil || len(set.Keys) != 1 || !set.Keys[0].IsPublic() || set.Keys[0].KeyID == "" || set.Keys[0].Algorithm != "RS256" {
		t.Fatal("public signing key unavailable")
	}
	key, ok := set.Keys[0].Key.(*rsa.PublicKey)
	if !ok || key.N.BitLen() != 2048 {
		t.Fatal("fixture signing key must be RSA2048")
	}
}

func TestSelectionEscapesConfiguredFields(t *testing.T) {
	const clientID = "fixture<&\"client"
	p, err := New(Options{ClientID: clientID})
	if err != nil {
		t.Fatal(err)
	}
	query := authFields()
	query.Set("client_id", clientID)
	w := httptest.NewRecorder()
	p.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8089/authorize?"+query.Encode(), nil))
	if w.Code != 200 {
		t.Fatal("configured client not accepted")
	}
	fields, _, _ := parsedForm(t, w.Body)
	if fields.Get("client_id") != clientID {
		t.Fatal("hidden field did not round trip safely")
	}
}

func TestRejectsInvalidAuthorizationAndCancellation(t *testing.T) {
	f := setup(t)
	cases := []struct {
		name   string
		mutate func(url.Values)
	}{
		{"client", func(v url.Values) { v.Set("client_id", "other") }},
		{"redirect", func(v url.Values) { v.Set("redirect_uri", "https://evil.example/callback") }},
		{"response type", func(v url.Values) { v.Set("response_type", "token") }},
		{"missing openid", func(v url.Values) { v.Set("scope", "fixture") }},
		{"missing fixture", func(v url.Values) { v.Set("scope", "openid") }},
		{"offline", func(v url.Values) { v.Set("scope", "openid fixture offline_access") }},
		{"short state", func(v url.Values) { v.Set("state", "short") }},
		{"long state", func(v url.Values) { v.Set("state", strings.Repeat("s", 129)) }},
		{"unsafe nonce", func(v url.Values) { v.Set("nonce", strings.Repeat("n", 32)+"<script>") }},
		{"missing nonce", func(v url.Values) { v.Del("nonce") }},
		{"challenge method", func(v url.Values) { v.Set("code_challenge_method", "plain") }},
		{"challenge size", func(v url.Values) { v.Set("code_challenge", strings.Repeat("x", 42)) }},
		{"noncanonical challenge", func(v url.Values) { v.Set("code_challenge", strings.Repeat("x", 43)) }},
		{"duplicate state", func(v url.Values) { v.Add("state", strings.Repeat("z", 43)) }},
		{"extra redirect", func(v url.Values) { v.Set("return_url", "https://evil.example") }},
		{"unknown person", func(v url.Values) { v.Set("person_id", "admin") }},
		{"cancel conflict", func(v url.Values) { v.Set("person_id", "person-a"); v.Set("cancel", "true") }},
		{"invalid cancellation", func(v url.Values) { v.Set("cancel", "yes") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := authFields()
			tc.mutate(v)
			r := f.authorize(t, v)
			if r.StatusCode != 400 || r.Header.Get("Location") != "" {
				t.Fatalf("unsafe auth result=%d", r.StatusCode)
			}
		})
	}
	q := authFields()
	q.Set("cancel", "true")
	r := f.authorize(t, q)
	if r.StatusCode != 302 {
		t.Fatal("cancel failed")
	}
	u, _ := url.Parse(r.Header.Get("Location"))
	if u.Query().Get("error") != "access_denied" || u.Query().Get("state") != strings.Repeat("s", 43) || u.Query().Get("code") != "" {
		t.Fatal("cancel returned identity/code")
	}
}

func TestTokenFailuresDoNotIssueOrConsumeValidCode(t *testing.T) {
	f := setup(t)
	cases := []struct {
		name   string
		status int
		mutate func(url.Values)
	}{
		{"secret", 401, func(v url.Values) { v.Set("client_secret", "wrong") }},
		{"client", 401, func(v url.Values) { v.Set("client_id", "other") }},
		{"redirect", 400, func(v url.Values) { v.Set("redirect_uri", "http://gateway.localhost:8081/other") }},
		{"verifier", 400, func(v url.Values) { v.Set("code_verifier", strings.Repeat("a", 43)) }},
		{"short verifier", 400, func(v url.Values) { v.Set("code_verifier", strings.Repeat("v", 42)) }},
		{"long verifier", 400, func(v url.Values) { v.Set("code_verifier", strings.Repeat("v", 129)) }},
		{"malformed verifier", 400, func(v url.Values) { v.Set("code_verifier", strings.Repeat("v", 43)+" ") }},
		{"missing code", 400, func(v url.Values) { v.Del("code") }},
		{"unknown code", 400, func(v url.Values) { v.Set("code", strings.Repeat("a", 43)) }},
		{"wrong grant", 400, func(v url.Values) { v.Set("grant_type", "refresh_token") }},
		{"duplicate client", 400, func(v url.Values) { v.Add("client_id", "other") }},
		{"extra offline", 400, func(v url.Values) { v.Set("scope", "offline_access") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code := f.code(t, "person-a")
			v := tokenFields(code)
			tc.mutate(v)
			status, result := f.token(t, v)
			if status != tc.status || result["id_token"] != nil || result["access_token"] != nil {
				t.Fatalf("invalid exchange=%d %v", status, result)
			}
			if status, _ := f.token(t, tokenFields(code)); status != 200 {
				t.Fatal("failed validation consumed original code")
			}
		})
	}
}

func TestCodeExpiryCapacityAndConcurrentConsume(t *testing.T) {
	f := setup(t)
	expired := f.code(t, "person-a")
	f.now.Add(300)
	if status, _ := f.token(t, tokenFields(expired)); status != 400 {
		t.Fatal("expired code accepted")
	}
	for i := 0; i < 128; i++ {
		f.code(t, "person-a")
	}
	q := authFields()
	q.Set("person_id", "person-a")
	r := f.authorize(t, q)
	if r.StatusCode != 503 || r.Header.Get("Location") != "" {
		t.Fatal("capacity not bounded")
	}
	f.now.Add(300)
	code := f.code(t, "person-b")
	var successes atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, _ := f.token(t, tokenFields(code))
			if status == 200 {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("successful redemptions=%d", successes.Load())
	}
}

func TestOptionsAreLocalOnlyAndDefaultsAreExplicitFixtureValues(t *testing.T) {
	for _, opts := range []Options{
		{Issuer: "https://api.idmelabs.com/oidc"}, {Issuer: "http://evil.example:8089"}, {Issuer: "https://127.0.0.1:8089"},
		{Issuer: "http://user:password@127.0.0.1:8089"}, {Issuer: "http://127.0.0.1:8089/path"}, {Issuer: "http://127.0.0.1:8089?query=x"}, {Issuer: "http://127.0.0.1:8089#fragment"}, {Issuer: "http://["},
		{RedirectURI: "https://evil.example/callback"}, {RedirectURI: "javascript:alert(1)"}, {RedirectURI: "http://gateway.localhost:8081"}, {RedirectURI: "http://gateway.localhost:8081/callback?return=elsewhere"}, {RedirectURI: "http://gateway.localhost:8081/callback#secret"}, {RedirectURI: "http://user:password@gateway.localhost:8081/callback"},
		{ClientID: " "}, {ClientID: strings.Repeat("a", 129)}, {ClientSecret: "secret\nvalue"}, {ClientSecret: strings.Repeat("a", 257)},
	} {
		if _, err := New(opts); err == nil {
			t.Errorf("invalid fixture options accepted: issuer=%q redirect=%q", opts.Issuer, opts.RedirectURI)
		}
	}
	p, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	p.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8089/.well-known/openid-configuration", nil))
	var info map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil || info["issuer"] != "http://127.0.0.1:8089" {
		t.Fatal("safe fixture default missing")
	}
	for _, issuer := range []string{"http://localhost:8089", "http://[::1]:8089"} {
		if _, err := New(Options{Issuer: issuer}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHTTPBoundariesAndSecurityHeaders(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/.well-known/openid-configuration", "/keys", "/healthz"} {
		r, err := f.client.Get(f.server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 200 || r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("Referrer-Policy") != "no-referrer" || r.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatalf("unsafe headers at %s", path)
		}
	}
	for _, tc := range []struct {
		method, path, body, content string
		status                      int
	}{
		{"POST", "/authorize", "", "", 405}, {"HEAD", "/authorize?" + authFields().Encode(), "", "", 405}, {"GET", "/token", "", "", 405},
		{"POST", "/token", "{}", "application/json", 400}, {"POST", "/token", strings.Repeat("x", 9000), "application/x-www-form-urlencoded", 400},
		{"POST", "/token?client_secret=leak", tokenFields("bad").Encode(), "application/x-www-form-urlencoded", 400},
		{"GET", "/authorize?state=%zz", "", "", 400}, {"GET", "/authorize?" + strings.Repeat("a", 5000), "", "", 400}, {"GET", "/missing", "", "", 404},
	} {
		req, err := http.NewRequest(tc.method, f.server.URL+tc.path, strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		if tc.content != "" {
			req.Header.Set("Content-Type", tc.content)
		}
		r, err := f.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != tc.status {
			t.Errorf("%s %s...=%d expected%d", tc.method, tc.path[:min(len(tc.path), 32)], r.StatusCode, tc.status)
		}
	}
}

func TestFormRedirectPolicyAllowsOnlyConfiguredLocalOrigins(t *testing.T) {
	const want = "default-src 'none'; frame-ancestors 'none'; form-action 'self' http://gateway.localhost:18081 http://cax.localhost:18080; base-uri 'none'"
	provider, err := New(Options{RedirectURI: "http://gateway.localhost:18081/auth/idme/callback", PortalOrigin: "http://cax.localhost:18080"})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	provider.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8089/healthz", nil))
	if got := w.Header().Get("Content-Security-Policy"); got != want {
		t.Fatalf("fixture form redirect policy=%q expected=%q", got, want)
	}
	for _, origin := range []string{"https://external.example", "http://cax.localhost:18080/path", "http://cax.localhost:18080?return=elsewhere", "http://cax.localhost:18080#fragment", "http://user:pass@cax.localhost:18080", "javascript:alert(1)", "http://["} {
		if _, err := New(Options{PortalOrigin: origin}); err == nil {
			t.Errorf("unsafe portal origin accepted: %q", origin)
		}
	}
}
