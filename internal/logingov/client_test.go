package logingov

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type providerFixture struct {
	malformedToken         bool
	signingKey             *rsa.PrivateKey
	algorithm              jose.SignatureAlgorithm
	server                 *httptest.Server
	clientKey, providerKey *rsa.PrivateKey
	mu                     sync.Mutex
	claims                 map[string]any
	seen                   map[string]bool
	paddingPath            string
	failToken              bool
	kid                    string
	foreignEndpoint        bool
}

func newFixture(t *testing.T) (*providerFixture, Config) {
	t.Helper()
	a, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	b, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	p := &providerFixture{clientKey: a, providerKey: b, claims: map[string]any{}, seen: map[string]bool{}, kid: "provider-one"}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			keys := p.server.URL + "/keys"
			if p.foreignEndpoint {
				keys = "https://untrusted.example/keys"
			}
			json.NewEncoder(w).Encode(map[string]any{"issuer": p.server.URL, "authorization_endpoint": p.server.URL + "/authorize", "token_endpoint": p.server.URL + "/token", "jwks_uri": keys, "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.providerKey.PublicKey, KeyID: p.kid, Use: "sig", Algorithm: "RS256"}}})
		case "/token":
			if e := r.ParseForm(); e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			if p.failToken {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "private-details"})
				return
			}
			if r.Form.Get("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" || r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "code" || r.Form.Get("client_secret") != "" {
				t.Error("incorrect client authentication fields")
				w.WriteHeader(400)
				return
			}
			parsed, e := jwt.ParseSigned(r.Form.Get("client_assertion"), []jose.SignatureAlgorithm{jose.RS256})
			if e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			var claims jwt.Claims
			if e = parsed.Claims(&p.clientKey.PublicKey, &claims); e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			if e = claims.Validate(jwt.Expected{Issuer: "client", Subject: "client", AnyAudience: jwt.Audience{p.server.URL + "/token"}, Time: time.Now()}); e != nil || claims.ID == "" || claims.Expiry == nil || claims.Expiry.Time().After(time.Now().Add(61*time.Second)) || p.seen[claims.ID] {
				t.Error("invalid or replayed assertion", e)
				w.WriteHeader(400)
				return
			}
			p.seen[claims.ID] = true
			hash := sha256.Sum256([]byte("code"))
			c := map[string]any{"iss": p.server.URL, "sub": "person-a", "aud": "client", "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "nbf": time.Now().Unix(), "nonce": "nonce", "acr": AuthOnly, "email": "discard@example.test", "c_hash": base64.RawURLEncoding.EncodeToString(hash[:16])}
			for k, v := range p.claims {
				c[k] = v
			}
			signingKey := p.providerKey
			if p.signingKey != nil {
				signingKey = p.signingKey
			}
			algorithm := jose.RS256
			if p.algorithm != "" {
				algorithm = p.algorithm
			}
			signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: algorithm, Key: signingKey}, (&jose.SignerOptions{}).WithHeader("kid", p.kid))
			raw, e := jwt.Signed(signer).Claims(c).Serialize()
			if e != nil {
				t.Fatal(e)
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "private-access-token", "token_type": "Bearer", "id_token": raw, "expires_in": 60})
			if p.malformedToken {
				w.Write([]byte("{}"))
			}
		default:
			w.WriteHeader(404)
		}
		if r.URL.Path == p.paddingPath {
			w.Write([]byte(strings.Repeat(" ", 65537)))
		}
	}))
	t.Cleanup(p.server.Close)
	return p, Config{Mode: "local", AllowFixture: true, Issuer: p.server.URL, ClientID: "client", RedirectURI: "http://gateway.localhost:8081/auth/logingov/callback", Scope: "openid", ACRValues: AuthOnly}
}
func TestPrivateKeyJWTLoginAndKeyRollover(t *testing.T) {
	p, cfg := newFixture(t)
	c, e := New(context.Background(), cfg, p.clientKey)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := url.Parse(c.AuthURL("state", "nonce", "unused-verifier"))
	if e != nil {
		t.Fatal(e)
	}
	for k, v := range map[string]string{"state": "state", "nonce": "nonce", "client_id": "client", "redirect_uri": cfg.RedirectURI, "response_type": "code", "scope": "openid", "acr_values": AuthOnly, "prompt": "select_account"} {
		if raw.Query().Get(k) != v {
			t.Fatalf("authorization %s missing", k)
		}
	}
	for i := 0; i < 2; i++ {
		id, e := c.Complete(context.Background(), "code", "nonce", "unused")
		if e != nil {
			t.Fatal(e)
		}
		if id.Subject != "person-a" || id.Issuer != cfg.Issuer || id.Assurance.IAL != 0 || id.Assurance.AAL != 0 || id.Assurance.FAL != 0 || id.Assurance.AuthTime != nil || id.Assurance.Provenance != "logingov:"+cfg.Issuer {
			t.Fatal("incorrect identity or invented assurance")
		}
		b, _ := json.Marshal(id)
		if strings.Contains(string(b), "discard@") || strings.Contains(string(b), "private-access") {
			t.Fatal("claims leaked")
		}
		if i == 0 {
			key, _ := rsa.GenerateKey(rand.Reader, 2048)
			p.mu.Lock()
			p.providerKey = key
			p.kid = "rotated"
			p.mu.Unlock()
		}
	}
	if len(p.seen) != 2 {
		t.Fatal("client assertion was reused")
	}
}
func TestInvalidLoginGovTokensFailClosed(t *testing.T) {
	cases := map[string]map[string]any{
		"issuer": {"iss": "https://wrong.example"}, "audience": {"aud": "other"}, "nonce": {"nonce": "other"}, "expired": {"exp": time.Now().Add(-time.Minute).Unix()}, "future-issued": {"iat": time.Now().Add(time.Hour).Unix()}, "missing-iat": {"iat": 0}, "future-nbf": {"nbf": time.Now().Add(time.Hour).Unix()}, "missing-sub": {"sub": ""}, "large-sub": {"sub": strings.Repeat("x", 513)}, "authorized-party": {"aud": []string{"client", "other"}, "azp": "other"}, "missing-azp": {"aud": []string{"client", "other"}}, "code-hash": {"c_hash": "invalid"}, "access-hash": {"at_hash": "invalid"}, "missing-acr": {"acr": ""}, "wrong-acr": {"acr": "urn:acr.login.gov:verified"}, "claim-type": {"iat": "yesterday"},
	}
	for name, claims := range cases {
		t.Run(name, func(t *testing.T) {
			p, cfg := newFixture(t)
			p.claims = claims
			c, e := New(context.Background(), cfg, p.clientKey)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = c.Complete(context.Background(), "code", "nonce", ""); e == nil {
				t.Fatal("invalid identity accepted")
			}
		})
	}
}
func TestProviderHTTPBoundaries(t *testing.T) {
	for _, path := range []string{"/.well-known/openid-configuration", "/token", "/keys"} {
		t.Run(path, func(t *testing.T) {
			p, cfg := newFixture(t)
			p.paddingPath = path
			c, e := New(context.Background(), cfg, p.clientKey)
			if path == "/.well-known/openid-configuration" {
				if e == nil {
					t.Fatal("oversized discovery accepted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, e = c.Complete(context.Background(), "code", "nonce", ""); e == nil {
				t.Fatal("oversized provider response accepted")
			}
		})
	}
	p, cfg := newFixture(t)
	p.foreignEndpoint = true
	if _, e := New(context.Background(), cfg, p.clientKey); e == nil {
		t.Fatal("foreign JWKS accepted")
	}
	p.foreignEndpoint = false
	c, e := New(context.Background(), cfg, p.clientKey)
	if e != nil {
		t.Fatal(e)
	}
	p.failToken = true
	if _, e = c.Complete(context.Background(), "code", "nonce", ""); e == nil || strings.Contains(e.Error(), "private-details") {
		t.Fatal("unsafe provider error")
	}
	for _, args := range [][2]string{{"", "nonce"}, {"code", ""}} {
		if _, e = c.Complete(context.Background(), args[0], args[1], ""); e == nil {
			t.Fatal("empty transaction accepted")
		}
	}
	if _, e = New(context.Background(), validConfig(), nil); e == nil {
		t.Fatal("missing key accepted")
	}
}

func TestMalformedTokenResponseAndWrongSigningKeyRejected(t *testing.T) {
	for _, mode := range []string{"trailing-json", "wrong-key", "wrong-algorithm"} {
		t.Run(mode, func(t *testing.T) {
			p, cfg := newFixture(t)
			switch mode {
			case "trailing-json":
				p.malformedToken = true
			case "wrong-key":
				p.signingKey, _ = rsa.GenerateKey(rand.Reader, 2048)
			case "wrong-algorithm":
				p.algorithm = jose.RS512
			}
			c, e := New(context.Background(), cfg, p.clientKey)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = c.Complete(context.Background(), "code", "nonce", ""); e == nil {
				t.Fatal("malformed or unverifiable token response accepted")
			}
		})
	}
}
