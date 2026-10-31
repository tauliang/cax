package logingov

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

func certificatePEM(t *testing.T, key *rsa.PrivateKey, expires time.Time) string {
	t.Helper()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: expires, KeyUsage: x509.KeyUsageDigitalSignature}
	raw, e := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}))
}
func TestRegisteredCertificatePinsPrivateKeyAndValidity(t *testing.T) {
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	other, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	good := certificatePEM(t, key, time.Now().Add(time.Hour))
	if e = ValidateSigningCertificate(good, key, time.Now()); e != nil {
		t.Fatal(e)
	}
	for _, value := range []string{"", "invalid", certificatePEM(t, key, time.Now().Add(-time.Minute)), certificatePEM(t, other, time.Now().Add(time.Hour))} {
		if ValidateSigningCertificate(value, key, time.Now()) == nil {
			t.Fatal("expired/mismatched certificate accepted")
		}
	}
	if ValidateSigningCertificate(good, nil, time.Now()) == nil {
		t.Fatal("missing key accepted")
	}
}

func TestRealSandboxRejectsUnboundKeyBeforeDiscovery(t *testing.T) {
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	cfg := validConfig()
	for _, certificate := range []string{"", certificatePEM(t, key, time.Now().Add(-time.Minute))} {
		cfg.ClientCertificate = certificate
		if _, e = New(context.Background(), cfg, key); e == nil {
			t.Fatal("real sandbox accepted an unbound/expired client key")
		}
	}
}
