package fixtureidp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/idme"
)

func TestFixtureWorksWithProductionOIDCAdapterWithoutInventingAssurance(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	issuer := "http://" + server.Listener.Addr().String()
	provider, err := New(Options{Issuer: issuer, RedirectURI: "http://127.0.0.1:8081/auth/idme/callback"})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = provider.Handler()
	server.Start()
	defer server.Close()
	adapter, err := idme.New(context.Background(), config.Config{Mode: "local", PublicURL: "http://127.0.0.1:8080", GatewayURL: "http://127.0.0.1:8081", Issuer: issuer, ClientID: "fixture-client", ClientSecret: "fixture-secret", Scope: "openid fixture", AllowFixture: true})
	if err != nil {
		t.Fatal(err)
	}
	state, nonce, verifier := strings.Repeat("s", 43), strings.Repeat("n", 43), strings.Repeat("v", 43)
	authorization, err := url.Parse(adapter.AuthURL(state, nonce, verifier))
	if err != nil {
		t.Fatal(err)
	}
	query := authorization.Query()
	query.Set("person_id", "person-a")
	authorization.RawQuery = query.Encode()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(authorization.String())
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 302 {
		t.Fatalf("authorization=%d", response.StatusCode)
	}
	callback, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if callback.Query().Get("state") != state {
		t.Fatal("authorization lost RP state")
	}
	identity, err := adapter.Complete(context.Background(), callback.Query().Get("code"), nonce, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if identity.Subject != "person-a" || identity.Issuer != issuer || identity.Assurance.AuthTime == nil || identity.Assurance.IAL != 0 || identity.Assurance.AAL != 0 || identity.Assurance.FAL != 0 || identity.Assurance.MappingVersion != "unknown" {
		t.Fatalf("fixture invented real identity assurance: %+v", identity)
	}
}
