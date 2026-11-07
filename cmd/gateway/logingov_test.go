package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/fixtureidp"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/runtimeapp"
)

func loginGovRuntimeFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	root, manifest := filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws")
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	issuer := "http://" + server.Listener.Addr().String()
	m, err := deployment.SetupLocalWithOptions(root, manifest, deployment.SetupOptions{
		BasePort: 8080, Provider: "logingov", LoginGovIssuer: issuer,
	})
	must(t, err)
	path := filepath.Join(root, "gateway", "login-gov-client.pem")
	key, err := logingov.LoadSigningKey(path)
	must(t, err)
	p, err := fixtureidp.New(fixtureidp.Options{Issuer: issuer, ClientID: m.Upstream.ClientID, ClientPublicKey: &key.PublicKey, RedirectURI: m.Upstream.RedirectURI})
	must(t, err)
	server.Config.Handler = p.Handler()
	server.Start()
	return &fixture{settings: runtimeapp.Settings{Manifest: m, KeysDir: root}, manifestPath: manifest, env: map[string]string{
		"CAX_MODE": "local", "CAX_ALLOW_FIXTURE": "true", "CAX_KEYS_DIR": root, "CAX_CONFIG_FILE": manifest,
		"CAX_CONFIG_SIGNER": filepath.Join(root, "public", "config-signing.jwk"), "LOGIN_GOV_PRIVATE_KEY_FILE": path,
	}}
}

func TestBuildLoginGovWithGatewayOnlyKey(t *testing.T) {
	f := loginGovRuntimeFixture(t)
	m := &f.settings.Manifest
	path := f.env["LOGIN_GOV_PRIVATE_KEY_FILE"]
	listeners, e := Build(context.Background(), f.settings, f.get)
	must(t, e)
	w := httptest.NewRecorder()
	listeners[0].Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, m.GatewayPublicURL+"/readyz", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	delete(f.env, "LOGIN_GOV_PRIVATE_KEY_FILE")
	if _, e = Build(context.Background(), f.settings, f.get); e == nil {
		t.Fatal("missing Login.gov key accepted")
	}
	f.env["LOGIN_GOV_PRIVATE_KEY_FILE"] = path
	m.Upstream = nil
	if _, e = Build(context.Background(), f.settings, f.get); e == nil {
		t.Fatal("missing Login.gov configuration accepted")
	}
}
