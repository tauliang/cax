package idme

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/tauliang/cax/internal/config"
)

// This fixture exercises real discovery/JWKS/token HTTP and signed JWTs.
// It never replaces evidence from ID.me's actual sandbox.
type provider struct {
	mu            sync.Mutex
	server        *httptest.Server
	key           *rsa.PrivateKey
	kid           string
	claims        map[string]any
	noToken       bool
	tokenFailure  bool
	discoveryBad  bool
	oversizedPath string
}

func fixture(t *testing.T) *provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &provider{key: key, kid: "one", claims: map[string]any{}}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			issuer := p.server.URL
			if p.discoveryBad {
				issuer = "https://wrong.example"
			}
			json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": p.server.URL + "/authorize", "token_endpoint": p.server.URL + "/token", "jwks_uri": p.server.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.key.PublicKey, KeyID: p.kid, Algorithm: "RS256", Use: "sig"}}})
		case "/token":
			r.ParseForm()
			if p.tokenFailure || r.Form.Get("code") != "code" || r.Form.Get("client_id") != "client" || r.Form.Get("client_secret") != "fixture-secret" || r.Form.Get("code_verifier") != strings.Repeat("v", 43) {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			claims := map[string]any{"iss": p.server.URL, "sub": "fixture-person", "aud": "client", "exp": time.Now().Add(5 * time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": "nonce", "email": "must-not-be-retained@example.test", "auth_time": time.Now().Unix()}
			for k, v := range p.claims {
				claims[k] = v
			}
			signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key}, (&jose.SignerOptions{}).WithHeader("kid", p.kid))
			if err != nil {
				t.Error(err)
				return
			}
			signed, err := jwt.Signed(signer).Claims(claims).Serialize()
			if err != nil {
				t.Error(err)
				return
			}
			payload := map[string]any{"access_token": "not-for-the-browser", "token_type": "Bearer", "expires_in": 300}
			if !p.noToken {
				payload["id_token"] = signed
			}
			json.NewEncoder(w).Encode(payload)
		default:
			w.WriteHeader(404)
		}
		if r.URL.Path == p.oversizedPath {
			// Trailing JSON whitespace exceeds the bound without changing the
			// protocol payload or relying on a Content-Length header.
			w.Write([]byte(strings.Repeat(" ", 65537)))
		}
	}))
	t.Cleanup(p.server.Close)
	return p
}

func (p *provider) cfg() config.Config {
	return config.Config{Mode: "local", PublicURL: "http://127.0.0.1:8080", GatewayURL: "http://127.0.0.1:8081", Issuer: p.server.URL, ClientID: "client", ClientSecret: "fixture-secret", Scope: "openid fixture", AllowFixture: true}
}

func TestDiscoveryPKCEAndValidatedIdentity(t *testing.T) {
	p := fixture(t)
	c, err := New(context.Background(), p.cfg())
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(c.AuthURL("flow-state", "nonce", strings.Repeat("v", 43)))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	for k, want := range map[string]string{"state": "flow-state", "nonce": "nonce", "response_type": "code", "code_challenge_method": "S256", "client_id": "client", "redirect_uri": "http://127.0.0.1:8081/auth/idme/callback", "scope": "openid fixture"} {
		if q.Get(k) != want {
			t.Fatalf("%s=%q want %q", k, q.Get(k), want)
		}
	}
	if len(q.Get("code_challenge")) != 43 {
		t.Fatal("missing S256 challenge")
	}
	identity, err := c.Complete(context.Background(), "code", "nonce", strings.Repeat("v", 43))
	if err != nil {
		t.Fatal(err)
	}
	if identity.Subject != "fixture-person" || identity.Issuer != p.server.URL {
		t.Fatalf("incorrect verified identity: %#v", identity)
	}
	if identity.Assurance.IAL != 0 || identity.Assurance.AAL != 0 || identity.Assurance.AuthTime == nil {
		t.Fatal("assurance invented or supplied auth time discarded")
	}
	encoded, _ := json.Marshal(identity)
	if strings.Contains(string(encoded), "must-not-be-retained") || strings.Contains(string(encoded), "not-for-the-browser") {
		t.Fatal("unneeded attributes or tokens retained")
	}
}

func TestInvalidTokensCannotEstablishIdentity(t *testing.T) {
	for _, tt := range []struct {
		name                  string
		claims                map[string]any
		noToken, tokenFailure bool
	}{
		{name: "wrong issuer", claims: map[string]any{"iss": "https://wrong.example"}},
		{name: "wrong audience", claims: map[string]any{"aud": "different-client"}},
		{name: "expired", claims: map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}},
		{name: "wrong nonce", claims: map[string]any{"nonce": "other"}},
		{name: "missing subject", claims: map[string]any{"sub": ""}},
		{name: "wrong authorized party", claims: map[string]any{"aud": []string{"client", "other"}, "azp": "other"}},
		{name: "missing authorized party", claims: map[string]any{"aud": []string{"client", "other"}}},
		{name: "future auth time", claims: map[string]any{"auth_time": time.Now().Add(time.Hour).Unix()}},
		{name: "future issuance", claims: map[string]any{"iat": time.Now().Add(time.Hour).Unix()}},
		{name: "missing issuance", claims: map[string]any{"iat": 0}},
		{name: "malformed auth time", claims: map[string]any{"auth_time": "today"}},
		{name: "token absent", noToken: true},
		{name: "exchange failed", tokenFailure: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := fixture(t)
			p.claims = tt.claims
			p.noToken = tt.noToken
			p.tokenFailure = tt.tokenFailure
			c, err := New(context.Background(), p.cfg())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Complete(context.Background(), "code", "nonce", strings.Repeat("v", 43)); err == nil {
				t.Fatal("invalid upstream response accepted")
			}
		})
	}
}

func TestUnsafeDiscoveryAndMissingProfileFailClosed(t *testing.T) {
	p := fixture(t)
	p.discoveryBad = true
	if _, err := New(context.Background(), p.cfg()); err == nil {
		t.Fatal("discovery issuer mismatch accepted")
	}
	cfg := p.cfg()
	cfg.Mode = "staging"
	if _, err := New(context.Background(), cfg); err == nil {
		t.Fatal("test fixture accepted in staging")
	}
}

func TestOversizedProviderResponsesFailClosed(t *testing.T) {
	for _, path := range []string{"/.well-known/openid-configuration", "/token", "/keys"} {
		t.Run(path, func(t *testing.T) {
			p := fixture(t)
			p.oversizedPath = path
			c, err := New(context.Background(), p.cfg())
			if path == "/.well-known/openid-configuration" {
				if err == nil {
					t.Fatal("oversized discovery response accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Complete(context.Background(), "code", "nonce", strings.Repeat("v", 43)); err == nil {
				t.Fatal("oversized provider response established identity")
			}
		})
	}
}

func TestProviderResponseLimitBoundary(t *testing.T) {
	for _, size := range []int{65536, 65537} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(strings.Repeat("x", size)))
			}))
			defer server.Close()
			client := &http.Client{Transport: providerTransport{}}
			response, err := client.Get(server.URL)
			if size > 65536 {
				if err == nil {
					response.Body.Close()
					t.Fatal("response over 64 KiB accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil || len(body) != 65536 {
				t.Fatal("response at limit was not preserved")
			}
		})
	}
}

func TestProviderKeyRolloverAndMissingFreshness(t *testing.T) {
	p := fixture(t)
	c, err := New(context.Background(), p.cfg())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(context.Background(), "code", "nonce", strings.Repeat("v", 43)); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.key = key
	p.kid = "rotated"
	p.claims["auth_time"] = nil
	p.mu.Unlock()
	identity, err := c.Complete(context.Background(), "code", "nonce", strings.Repeat("v", 43))
	if err != nil {
		t.Fatal(err)
	}
	if identity.Subject != "fixture-person" || identity.Assurance.AuthTime != nil {
		t.Fatal("rotation changed identity or invented freshness")
	}
	for _, args := range [][3]string{{"", "nonce", strings.Repeat("v", 43)}, {"code", "", strings.Repeat("v", 43)}, {"code", "nonce", "short"}} {
		if _, err := c.Complete(context.Background(), args[0], args[1], args[2]); err == nil {
			t.Fatal("incomplete transaction accepted")
		}
	}
}
