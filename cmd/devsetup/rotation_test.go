package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/logingov"
)

func rotationPair(t *testing.T, dir, name string) (string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".pem")
	if err = os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestPrepareLoginGovRotationKeepsActiveProfileAndAgencyIdentity(t *testing.T) {
	dir := t.TempDir()
	candidateDir := filepath.Join(dir, "candidate")
	if err := os.Mkdir(candidateDir, 0700); err != nil {
		t.Fatal(err)
	}
	oldCert, oldKey := rotationPair(t, dir, "old")
	newCert, newKey := rotationPair(t, dir, "new")
	keys, active, candidate := filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws"), filepath.Join(candidateDir, "config.jws")
	if _, err := deployment.SetupLocalWithOptions(keys, active, deployment.SetupOptions{
		Provider: "logingov", BasePort: 18080, LifecycleEvents: true, VerificationContinuation: true,
		LoginGovIssuer: logingov.SandboxIssuer, LoginGovClientID: "registered-client",
		LoginGovCertificateFile: oldCert, LoginGovPrivateKeyFile: oldKey,
	}); err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	protected := map[string][]byte{}
	for _, path := range []string{active, filepath.Join(dir, "local.env"), filepath.Join(keys, "gateway", "agency-a.derivation")} {
		protected[path] = read(path)
	}
	execute := func(cert, key string) int {
		var out, diag bytes.Buffer
		code := run([]string{"--prepare-login-gov-rotation", "--keys-dir", keys, "--manifest-file", active,
			"--rotation-manifest-file", candidate, "--login-gov-certificate-file", cert, "--login-gov-private-key-file", key}, &out, &diag)
		if bytes.Contains(out.Bytes(), []byte("PRIVATE KEY")) || bytes.Contains(diag.Bytes(), []byte("PRIVATE KEY")) {
			t.Fatal("rotation command logged key material")
		}
		return code
	}
	for _, input := range [][2]string{{newCert, oldKey}, {oldCert, oldKey}} {
		if code := execute(input[0], input[1]); code == 0 {
			t.Fatal("rotation accepted a mismatched or reused key")
		}
		if _, err := os.Stat(candidate); !os.IsNotExist(err) {
			t.Fatal("rejected rotation published an output")
		}
	}
	if code := execute(newCert, newKey); code != 0 {
		t.Fatalf("valid rotation preparation failed: exit %d", code)
	}
	pin := filepath.Join(keys, "public", "config-signing.jwk")
	original, err := deployment.Load(active, pin, "local", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	next, err := deployment.Load(candidate, pin, "local", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	original.Upstream.ClientCertificate = string(read(newCert))
	if !reflect.DeepEqual(original, next) {
		t.Fatal("candidate did not preserve all signed metadata except the client certificate")
	}
	first := read(candidate)
	if execute(newCert, newKey) == 0 || !bytes.Equal(first, read(candidate)) {
		t.Fatal("rotation command overwrote the candidate")
	}
	for path, before := range protected {
		if !bytes.Equal(before, read(path)) {
			t.Fatal("rotation command altered active profile state")
		}
	}
}
