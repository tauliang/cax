// Package fixtureidp provides a local-only synthetic OIDC provider for offline
// acceptance tests. It establishes no real identity or assurance level.
package fixtureidp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/transient"
)

const (
	defaultIssuer   = "http://127.0.0.1:8089"
	defaultRedirect = "http://gateway.localhost:8081/auth/idme/callback"
	codeLifetime    = 5 * time.Minute
)

type Options struct {
	SyntheticProfile                            string
	ClientPublicKey                             *rsa.PublicKey
	Issuer, ClientID, ClientSecret, RedirectURI string
	PortalOrigin                                string
	Now                                         func() time.Time
}
type authorization struct {
	Scenario                                         string
	Subject, Nonce, Challenge, ClientID, RedirectURI string
	AuthTime                                         time.Time
}
type Provider struct {
	opts             Options
	signer           jose.Signer
	public           jose.JSONWebKeySet
	codes            *transient.Store[authorization]
	formAction       string
	clientAssertions *transient.Store[bool]
}

// New validates the explicitly local configuration before generating signing
// material or allowing authorization codes to be issued. Empty fields choose
// development fixture values, never an external provider.
func New(opts Options) (*Provider, error) {
	if opts.Issuer == "" {
		opts.Issuer = defaultIssuer
	}
	if opts.ClientID == "" {
		opts.ClientID = "fixture-client"
	}
	if opts.ClientSecret == "" {
		opts.ClientSecret = "fixture-secret"
	}
	if opts.RedirectURI == "" {
		opts.RedirectURI = defaultRedirect
	}
	if opts.PortalOrigin == "" {
		opts.PortalOrigin = "http://cax.localhost:8080"
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.ClientPublicKey != nil && (opts.ClientPublicKey.N == nil || opts.ClientPublicKey.N.BitLen() < 2048 || opts.ClientPublicKey.N.BitLen() > 8192 || opts.ClientPublicKey.E != 65537) {
		return nil, errors.New("invalid fixture client public key")
	}
	issuer, err := safeLocalURL(opts.Issuer)
	if err != nil || issuer.Scheme != "http" || (opts.SyntheticProfile == "" && issuer.Path != "" && issuer.Path != "/") || (opts.SyntheticProfile != "" && (!config.ValidSynthetic("local", opts.Issuer, opts.SyntheticProfile, true) || opts.ClientPublicKey != nil)) {
		return nil, errors.New("fixture issuer must be an HTTP loopback origin")
	}
	opts.Issuer = strings.TrimRight(opts.Issuer, "/")
	redirect, err := safeLocalURL(opts.RedirectURI)
	if err != nil || redirect.Path == "" || redirect.Path == "/" {
		return nil, errors.New("fixture redirect must be an explicit loopback callback URL")
	}
	portal, err := safeLocalURL(opts.PortalOrigin)
	if err != nil || (portal.Path != "" && portal.Path != "/") {
		return nil, errors.New("fixture portal must be an explicit loopback origin")
	}
	opts.PortalOrigin = strings.TrimRight(opts.PortalOrigin, "/")
	if !credential(opts.ClientID, 128) || !credential(opts.ClientSecret, 256) {
		return nil, errors.New("invalid fixture client credentials")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, errors.New("fixture signing key unavailable")
	}
	kid := "local-fixture-" + random()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", kid))
	if err != nil {
		return nil, errors.New("fixture signer unavailable")
	}
	return &Provider{clientAssertions: transient.New[bool](transient.Options{Capacity: 128, Lifetime: time.Minute, Now: opts.Now}), opts: opts, signer: signer, public: jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: kid, Use: "sig", Algorithm: "RS256"}}}, codes: transient.New[authorization](transient.Options{Capacity: 128, Lifetime: codeLifetime, Now: opts.Now}), formAction: "'self' " + redirect.Scheme + "://" + redirect.Host + " " + portal.Scheme + "://" + portal.Host}, nil
}
func safeLocalURL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || !loopback(u.Hostname()) {
		return nil, errors.New("invalid local URL")
	}
	return u, nil
}
func loopback(host string) bool {
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host).IsLoopback()
}
func credential(value string, limit int) bool {
	if len(value) == 0 || len(value) > limit {
		return false
	}
	for _, char := range value {
		if char < 33 || char > 126 {
			return false
		}
	}
	return true
}
func random() string {
	var value [32]byte
	_, _ = rand.Read(value[:])
	return base64.RawURLEncoding.EncodeToString(value[:])
}
func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

var opaquePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)
var verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

func canonicalChallenge(value string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(decoded) == 32 && base64.RawURLEncoding.EncodeToString(decoded) == value
}

// Handler returns the provider's discovery, selection, token, key, and health
// endpoints. It does not log request URLs, credentials, or codes.
func (p *Provider) Handler() http.Handler {
	mux := http.NewServeMux()
	prefix := ""
	if p.opts.SyntheticProfile != "" {
		prefix = "/synthetic"
	}
	mux.HandleFunc("GET "+prefix+"/.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET "+prefix+"/keys", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, p.public) })
	mux.HandleFunc("GET "+prefix+"/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "mode": "local-fixture"})
	})
	mux.HandleFunc(prefix+"/authorize", p.authorize)
	mux.HandleFunc(prefix+"/token", p.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; form-action "+p.formAction+"; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}
func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	methods := []string{"client_secret_post"}
	scopes := []string{"openid", "fixture"}
	claims := []string{"iss", "sub", "aud", "iat", "exp", "nonce", "auth_time"}
	if p.opts.ClientPublicKey != nil {
		methods = []string{"private_key_jwt"}
		scopes = []string{"openid"}
		claims = []string{"iss", "sub", "aud", "iat", "exp", "nonce", "acr"}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"issuer": p.opts.Issuer, "authorization_endpoint": p.opts.Issuer + "/authorize", "token_endpoint": p.opts.Issuer + "/token", "jwks_uri": p.opts.Issuer + "/keys",
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}, "token_endpoint_auth_methods_supported": methods, "code_challenge_methods_supported": []string{"S256"}, "scopes_supported": scopes, "claims_supported": claims,
	})
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func failure(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}
func method(w http.ResponseWriter, r *http.Request, want string) bool {
	if r.Method == want {
		return true
	}
	w.Header().Set("Allow", want)
	failure(w, http.StatusMethodNotAllowed, "invalid_request")
	return false
}
func onlyFields(values url.Values, allowed map[string]bool) bool {
	for key, items := range values {
		if !allowed[key] || len(items) != 1 {
			return false
		}
	}
	return true
}

var authAllowed = map[string]bool{"response_type": true, "client_id": true, "redirect_uri": true, "scope": true, "state": true, "nonce": true, "code_challenge": true, "code_challenge_method": true, "person_id": true, "cancel": true}
var tokenAllowed = map[string]bool{"grant_type": true, "client_id": true, "client_secret": true, "redirect_uri": true, "code": true, "code_verifier": true}

var jwtAuthAllowed = map[string]bool{"response_type": true, "client_id": true, "redirect_uri": true, "scope": true, "state": true, "nonce": true, "acr_values": true, "prompt": true, "person_id": true, "cancel": true}
var jwtTokenAllowed = map[string]bool{"grant_type": true, "code": true, "client_assertion": true, "client_assertion_type": true}

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodGet) {
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	allowed := authAllowed
	if p.opts.SyntheticProfile != "" {
		allowed = make(map[string]bool, len(authAllowed)+1)
		for k, v := range authAllowed {
			allowed[k] = v
		}
		allowed["scenario"] = true
	}
	validBinding := values.Get("code_challenge_method") == "S256" && canonicalChallenge(values.Get("code_challenge"))
	if p.opts.ClientPublicKey != nil {
		allowed = jwtAuthAllowed
		validBinding = values.Get("prompt") == "select_account" && values.Get("acr_values") == logingov.AuthOnly
	}
	if err != nil || len(r.URL.RawQuery) > 4096 || !onlyFields(values, allowed) || values.Get("response_type") != "code" || !equal(values.Get("client_id"), p.opts.ClientID) || values.Get("redirect_uri") != p.opts.RedirectURI || !opaquePattern.MatchString(values.Get("state")) || !opaquePattern.MatchString(values.Get("nonce")) || !validBinding {
		failure(w, 400, "invalid_request")
		return
	}
	scopes := strings.Fields(values.Get("scope"))
	validScope := len(scopes) == 2 && ((scopes[0] == "openid" && scopes[1] == "fixture") || (scopes[0] == "fixture" && scopes[1] == "openid"))
	if p.opts.ClientPublicKey != nil {
		validScope = values.Get("scope") == "openid"
	}
	if !validScope {
		failure(w, 400, "invalid_scope")
		return
	}
	scenario := values.Get("scenario")
	if p.opts.SyntheticProfile != "" {
		if scenario == "" {
			scenario = "unknown"
		}
		switch scenario {
		case "unknown", "insufficient", "stale", "sufficient", "stepup", "cancel", "error":
		default:
			failure(w, 400, "invalid_request")
			return
		}
	}
	person, cancel := values.Get("person_id"), values.Get("cancel")
	if (person != "" && person != "person-a" && person != "person-b") || (cancel != "" && cancel != "true") || (cancel != "" && person != "") {
		failure(w, 400, "invalid_request")
		return
	}
	callback, _ := url.Parse(p.opts.RedirectURI)
	result := url.Values{"state": {values.Get("state")}}
	if cancel == "true" || scenario == "cancel" || scenario == "error" {
		result.Set("error", "access_denied")
		if scenario == "error" {
			result.Set("error", "temporarily_unavailable")
		}
		callback.RawQuery = result.Encode()
		http.Redirect(w, r, callback.String(), 302)
		return
	}
	if person == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if p.opts.SyntheticProfile != "" {
			delete(values, "scenario")
			_ = syntheticSelection.Execute(w, values)
		} else if p.opts.ClientPublicKey != nil {
			_ = jwtSelection.Execute(w, values)
		} else {
			_ = selection.Execute(w, values)
		}
		return
	}
	code := random()
	if err := p.codes.Put(code, authorization{Scenario: scenario, Subject: person, Nonce: values.Get("nonce"), Challenge: values.Get("code_challenge"), ClientID: p.opts.ClientID, RedirectURI: p.opts.RedirectURI, AuthTime: p.opts.Now()}); err != nil {
		failure(w, 503, "temporarily_unavailable")
		return
	}
	result.Set("code", code)
	callback.RawQuery = result.Encode()
	http.Redirect(w, r, callback.String(), 302)
}

var selection = template.Must(template.New("selection").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8" /><meta name="viewport" content="width=device-width, initial-scale=1" /><title>Local OIDC fixture — not real ID.me</title></head>
<body><main><h1>Local OIDC fixture — not real ID.me</h1><p>Choose a synthetic test person for this local demonstration. This fixture performs no identity verification and returns no personal information.</p>
<form action="/authorize" method="get">{{range $name,$values:=.}}<input type="hidden" name="{{$name}}" value="{{index $values 0}}" />{{end}}
<button type="submit" name="person_id" value="person-a">Sign in as Person A</button>
<button type="submit" name="person_id" value="person-b">Sign in as Person B</button>
<button type="submit" name="cancel" value="true">Cancel</button></form></main></body></html>`))

var jwtSelection = template.Must(template.New("jwt-selection").Parse(strings.ReplaceAll(selection.Tree.Root.String(), "Local OIDC fixture — not real ID.me", "Local Login.gov fixture — not real Login.gov")))

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, http.MethodPost) {
		return
	}
	content, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || content != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
		failure(w, 400, "invalid_request")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	allowed := tokenAllowed
	if p.opts.ClientPublicKey != nil {
		allowed = jwtTokenAllowed
	}
	if err := r.ParseForm(); err != nil || !onlyFields(r.PostForm, allowed) {
		failure(w, 400, "invalid_request")
		return
	}
	values := r.PostForm
	if p.opts.ClientPublicKey != nil {
		if !p.verifyClientAssertion(values) {
			failure(w, 401, "invalid_client")
			return
		}
	} else if !equal(values.Get("client_id"), p.opts.ClientID) || !equal(values.Get("client_secret"), p.opts.ClientSecret) {
		failure(w, 401, "invalid_client")
		return
	}
	legacyBinding := values.Get("redirect_uri") == p.opts.RedirectURI && verifierPattern.MatchString(values.Get("code_verifier"))
	if values.Get("grant_type") != "authorization_code" || !opaquePattern.MatchString(values.Get("code")) || (p.opts.ClientPublicKey == nil && !legacyBinding) {
		failure(w, 400, "invalid_grant")
		return
	}
	code, ok := p.codes.Get(values.Get("code"))
	hash := sha256.Sum256([]byte(values.Get("code_verifier")))
	challenge := base64.RawURLEncoding.EncodeToString(hash[:])
	if !ok || (p.opts.ClientPublicKey == nil && (!equal(code.Challenge, challenge) || !equal(code.ClientID, values.Get("client_id")) || code.RedirectURI != values.Get("redirect_uri"))) || (p.opts.ClientPublicKey != nil && code.ClientID != p.opts.ClientID) {
		failure(w, 400, "invalid_grant")
		return
	}
	code, ok = p.codes.Take(values.Get("code"))
	if !ok {
		failure(w, 400, "invalid_grant")
		return
	}
	now := p.opts.Now()
	claims := map[string]any{"iss": p.opts.Issuer, "sub": code.Subject, "aud": code.ClientID, "iat": now.Unix(), "exp": now.Add(codeLifetime).Unix(), "nonce": code.Nonce, "auth_time": code.AuthTime.Unix()}
	if p.opts.SyntheticProfile != "" {
		claims["fixture_profile"] = p.opts.SyntheticProfile
		claims["fixture_scenario"] = code.Scenario
		if code.Scenario == "stale" {
			claims["auth_time"] = code.AuthTime.Add(-2 * time.Minute).Unix()
		}
	}
	if p.opts.ClientPublicKey != nil {
		delete(claims, "auth_time")
		claims["acr"] = logingov.AuthOnly
	}
	signed, err := jwt.Signed(p.signer).Claims(claims).Serialize()
	if err != nil {
		failure(w, 503, "temporarily_unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"access_token": random(), "token_type": "Bearer", "expires_in": 300, "id_token": signed})
}

func (p *Provider) verifyClientAssertion(values url.Values) bool {
	if values.Get("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" || len(values.Get("client_assertion")) > 8192 {
		return false
	}
	parsed, err := jwt.ParseSigned(values.Get("client_assertion"), []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return false
	}
	var claims jwt.Claims
	if err = parsed.Claims(p.opts.ClientPublicKey, &claims); err != nil {
		return false
	}
	now := p.opts.Now()
	if claims.ValidateWithLeeway(jwt.Expected{Issuer: p.opts.ClientID, Subject: p.opts.ClientID, AnyAudience: jwt.Audience{p.opts.Issuer + "/token"}, Time: now}, 0) != nil || claims.Expiry == nil || claims.Expiry.Time().After(now.Add(time.Minute)) || len(claims.Audience) != 1 || !opaquePattern.MatchString(claims.ID) {
		return false
	}
	return p.clientAssertions.Put(claims.ID, true) == nil
}

var syntheticSelection = template.Must(template.New("synthetic-selection").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Local stronger assurance simulation</title></head><body><main><h1>Local stronger assurance simulation</h1><p>Synthetic fixture only. No real identity proofing. Profile synthetic-validated-v1; evidence provenance synthetic:fixture. Agency grants remain required.</p><form action="/synthetic/authorize" method="get">{{range $name,$values:=.}}<input type="hidden" name="{{$name}}" value="{{index $values 0}}">{{end}}<label for="scenario">Simulation scenario</label><select id="scenario" name="scenario"><option value="unknown">Unknown evidence</option><option value="insufficient">Insufficient assurance</option><option value="stale">Stale authentication</option><option value="sufficient">Sufficient evidence</option><option value="stepup">Successful step-up</option><option value="cancel">Cancellation</option><option value="error">Provider failure</option></select><button name="person_id" value="person-a">Sign in as Person A</button><button name="person_id" value="person-b">Sign in as Person B</button><button name="cancel" value="true">Cancel</button></form></main></body></html>`))
