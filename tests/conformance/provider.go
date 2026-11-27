package conformance

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"

	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/fixtureidp"
	"github.com/tauliang/cax/internal/gateway"
	"github.com/tauliang/cax/internal/idme"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/trust"
)

// providerBoundary links actual local OIDC validation to the production gateway
// derivation/issuance primitives. Introspection remains the controlled fixture;
// this is not evidence for HTTP gateway login/consent ordering or human MFA.
func (r *runner) providerBoundary() {
	if r.c.Provider == "synthetic" {
		return
	}
	r.test("offline-oidc-validated-identity-to-encrypted-agency-assertion", func() error {
		server := httptest.NewUnstartedServer(nil)
		defer server.Close()
		issuer := "http://" + server.Listener.Addr().String()
		redirect := "http://127.0.0.1:8081/auth/" + r.c.Provider + "/callback"
		opts := fixtureidp.Options{Issuer: issuer, ClientID: token(), ClientSecret: token(), RedirectURI: redirect}
		var key *rsa.PrivateKey
		var e error
		if r.c.Provider == "logingov" {
			key, e = rsa.GenerateKey(rand.Reader, 2048)
			if e != nil {
				return e
			}
			opts.ClientPublicKey = &key.PublicKey
		}
		fixture, e := fixtureidp.New(opts)
		if e != nil {
			return e
		}
		rawIDToken := ""
		server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/token" {
				fixture.Handler().ServeHTTP(w, req)
				return
			}
			record := httptest.NewRecorder()
			fixture.Handler().ServeHTTP(record, req)
			var body struct {
				IDToken string `json:"id_token"`
			}
			json.Unmarshal(record.Body.Bytes(), &body)
			if body.IDToken != "" {
				rawIDToken = body.IDToken
			}
			for name, values := range record.Header() {
				for _, value := range values {
					w.Header().Add(name, value)
				}
			}
			w.WriteHeader(record.Code)
			w.Write(record.Body.Bytes())
		})
		server.Start()
		var client gateway.Client
		if r.c.Provider == "logingov" {
			client, e = logingov.New(r.ctx, logingov.Config{Mode: "local", AllowFixture: true, Issuer: issuer, ClientID: opts.ClientID, RedirectURI: redirect, Scope: "openid", ACRValues: logingov.AuthOnly}, key)
		} else {
			client, e = idme.New(r.ctx, config.Config{Mode: "local", PublicURL: "http://127.0.0.1:8080", GatewayURL: "http://127.0.0.1:8081", Issuer: issuer, ClientID: opts.ClientID, ClientSecret: opts.ClientSecret, Scope: "openid fixture", AllowFixture: true})
		}
		if e != nil {
			return e
		}
		state, nonce, verifier := token(), token(), token()
		target, e := url.Parse(client.AuthURL(state, nonce, verifier))
		if e != nil {
			return e
		}
		q := target.Query()
		q.Set("person_id", "person-a")
		target.RawQuery = q.Encode()
		browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		response, e := browser.Get(target.String())
		if e != nil {
			return e
		}
		response.Body.Close()
		if response.StatusCode != 302 {
			return errCase
		}
		callback, e := url.Parse(response.Header.Get("Location"))
		if e != nil || callback.Query().Get("state") != state {
			return errCase
		}
		identity, e := client.Complete(r.ctx, callback.Query().Get("code"), nonce, verifier)
		if e != nil {
			return e
		}
		if identity.Issuer != issuer || identity.Subject == "" || identity.Assurance.IAL != 0 || identity.Assurance.AAL != 0 || identity.Assurance.FAL != 0 || rawIDToken == "" {
			return errCase
		}
		if (r.c.Provider == "logingov" && (identity.Assurance.AuthTime != nil || identity.Assurance.MappingVersion != "logingov-auth-only-v1")) || (r.c.Provider == "idme" && (identity.Assurance.AuthTime == nil || identity.Assurance.MappingVersion != "unknown")) {
			return errCase
		}
		if _, e = client.Complete(r.ctx, callback.Query().Get("code"), nonce, verifier); e == nil {
			return errCase
		}
		subject, e := trust.DeriveSubject(r.gateway.Derivation, identity.Issuer, identity.Subject, r.c.Provider, r.c.Agency)
		if e != nil {
			return e
		}
		if e = r.enroll(subject, "active"); e != nil {
			return e
		}
		for _, action := range []string{"status", "launch"} {
			status, e := r.status(subject, action, "v2", func(a *trust.Assertion) { a.Assurance = identity.Assurance })
			if e != nil || status.Effect != "allow" {
				return errCase
			}
		}
		input, e := r.input(subject, "status", nil)
		if e != nil {
			return e
		}
		input.Assertion = rawIDToken
		code, _, e := r.send(r.client, "/federation/v2/access-status:batch", input)
		return expect(code, 403, e)
	})
}
