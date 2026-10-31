package logingov

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
)

func validKey(key *rsa.PrivateKey) bool {
	return key != nil && key.N != nil && key.N.BitLen() >= 2048 && key.N.BitLen() <= 8192 && key.Validate() == nil
}
func LoadSigningKey(path string) (*rsa.PrivateKey, error) {
	fail := errors.New("logingov: signing key unavailable or unsafe")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return nil, fail
	}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, fail
	}
	defer f.Close()
	info, e = f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		return nil, fail
	}
	data, e := io.ReadAll(io.LimitReader(f, 16385))
	if e != nil || len(data) > 16384 {
		return nil, fail
	}
	block, rest := pem.Decode(data)
	if block == nil || len(rest) != 0 {
		return nil, fail
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, e = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		var v any
		v, e = x509.ParsePKCS8PrivateKey(block.Bytes)
		key, _ = v.(*rsa.PrivateKey)
	default:
		return nil, fail
	}
	if e != nil || !validKey(key) {
		return nil, fail
	}
	return key, nil
}

// ValidateSigningCertificate binds the gateway key to the public certificate
// carried in signed configuration. Partner Portal registration is a live gate.
func ValidateSigningCertificate(value string, key *rsa.PrivateKey, now time.Time) error {
	fail := errors.New("logingov: client certificate unavailable, expired or mismatched")
	if !validKey(key) || len(value) > 16384 {
		return fail
	}
	block, rest := pem.Decode([]byte(value))
	if block == nil || block.Type != "CERTIFICATE" || strings.TrimSpace(string(rest)) != "" {
		return fail
	}
	cert, e := x509.ParseCertificate(block.Bytes)
	if e != nil || now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) || (cert.KeyUsage != 0 && cert.KeyUsage&x509.KeyUsageDigitalSignature == 0) {
		return fail
	}
	public, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok || !public.Equal(&key.PublicKey) {
		return fail
	}
	return nil
}
