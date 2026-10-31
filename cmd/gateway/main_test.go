package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/fixtureidp"
	"github.com/tauliang/cax/internal/runtimeapp"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

type fixture struct {
	settings     runtimeapp.Settings
	env          map[string]string
	manifestPath string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	manifest := filepath.Join(dir, "config.jws")
	m, err := deployment.SetupLocal(root, manifest)
	must(t, err)
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	p, err := fixtureidp.New(fixtureidp.Options{Issuer: server.URL, ClientID: "fixture-client", ClientSecret: "fixture-secret", RedirectURI: m.GatewayPublicURL + "/auth/idme/callback"})
	must(t, err)
	server.Config.Handler = p.Handler()
	m.IDMEIssuer = server.URL
	f := &fixture{settings: runtimeapp.Settings{Manifest: m, KeysDir: root}, manifestPath: manifest, env: map[string]string{"CAX_MODE": "local", "CAX_ALLOW_FIXTURE": "true", "CAX_KEYS_DIR": root, "CAX_CONFIG_FILE": manifest, "CAX_CONFIG_SIGNER": filepath.Join(root, "public", "config-signing.jwk"), "IDME_CLIENT_ID": "fixture-client", "IDME_CLIENT_SECRET": "fixture-secret", "IDME_SCOPE": "openid fixture", "IDME_ISSUER": "https://attacker.example/ignored"}}
	f.write(t)
	return f
}
func (f *fixture) get(key string) string { return f.env[key] }
func (f *fixture) write(t *testing.T) {
	t.Helper()
	keys, err := trust.LoadKeys(filepath.Join(f.settings.KeysDir, "authority", "signing"))
	must(t, err)
	token, err := trust.Sign(f.settings.Manifest, keys.Signing, "cax-config+jws")
	must(t, err)
	must(t, os.WriteFile(f.manifestPath, []byte(token), 0644))
}

func TestBuildLoadsOwnKeysPinnedRolesAndRealOIDCDiscovery(t *testing.T) {
	f := setup(t)
	listeners, err := Build(context.Background(), f.settings, f.get)
	must(t, err)
	if len(listeners) != 2 || listeners[0].Addr != "127.0.0.1:8081" || listeners[0].TLS != nil || listeners[1].Addr != "127.0.0.1:9441" || listeners[1].TLS == nil || listeners[1].TLS.MinVersion != tls.VersionTLS13 {
		t.Fatal("local public/internal listener boundaries changed")
	}
	w := httptest.NewRecorder()
	listeners[0].Handler.ServeHTTP(w, httptest.NewRequest("GET", "http://gateway.localhost:8081/readyz", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	identity, err := transport.LoadIdentity(f.settings.KeysDir, "cax")
	must(t, err)
	cert, err := x509.ParseCertificate(identity.Certificate.Certificate[0])
	must(t, err)
	body, _ := json.Marshal(federation.LoginRequest{State: "portal-state", Binding: "flow-binding", ReturnURL: f.settings.Manifest.PortalURL + "/auth/complete"})
	r := httptest.NewRequest("POST", "https://gateway.localhost:9441/internal/v1/login-transactions", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	w = httptest.NewRecorder()
	listeners[1].Handler.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var started federation.LoginStart
	must(t, json.Unmarshal(w.Body.Bytes(), &started))
	w = httptest.NewRecorder()
	listeners[0].Handler.ServeHTTP(w, httptest.NewRequest("GET", "http://gateway.localhost:8081/auth/start?transaction="+url.QueryEscape(started.Transaction), nil))
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	destination, err := url.Parse(w.Header().Get("Location"))
	must(t, err)
	if !strings.HasPrefix(destination.String(), f.settings.Manifest.IDMEIssuer+"/authorize?") || destination.Query().Get("code_challenge_method") != "S256" || destination.Query().Get("state") == "portal-state" {
		t.Fatal("runtime failed to use signed issuer and real PKCE adapter")
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "gw_login" && cookie.Secure {
			t.Fatal("local HTTP flow cookie cannot require TLS")
		}
	}
}

func TestBuildRejectsUntrustedOrIncompleteRuntimeInputs(t *testing.T) {
	f := setup(t)
	for _, name := range []string{"IDME_CLIENT_ID", "IDME_CLIENT_SECRET", "IDME_SCOPE"} {
		previous := f.env[name]
		delete(f.env, name)
		if _, err := Build(context.Background(), f.settings, f.get); err == nil {
			t.Fatalf("missing %s admitted", name)
		}
		f.env[name] = previous
	}
	f.env["CAX_ALLOW_FIXTURE"] = "false"
	if _, err := Build(context.Background(), f.settings, f.get); err == nil {
		t.Fatal("fixture without opt-in admitted")
	}
	f.env["CAX_ALLOW_FIXTURE"] = "true"
	f.env["CAX_ALLOW_FIXTURE"] = "yes"
	if _, err := Build(context.Background(), f.settings, f.get); err == nil {
		t.Fatal("ambiguous fixture opt-in admitted")
	}
	f.env["CAX_ALLOW_FIXTURE"] = "true"
	for _, change := range []func(*runtimeapp.Settings){
		func(s *runtimeapp.Settings) { s.KeysDir = filepath.Join(t.TempDir(), "missing") },
		func(s *runtimeapp.Settings) { s.Manifest.ExpiresAt = time.Now().Add(-time.Second) },
		func(s *runtimeapp.Settings) { s.Manifest.CAXSigning.Key = "not-a-public-key" },
		func(s *runtimeapp.Settings) { s.Manifest.GatewaySigning = s.Manifest.CAXSigning },
		func(s *runtimeapp.Settings) { s.Manifest.Mode = "staging" },
		func(s *runtimeapp.Settings) { s.Manifest.GatewayPublicURL = "http://attacker.example:8081" },
		func(s *runtimeapp.Settings) {
			s.Manifest.Agencies = append([]deployment.Agency(nil), s.Manifest.Agencies...)
			s.Manifest.Agencies[0].Encryption.Key = s.Manifest.CAXSigning.Key
		},
		func(s *runtimeapp.Settings) {
			s.Manifest.Agencies = append([]deployment.Agency(nil), s.Manifest.Agencies...)
			s.Manifest.Agencies[0].ServiceID = ""
		},
	} {
		s := f.settings
		change(&s)
		if _, err := Build(context.Background(), s, f.get); err == nil {
			t.Fatal("unsafe runtime settings admitted")
		}
	}
	for _, name := range []string{"gateway/tls.key", "gateway/agency-a.derivation"} {
		path := filepath.Join(f.settings.KeysDir, name)
		backup := path + ".backup"
		must(t, os.Rename(path, backup))
		if _, err := Build(context.Background(), f.settings, f.get); err == nil {
			t.Fatal("missing private service material admitted")
		}
		must(t, os.Rename(backup, path))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Build(ctx, f.settings, f.get); err == nil {
		t.Fatal("cancelled provider discovery reported ready")
	}
}

func TestListenerPlansEnforcePublicTLSAndConfigurationExpiry(t *testing.T) {
	f := setup(t)
	identity, err := transport.LoadIdentity(f.settings.KeysDir, "gateway")
	must(t, err)
	s := f.settings
	s.Manifest.Mode = "staging"
	s.Manifest.GatewayPublicURL = "https://gateway.example:443"
	s.Manifest.GatewayInternalURL = "https://gateway-internal.example:9441"
	s.Manifest.ExpiresAt = time.Now().Add(-time.Second)
	listeners, err := listenerPlan(s, identity, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	must(t, err)
	if listeners[0].TLS == nil || listeners[0].TLS.ClientAuth != tls.NoClientCert || listeners[1].TLS.ClientAuth != tls.VerifyClientCertIfGiven {
		t.Fatal("public browser and internal service TLS conflated")
	}
	for _, item := range listeners {
		w := httptest.NewRecorder()
		item.Handler.ServeHTTP(w, httptest.NewRequest("POST", "https://gateway.example/internal/v1/assertions", nil))
		if w.Code != 503 {
			t.Fatal("expired metadata allowed private requests")
		}
		w = httptest.NewRecorder()
		item.Handler.ServeHTTP(w, httptest.NewRequest("GET", "https://gateway.example/healthz", nil))
		if w.Code != 204 {
			t.Fatal("expiry suppressed liveness")
		}
	}
	s.Manifest.GatewayInternalURL = "http://gateway-internal.example:9441"
	if _, err := listenerPlan(s, identity, http.NotFoundHandler()); err == nil {
		t.Fatal("internal HTTP listener admitted")
	}
	s.Manifest.Mode = "local"
	s.Manifest.GatewayPublicURL = "http://gateway.localhost:8081"
	s.Manifest.GatewayInternalURL = "http://gateway.localhost:9441"
	if _, err := listenerPlan(s, identity, http.NotFoundHandler()); err == nil {
		t.Fatal("local internal listener omitted TLS")
	}
	s.Manifest.GatewayPublicURL = "https://attacker.example:8081"
	if _, err := listenerPlan(s, identity, http.NotFoundHandler()); err == nil {
		t.Fatal("local public listener escaped loopback")
	}
}

func freePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	port := strings.Split(listener.Addr().String(), ":")[1]
	must(t, listener.Close())
	return port
}
func TestRunLoadsSignedManifestAndStopsGracefully(t *testing.T) {
	f := setup(t)
	f.settings.Manifest.GatewayPublicURL = "http://gateway.localhost:" + freePort(t)
	f.settings.Manifest.GatewayInternalURL = "https://gateway.localhost:" + freePort(t)
	f.write(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, f.get) }()
	u, _ := url.Parse(f.settings.Manifest.GatewayPublicURL)
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(5 * time.Second)
	for {
		response, err := client.Get("http://127.0.0.1:" + u.Port() + "/readyz")
		if err == nil {
			response.Body.Close()
			if response.StatusCode != 200 {
				t.Fatal(response.StatusCode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("gateway did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.env["IDME_CLIENT_SECRET"] = ""
	if err := run(context.Background(), f.get); err == nil {
		t.Fatal("runtime launched without upstream credentials")
	}
	delete(f.env, "CAX_CONFIG_SIGNER")
	if err := run(context.Background(), f.get); err == nil {
		t.Fatal("runtime launched without pinned config signer")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
