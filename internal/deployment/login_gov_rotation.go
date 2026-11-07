package deployment

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/trust"
)

// PrepareLocalLoginGovRotation reissues only the public client certificate in
// a signed real-sandbox configuration. It neither activates the new manifest
// nor changes environment files, agency keys, or provider registration.
func PrepareLocalLoginGovRotation(keys, active, candidate, certificate, privateKey string, now time.Time) error {
	if candidate == "" {
		return ErrInvalid
	}
	parent, err := os.Lstat(filepath.Dir(candidate))
	if err != nil || !parent.IsDir() || parent.Mode().Perm()&0077 != 0 {
		return ErrInvalid
	}
	pin := filepath.Join(keys, "public", "config-signing.jwk")
	m, err := Load(active, pin, "local", now)
	if err != nil || LocalProviderProfile(m) != "logingov-real" {
		return ErrInvalid
	}
	nextKey, err := logingov.LoadSigningKey(privateKey)
	if err != nil {
		return ErrInvalid
	}
	nextCertificate, err := readBounded(certificate, 16384, false)
	if err != nil || logingov.ValidateSigningCertificate(string(nextCertificate), nextKey, now) != nil {
		return ErrInvalid
	}
	old, _ := pem.Decode([]byte(m.Upstream.ClientCertificate))
	if old == nil || old.Type != "CERTIFICATE" {
		return ErrInvalid
	}
	oldCertificate, err := x509.ParseCertificate(old.Bytes)
	if err != nil {
		return ErrInvalid
	}
	oldKey, ok := oldCertificate.PublicKey.(*rsa.PublicKey)
	if !ok || oldKey.Equal(&nextKey.PublicKey) {
		return ErrInvalid
	}
	authority, err := trust.LoadKeys(filepath.Join(keys, "authority", "signing"))
	if err != nil {
		return ErrInvalid
	}
	signerData, err := readBounded(pin, 8192, false)
	var signer jose.JSONWebKey
	if err != nil || json.Unmarshal(signerData, &signer) != nil {
		return ErrInvalid
	}
	signingKey, ok := signer.Key.(*ecdsa.PublicKey)
	if !ok || !authority.Signing.PublicKey.Equal(signingKey) {
		return ErrInvalid
	}
	m.Upstream.ClientCertificate = string(nextCertificate)
	token, err := trust.Sign(m, authority.Signing, "cax-config+jws")
	if err != nil || len(token) > maxManifestBytes {
		return ErrInvalid
	}
	return writeNew(candidate, []byte(token), 0600)
}
