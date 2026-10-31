package fixtureidp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"github.com/tauliang/cax/internal/logingov"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestLoginGovMockAuthenticatesSignedClientAndSeparatesPeople(t *testing.T) {
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	issuer := "http://" + server.Listener.Addr().String()
	redirect := "http://gateway.localhost:8081/auth/logingov/callback"
	p, e := New(Options{Issuer: issuer, ClientID: "client", RedirectURI: redirect, ClientPublicKey: &key.PublicKey})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = p.Handler()
	server.Start()
	defer server.Close()
	c, e := logingov.New(context.Background(), logingov.Config{Mode: "local", AllowFixture: true, Issuer: issuer, ClientID: "client", RedirectURI: redirect, Scope: "openid", ACRValues: logingov.AuthOnly}, key)
	if e != nil {
		t.Fatal(e)
	}
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, person := range []string{"person-a", "person-b", "person-a"} {
		u, _ := url.Parse(c.AuthURL(strings.Repeat("s", 43), strings.Repeat("n", 43), ""))
		q := u.Query()
		q.Set("person_id", person)
		u.RawQuery = q.Encode()
		response, e := browser.Get(u.String())
		if e != nil {
			t.Fatal(e)
		}
		response.Body.Close()
		if response.StatusCode != 302 {
			t.Fatal("authorize", response.StatusCode)
		}
		callback, _ := url.Parse(response.Header.Get("Location"))
		code := callback.Query().Get("code")
		id, e := c.Complete(context.Background(), code, strings.Repeat("n", 43), "")
		if e != nil || id.Subject != person || id.Assurance.AuthTime != nil {
			t.Fatal("mock identity/freshness incorrect", e)
		}
		if _, e = c.Complete(context.Background(), code, strings.Repeat("n", 43), ""); e == nil {
			t.Fatal("code reused")
		}
	}
}
