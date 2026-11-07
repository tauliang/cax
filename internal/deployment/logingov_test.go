package deployment

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/logingov"
)

func asLoginGov(m *Manifest) {
	m.Version = "2.0.0"
	m.CSPID = "logingov"
	m.IDMEIssuer = ""
	m.Upstream = &Upstream{Issuer: "http://127.0.0.1:8089", ClientID: "client", RedirectURI: m.GatewayPublicURL + "/auth/logingov/callback", Scope: "openid", ACRValues: logingov.AuthOnly}
}

func TestLoginGovStagingRequiresSignedSandboxHTTPSMetadata(t *testing.T) {
	f := validFixture(t)
	dir := t.TempDir()
	fiveBundles, err := SetupLocalWithOptions(filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws"),
		SetupOptions{Provider: "logingov", BasePort: 18080, LifecycleEvents: true, VerificationContinuation: true})
	if err != nil {
		t.Fatal(err)
	}
	f.manifest = fiveBundles
	stage := func(m *Manifest) {
		useStagingOrigins(m)
		m.CAXInternalURL = "https://cax-internal.example:9440"
		m.GatewayInternalURL = "https://gateway-internal.example:9441"
		m.Upstream.Issuer = logingov.SandboxIssuer
		m.Upstream.RedirectURI = m.GatewayPublicURL + "/auth/logingov/callback"
		// The gateway verifies the public certificate against its mounted RSA key.
		m.Upstream.ClientCertificate = "registered-public-certificate"
		for i := range m.Agencies {
			id := m.Agencies[i].ID
			m.Agencies[i].InternalURL = "https://" + id + "-internal.example:9442"
			m.Agencies[i].ReviewerURL = "https://reviewer-" + id + ".example:9443"
		}
	}
	f.write(t, stage, "cax-config+jws")
	got, err := Load(f.manifestPath, f.signerPath, "staging", f.now)
	if err != nil || got.CSPID != "logingov" || got.Version != "5.0.0" || len(got.Agencies) != 4 || len(got.Catalog.Bundles) != 5 {
		t.Fatalf("signed Login.gov sandbox staging metadata rejected: %v", err)
	}
	for name, change := range map[string]func(*Manifest){
		"fixture issuer":      func(m *Manifest) { m.Upstream.Issuer = "http://127.0.0.1:8089" },
		"production issuer":   func(m *Manifest) { m.Upstream.Issuer = "https://secure.login.gov" },
		"wrong callback":      func(m *Manifest) { m.Upstream.RedirectURI = m.PortalURL + "/auth/logingov/callback" },
		"missing certificate": func(m *Manifest) { m.Upstream.ClientCertificate = "" },
		"reviewer origin shared with agency": func(m *Manifest) {
			m.Agencies[0].ReviewerURL = m.Agencies[0].PublicURL
		},
	} {
		t.Run(name, func(t *testing.T) {
			f.write(t, func(m *Manifest) { stage(m); change(m) }, "cax-config+jws")
			if _, err := Load(f.manifestPath, f.signerPath, "staging", f.now); err == nil {
				t.Fatal("unsafe signed Login.gov staging metadata admitted")
			}
		})
	}
}
func TestLoginGovSignedConfiguration(t *testing.T) {
	f := validFixture(t)
	f.write(t, asLoginGov, "cax-config+jws")
	m, e := Load(f.manifestPath, f.signerPath, "local", f.now)
	if e != nil || m.CSPID != "logingov" {
		t.Fatal("Login.gov manifest rejected", e)
	}
	for _, change := range []func(*Manifest){func(m *Manifest) { m.Version = "1.0.0" }, func(m *Manifest) { m.IDMEIssuer = "https://api.idmelabs.com/oidc" }, func(m *Manifest) { m.Upstream.Issuer = "https://secure.login.gov" }, func(m *Manifest) { m.Upstream.RedirectURI = "https://other.example/auth/logingov/callback" }, func(m *Manifest) { m.Upstream.Scope = "openid email" }, func(m *Manifest) { m.Upstream = nil }, func(m *Manifest) { m.CSPID = "idme" }} {
		f.write(t, func(m *Manifest) { asLoginGov(m); change(m) }, "cax-config+jws")
		if _, e = Load(f.manifestPath, f.signerPath, "local", f.now); e == nil {
			t.Fatal("conflicting provider metadata accepted")
		}
	}
}
func TestLoginGovLocalSetupAndNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	path := filepath.Join(dir, "config.jws")
	m, e := SetupLocalWithOptions(root, path, SetupOptions{BasePort: 28080, Provider: "logingov"})
	if e != nil {
		t.Fatal(e)
	}
	if m.CSPID != "logingov" || m.Upstream.Scope != "openid" || m.Upstream.Issuer != "http://127.0.0.1:28089" || m.Upstream.RedirectURI != "http://gateway.localhost:28081/auth/logingov/callback" {
		t.Fatal("incorrect defaults")
	}
	signer := filepath.Join(root, "public", "config-signing.jwk")
	if _, e = Load(path, signer, "local", m.ExpiresAt.Add(-60*60*1000000000)); e != nil {
		t.Fatal(e)
	}
	env, e := os.ReadFile(filepath.Join(dir, "local.env"))
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(env), "LOGIN_GOV_PRIVATE_KEY_FILE=") || strings.Contains(string(env), "IDME_CLIENT_SECRET=") {
		t.Fatal("provider secret environments mixed")
	}
	if _, e = SetupLocalWithOptions(root, path, SetupOptions{BasePort: 28080, Provider: "logingov"}); e == nil {
		t.Fatal("existing deployment overwritten")
	}
}

func TestLoginGovRealSandboxSetupKeepsCredentialsExternal(t *testing.T) {
	dir := t.TempDir()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "registered-client.pem")
	if err = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, "registered-client.crt")
	if err = os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), 0644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "real", "keys")
	manifest := filepath.Join(dir, "real", "config.jws")
	m, err := SetupLocalWithOptions(root, manifest, SetupOptions{BasePort: 18080, Provider: "logingov", LoginGovIssuer: logingov.SandboxIssuer, LoginGovClientID: "registered-client", LoginGovPrivateKeyFile: keyPath, LoginGovCertificateFile: certPath})
	if err != nil {
		t.Fatal(err)
	}
	if m.Upstream.Issuer != logingov.SandboxIssuer || m.Upstream.ClientID != "registered-client" {
		t.Fatal("registered settings ignored")
	}
	data, err := os.ReadFile(filepath.Join(dir, "real", "local.env"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "CAX_ALLOW_FIXTURE='false'") || !strings.Contains(string(data), keyPath) {
		t.Fatal("real sandbox fixture boundary incorrect")
	}
	if _, err = os.Stat(filepath.Join(root, "gateway", "login-gov-client.pem")); !os.IsNotExist(err) {
		t.Fatal("external client key copied/generated")
	}
	for _, o := range []SetupOptions{{BasePort: 18080, Provider: "other"}, {BasePort: 18080, Provider: "logingov", LoginGovIssuer: logingov.SandboxIssuer}, {BasePort: 18080, Provider: "logingov", LoginGovPrivateKeyFile: keyPath}, {BasePort: 18080, Provider: "logingov", LoginGovRedirectURI: "http://other.localhost/auth/logingov/callback"}, {BasePort: 18080, Provider: "logingov", LoginGovScope: "openid email"}} {
		if _, err = SetupLocalWithOptions(filepath.Join(dir, "bad", "keys"), filepath.Join(dir, "bad", "config.jws"), o); err == nil {
			t.Fatal("invalid setup accepted")
		}
	}
}
