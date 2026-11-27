package logingov

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/identity"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Client struct {
	config            Config
	key               *rsa.PrivateKey
	http              *http.Client
	authURL, tokenURL string
	verifier          *oidc.IDTokenVerifier
}

// providerTransport bounds both compressed and streamed responses as delivered
// by Go's HTTP transport before any OIDC decoder receives them.
type providerTransport struct{}

func (providerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	response, e := http.DefaultTransport.RoundTrip(r)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	body, e := io.ReadAll(io.LimitReader(response.Body, 65537))
	if e != nil || len(body) > 65536 {
		return nil, errors.New("logingov: provider response unavailable")
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	response.ContentLength = int64(len(body))
	return response, nil
}
func New(ctx context.Context, cfg Config, key *rsa.PrivateKey) (*Client, error) {
	if err := Validate(cfg); err != nil {
		return nil, err
	}
	if !validKey(key) {
		return nil, errors.New("logingov: signing key unavailable")
	}
	if cfg.Issuer == SandboxIssuer || cfg.ClientCertificate != "" {
		if err := ValidateSigningCertificate(cfg.ClientCertificate, key, time.Now()); err != nil {
			return nil, err
		}
	}
	base, _ := url.Parse(cfg.Issuer)
	client := &http.Client{Timeout: 5 * time.Second, Transport: providerTransport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	provider, e := oidc.NewProvider(oidc.ClientContext(ctx, client), cfg.Issuer)
	if e != nil {
		return nil, errors.New("logingov: discovery unavailable")
	}
	var metadata struct {
		Keys string `json:"jwks_uri"`
	}
	if e = provider.Claims(&metadata); e != nil {
		return nil, errors.New("logingov: invalid discovery")
	}
	endpoint := provider.Endpoint()
	for _, raw := range []string{endpoint.AuthURL, endpoint.TokenURL, metadata.Keys} {
		u, e := url.Parse(raw)
		if e != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.Path == "" {
			return nil, errors.New("logingov: untrusted provider endpoint")
		}
	}
	return &Client{config: cfg, key: key, http: client, authURL: endpoint.AuthURL, tokenURL: endpoint.TokenURL, verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID, SupportedSigningAlgs: []string{oidc.RS256}})}, nil
}
func (c *Client) AuthURL(state, nonce, verifier string) string {
	q := url.Values{"response_type": {"code"}, "client_id": {c.config.ClientID}, "redirect_uri": {c.config.RedirectURI}, "scope": {c.config.Scope}, "acr_values": {c.config.ACRValues}, "prompt": {"select_account"}, "state": {state}, "nonce": {nonce}}
	return c.authURL + "?" + q.Encode()
}
func newClientAssertion(clientID, tokenURL string, key *rsa.PrivateKey, now time.Time) (string, error) {
	var random [32]byte
	if _, e := rand.Read(random[:]); e != nil {
		return "", e
	}
	signer, e := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if e != nil {
		return "", e
	}
	return jwt.Signed(signer).Claims(jwt.Claims{Issuer: clientID, Subject: clientID, Audience: jwt.Audience{tokenURL}, IssuedAt: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(time.Minute)), ID: base64.RawURLEncoding.EncodeToString(random[:])}).Serialize()
}
func (c *Client) Complete(ctx context.Context, code, nonce, verifier string) (identity.Identity, error) {
	fail := func() (identity.Identity, error) {
		return identity.Identity{}, errors.New("logingov: authentication failed")
	}
	if code == "" || nonce == "" || len(code) > 4096 || len(nonce) > 128 {
		return fail()
	}
	assertion, e := newClientAssertion(c.config.ClientID, c.tokenURL, c.key, time.Now())
	if e != nil {
		return fail()
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_assertion": {assertion}, "client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}}
	request, e := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, bytes.NewBufferString(form.Encode()))
	if e != nil {
		return fail()
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, e := c.http.Do(request)
	if e != nil {
		return fail()
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fail()
	}
	var tokens struct {
		Access string `json:"access_token"`
		Type   string `json:"token_type"`
		ID     string `json:"id_token"`
	}
	decoder := json.NewDecoder(response.Body)
	if e = decoder.Decode(&tokens); e != nil || tokens.Access == "" || tokens.ID == "" || tokens.Type != "Bearer" {
		return fail()
	}
	var trailing any
	if e = decoder.Decode(&trailing); e != io.EOF {
		return fail()
	}
	token, e := c.verifier.Verify(oidc.ClientContext(ctx, c.http), tokens.ID)
	if e != nil {
		return fail()
	}
	now := time.Now()
	if token.Subject == "" || len(token.Subject) > 512 || subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(nonce)) != 1 || token.IssuedAt.Unix() <= 0 || token.IssuedAt.After(now.Add(30*time.Second)) || !token.Expiry.After(token.IssuedAt) {
		return fail()
	}
	var claims struct {
		AZP       string `json:"azp"`
		ACR       string `json:"acr"`
		NotBefore *int64 `json:"nbf"`
		CodeHash  string `json:"c_hash"`
	}
	if e = token.Claims(&claims); e != nil || claims.ACR != c.config.ACRValues || (len(token.Audience) > 1 && claims.AZP != c.config.ClientID) || (claims.AZP != "" && claims.AZP != c.config.ClientID) {
		return fail()
	}
	if claims.NotBefore != nil && (*claims.NotBefore <= 0 || time.Unix(*claims.NotBefore, 0).After(now.Add(30*time.Second))) {
		return fail()
	}
	if token.AccessTokenHash != "" {
		if e = token.VerifyAccessToken(tokens.Access); e != nil {
			return fail()
		}
	}
	if claims.CodeHash != "" {
		h := sha256.Sum256([]byte(code))
		if subtle.ConstantTimeCompare([]byte(claims.CodeHash), []byte(base64.RawURLEncoding.EncodeToString(h[:16]))) != 1 {
			return fail()
		}
	}
	id := identity.Identity{Issuer: token.Issuer, Subject: token.Subject, Assurance: federation.Assurance{Provenance: "logingov:" + c.config.Issuer, MappingVersion: "logingov-auth-only-v1"}}
	if c.config.ObserveClaims != nil {
		if report, err := summarizeClaims(token, id.Assurance); err == nil {
			c.config.ObserveClaims(report)
		}
	}
	return id, nil
}
