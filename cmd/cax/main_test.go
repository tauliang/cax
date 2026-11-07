package main

import (
	"context"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/runtimeapp"
	"github.com/tauliang/cax/internal/trust"
)

func TestBuildPortalAndFailureBoundaries(t *testing.T) {
	root := t.TempDir()
	keys := filepath.Join(root, "keys")
	m, err := deployment.SetupLocal(keys, filepath.Join(root, "config.jws"))
	if err != nil {
		t.Fatal(err)
	}
	web := filepath.Join(root, "web")
	if err = os.Mkdir(web, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><title>CAX fixture</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"CAX_WEB_DIR": web}
	get := func(k string) string { return env[k] }
	s := runtimeapp.Settings{Manifest: m, KeysDir: keys}
	listeners, err := build(s, get)
	if err != nil || len(listeners) != 1 || listeners[0].Addr != "127.0.0.1:8080" || listeners[0].TLS != nil {
		t.Fatalf("build %v", err)
	}
	for _, path := range []string{"/api/catalog", "/api/session", "/"} {
		w := httptest.NewRecorder()
		listeners[0].Handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s %d", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	listeners[0].Handler.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != 503 || listeners[0].Start == nil {
		t.Fatal("portal accepted login before resetting old gateway contexts")
	}
	env["CAX_WEB_DIR"] = filepath.Join(root, "missing")
	if _, err = build(s, get); err == nil {
		t.Fatal("missing UI accepted")
	}
	env["CAX_WEB_DIR"] = web
	bad := s
	bad.Manifest.ExpiresAt = time.Now().Add(-time.Second)
	list, err := build(bad, get)
	if err == nil {
		w := httptest.NewRecorder()
		list[0].Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/catalog", nil))
		if w.Code != 503 {
			t.Fatal("expired config")
		}
	}
	bad = s
	bad.Manifest.PortalURL = "http://other.example:8080"
	if _, err = build(bad, get); err == nil {
		t.Fatal("unsafe bind")
	}
	bad = s
	bad.Manifest.Agencies = nil
	if _, err = build(bad, get); err == nil {
		t.Fatal("missing agency")
	}
	bad = s
	bad.Manifest.CAXSigning = bad.Manifest.GatewaySigning
	if _, err = build(bad, get); err == nil {
		t.Fatal("wrong signing identity")
	}
	if err = os.Remove(filepath.Join(keys, "cax", "signing.pem")); err != nil {
		t.Fatal(err)
	}
	if _, err = build(s, get); err == nil {
		t.Fatal("missing signing key")
	}
}

func TestRunRejectsMissingSettings(t *testing.T) {
	if err := run(context.Background(), func(string) string { return "" }); err == nil {
		t.Fatal("missing settings accepted")
	}
}

func TestConfiguredRunAndIdentityErrors(t *testing.T) {
	root := t.TempDir()
	keys := filepath.Join(root, "keys")
	path := filepath.Join(root, "config.jws")
	m, err := deployment.SetupLocal(keys, path)
	if err != nil {
		t.Fatal(err)
	}
	// The command binds the signed origin. Give this fixture its own free port
	// so neither a developer's stack nor another test can occupy the default.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m.PortalURL = "http://" + l.Addr().String()
	_ = l.Close()
	signer, err := trust.LoadKeys(filepath.Join(keys, "authority", "signing"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := trust.Sign(m, signer.Signing, "cax-config+jws")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	web := filepath.Join(root, "web")
	_ = os.Mkdir(web, 0700)
	_ = os.WriteFile(filepath.Join(web, "index.html"), []byte("CAX"), 0600)
	env := map[string]string{"CAX_MODE": "local", "CAX_KEYS_DIR": keys, "CAX_CONFIG_FILE": path, "CAX_CONFIG_SIGNER": filepath.Join(keys, "public", "config-signing.jwk"), "CAX_WEB_DIR": web}
	get := func(k string) string { return env[k] }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx, get); err != nil {
		t.Fatal(err)
	}
	s := runtimeapp.Settings{Manifest: m, KeysDir: keys}
	s.Manifest.PortalURL = "https://cax.localhost:9440"
	listeners, err := build(s, get)
	if err != nil || listeners[0].TLS == nil {
		t.Fatalf("TLS: %v", err)
	}
	s.Manifest.Agencies[0].Signing.Key = nil
	if _, err := build(s, get); err == nil {
		t.Fatal("invalid agency key accepted")
	}
	env["CAX_WEB_DIR"] = "missing"
	if err := run(ctx, get); err == nil {
		t.Fatal("invalid web accepted")
	}
	delete(env, "CAX_WEB_DIR")
	if _, err := build(runtimeapp.Settings{Manifest: m, KeysDir: keys}, get); err == nil {
		t.Fatal("missing default UI accepted")
	}
	_ = os.Remove(filepath.Join(keys, "cax", "tls.key"))
	if _, err := build(runtimeapp.Settings{Manifest: m, KeysDir: keys}, get); err == nil {
		t.Fatal("missing TLS key accepted")
	}
}

func TestLifecycleReceiverUsesSignedPrivateMutualTLSListener(t *testing.T) {
	root := t.TempDir()
	keys := filepath.Join(root, "keys")
	m, err := deployment.SetupLocalWithOptions(keys, filepath.Join(root, "config.jws"), deployment.SetupOptions{Provider: "idme", BasePort: 36080, LifecycleEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	listeners, err := build(runtimeapp.Settings{Manifest: m, KeysDir: keys}, func(key string) string {
		if key == "CAX_WEB_DIR" {
			return root
		}
		return ""
	})
	if err != nil || len(listeners) != 2 {
		t.Fatalf("private listener missing: %v", err)
	}
	if listeners[1].Addr != "127.0.0.1:37440" || listeners[1].TLS == nil {
		t.Fatal("event transport not pinned to signed private TLS origin")
	}
	w := httptest.NewRecorder()
	listeners[1].Handler.ServeHTTP(w, httptest.NewRequest("POST", "/internal/v1/events", nil))
	if w.Code != 403 {
		t.Fatal("anonymous event accepted")
	}
	w = httptest.NewRecorder()
	listeners[1].Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/catalog", nil))
	if w.Code != 404 {
		t.Fatal("public API mounted on delivery listener")
	}
}

func TestPerformanceMetricsRequireExplicitLocalFixtureProfile(t *testing.T) {
	valid := deployment.Manifest{Mode: "local", CSPID: "logingov", Upstream: &deployment.Upstream{Issuer: "http://127.0.0.1:8089/logingov"}, FederationCapabilities: []string{"lifecycle_events_v1"}}
	env := map[string]string{"CAX_ALLOW_FIXTURE": "true", "CAX_PERFORMANCE_METRICS": "true"}
	get := func(k string) string { return env[k] }
	if !fixtureMetricsAllowed(valid, get) {
		t.Fatal("explicit local fixture rejected")
	}
	idme := valid
	idme.CSPID = "idme"
	idme.Upstream = nil
	idme.IDMEIssuer = "http://localhost:8089"
	if !fixtureMetricsAllowed(idme, get) {
		t.Fatal("local ID.me-shaped fixture rejected")
	}
	synthetic := valid
	synthetic.CSPID = "synthetic"
	synthetic.Upstream = nil
	synthetic.SyntheticIssuer = "http://127.0.0.1:8089/synthetic"
	if !fixtureMetricsAllowed(synthetic, get) {
		t.Fatal("explicit synthetic profile rejected")
	}

	for _, change := range []func(*deployment.Manifest){
		func(m *deployment.Manifest) { m.Mode = "staging" },
		func(m *deployment.Manifest) {
			m.Upstream = &deployment.Upstream{Issuer: "https://idp.int.identitysandbox.gov"}
		},
		func(m *deployment.Manifest) { m.Upstream = &deployment.Upstream{Issuer: "http://user@localhost:8089"} },
		func(m *deployment.Manifest) { m.FederationCapabilities = nil },
	} {
		m := valid
		change(&m)
		if fixtureMetricsAllowed(m, get) {
			t.Fatal("unsafe profile admitted")
		}
	}
	env["CAX_ALLOW_FIXTURE"] = "false"
	if fixtureMetricsAllowed(valid, get) {
		t.Fatal("fixture opt-in not required")
	}
	env["CAX_ALLOW_FIXTURE"] = "true"
	env["CAX_PERFORMANCE_METRICS"] = ""
	if fixtureMetricsAllowed(valid, get) {
		t.Fatal("metrics unexpectedly enabled")
	}
}
