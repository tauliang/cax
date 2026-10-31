package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/fixtureidp"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/trust"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildLoginGovWithGatewayOnlyKey(t *testing.T) {
	f := setup(t)
	keys, e := trust.LoadKeys(filepath.Join(f.settings.KeysDir, "gateway"))
	must(t, e)
	path := filepath.Join(t.TempDir(), "client.pem")
	must(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(keys.Encryption)}), 0600))
	server := httptest.NewUnstartedServer(nil)
	issuer := "http://" + server.Listener.Addr().String()
	p, e := fixtureidp.New(fixtureidp.Options{Issuer: issuer, ClientID: "client", ClientPublicKey: &keys.Encryption.PublicKey, RedirectURI: f.settings.Manifest.GatewayPublicURL + "/auth/logingov/callback"})
	must(t, e)
	server.Config.Handler = p.Handler()
	server.Start()
	defer server.Close()
	m := &f.settings.Manifest
	m.Version = "2.0.0"
	m.CSPID = "logingov"
	m.IDMEIssuer = ""
	m.Upstream = &deployment.Upstream{Issuer: issuer, ClientID: "client", RedirectURI: m.GatewayPublicURL + "/auth/logingov/callback", Scope: "openid", ACRValues: logingov.AuthOnly}
	f.env["LOGIN_GOV_PRIVATE_KEY_FILE"] = path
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
