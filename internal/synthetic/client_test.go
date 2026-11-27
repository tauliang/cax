package synthetic

import (
	"context"
	"fmt"
	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/fixtureidp"
	"github.com/tauliang/cax/internal/identity"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestValidatedScenarioMapping(t *testing.T) {
	for _, scenario := range []string{"unknown", "insufficient", "stale", "sufficient", "stepup", "cancel", "error"} {
		t.Run(scenario, func(t *testing.T) {
			s := httptest.NewServer(http.NotFoundHandler())
			defer s.Close()
			p, e := fixtureidp.New(fixtureidp.Options{Issuer: s.URL + "/synthetic", SyntheticProfile: "synthetic-validated-v1", RedirectURI: "http://gateway.localhost:8081/auth/synthetic/callback"})
			if e != nil {
				t.Fatal(e)
			}
			s.Config.Handler = p.Handler()
			c, e := New(context.Background(), config.Config{Mode: "local", AllowFixture: true, SyntheticProfile: "synthetic-validated-v1", Issuer: s.URL + "/synthetic", ClientID: "fixture-client", ClientSecret: "fixture-secret", Scope: "openid fixture", GatewayURL: "http://gateway.localhost:8081", PublicURL: "http://cax.localhost:8080"})
			if e != nil {
				t.Fatal(e)
			}
			nonce := strings.Repeat("n", 43)
			verifier := strings.Repeat("v", 43)
			u, _ := url.Parse(c.AuthURL(strings.Repeat("s", 43), nonce, verifier))
			q := u.Query()
			q.Set("person_id", "person-a")
			q.Set("scenario", scenario)
			u.RawQuery = q.Encode()
			browser := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			r, e := browser.Get(u.String())
			if e != nil {
				t.Fatal(e)
			}
			r.Body.Close()
			if r.StatusCode != 302 {
				t.Fatal(r.StatusCode)
			}
			callback, _ := url.Parse(r.Header.Get("Location"))
			if scenario == "cancel" || scenario == "error" {
				if callback.Query().Get("error") == "" {
					t.Fatal("missing failure")
				}
				return
			}
			i, e := c.Complete(context.Background(), callback.Query().Get("code"), nonce, verifier)
			if e != nil {
				t.Fatal(e)
			}
			rule := federation.ActionRequirement{Version: "2.0.0", Action: "launch", AAL: 2, MaxAuthAgeSeconds: 60, AcceptedCSPs: []string{"synthetic"}, VerificationCapability: "provider_continuation"}
			want := scenario == "sufficient" || scenario == "stepup"
			if c.VerifiedEvidence(i, rule, time.Now()) != want {
				t.Fatalf("wrong result for %s: %+v", scenario, i.Assurance)
			}
			if want && (i.Assurance.Provenance != "synthetic:fixture" || i.Assurance.MappingVersion != "synthetic-validated-v1" || i.Assurance.AuthTime == nil || i.Assurance.VerifiedAt == nil) {
				t.Fatal("missing validated provenance")
			}
			if _, e = c.Complete(context.Background(), callback.Query().Get("code"), nonce, verifier); e == nil {
				t.Fatal("code reused")
			}
		})
	}
}

func TestSyntheticRejectsUnsupportedConfigAndDiscovery(t *testing.T) {
	for _, c := range []config.Config{{}, {Mode: "staging", Issuer: "http://127.0.0.1:8089/synthetic", AllowFixture: true, SyntheticProfile: "synthetic-validated-v1"}, {Mode: "local", Issuer: "https://idp.int.identitysandbox.gov/", AllowFixture: true, SyntheticProfile: "synthetic-validated-v1"}} {
		if _, e := New(context.Background(), c); e == nil {
			t.Fatal("unsafe config admitted")
		}
	}
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	c := config.Config{Mode: "local", Issuer: s.URL + "/synthetic", AllowFixture: true, SyntheticProfile: "synthetic-validated-v1", ClientID: "fixture-client", ClientSecret: "fixture-secret", Scope: "openid fixture", GatewayURL: "http://gateway.localhost:8081", PublicURL: "http://cax.localhost:8080"}
	if _, e := New(context.Background(), c); e == nil {
		t.Fatal("missing discovery accepted")
	}
	for _, endpoint := range []string{"https://idp.int.identitysandbox.gov/token", s.URL + "/token", s.URL + "/synthetic/token?scenario=sufficient"} {
		s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q,"id_token_signing_alg_values_supported":["RS256"]}`, c.Issuer, c.Issuer+"/authorize", endpoint, c.Issuer+"/keys")
		})
		if _, e := New(context.Background(), c); e == nil {
			t.Fatal("untrusted endpoint accepted")
		}
	}
}
func TestEvidenceIsBoundToProfileIssuerAndSecurityTime(t *testing.T) {
	c := &Client{issuer: "http://127.0.0.1:8089/synthetic"}
	now := time.Now()
	fresh := now.Add(-time.Second)
	r := federation.ActionRequirement{Version: "2.0.0", Action: "launch", AcceptedCSPs: []string{"synthetic"}, AAL: 2, MaxAuthAgeSeconds: 60, VerificationCapability: "provider_continuation"}
	i := identity.Identity{Issuer: c.issuer, Assurance: federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &fresh, VerifiedAt: &now}}
	if !c.VerifiedEvidence(i, r, now) {
		t.Fatal("valid fixture refused")
	}
	for _, change := range []func(*identity.Identity){func(i *identity.Identity) { i.Issuer = "https://idp.int.identitysandbox.gov/" }, func(i *identity.Identity) { i.Assurance.Provenance = "logingov:auth-only" }, func(i *identity.Identity) { i.Assurance.MappingVersion = "unknown" }, func(i *identity.Identity) { i.Assurance.VerifiedAt = nil }, func(i *identity.Identity) { i.Assurance.AuthTime = nil }, func(i *identity.Identity) { future := now.Add(time.Second); i.Assurance.VerifiedAt = &future }, func(i *identity.Identity) { future := now.Add(time.Second); i.Assurance.AuthTime = &future }, func(i *identity.Identity) { i.Assurance.AAL = 1 }} {
		bad := i
		change(&bad)
		if c.VerifiedEvidence(bad, r, now) {
			t.Fatal("untrusted evidence accepted")
		}
	}
	if c.VerifiedEvidence(i, r, fresh.Add(time.Minute)) {
		t.Fatal("exclusive freshness expiry accepted")
	}
	r.IAL = 1
	if c.SupportsVerification(r) {
		t.Fatal("unsupported proofing promised")
	}
	r.IAL = 0
	r.AcceptedCSPs = []string{"logingov"}
	if c.VerifiedEvidence(i, r, now) {
		t.Fatal("foreign CSP accepted")
	}
}
