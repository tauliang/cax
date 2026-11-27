package transport

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

var Roles = []string{"cax", "gateway", "agency-a", "agency-b", "agency-c", "agency-d", "operator"}

// AgencySuffix restricts demo agency roles to independently provisioned services.
func AgencySuffix(role string) string {
	switch role {
	case "agency-a":
		return "A"
	case "agency-b":
		return "B"
	case "agency-c":
		return "C"
	case "agency-d":
		return "D"
	default:
		return ""
	}
}

func allowedRole(role string) bool {
	for _, r := range Roles {
		if r == role {
			return true
		}
	}
	return false
}

// Provision creates development-only local TLS identities and never replaces
// an existing certificate or key. Deployment supplies its own managed PKI.
func Provision(root string) error {
	for _, dir := range []string{root, filepath.Join(root, "public"), filepath.Join(root, "authority")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "public", "ca.crt")); err == nil {
		return errors.New("PKI already provisioned")
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	serial := func() *big.Int {
		n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if err != nil {
			panic(err)
		}
		return n
	}
	ca := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "CAX local development CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(7 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, MaxPathLenZero: true}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return err
	}
	if err := writePEM(filepath.Join(root, "public", "ca.crt"), "CERTIFICATE", caDER, 0644); err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(caKey)
	if err != nil {
		return err
	}
	if err := writePEM(filepath.Join(root, "authority", "ca.key"), "PRIVATE KEY", keyDER, 0600); err != nil {
		return err
	}
	for _, role := range Roles {
		dir := filepath.Join(root, role)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		uri, _ := url.Parse("spiffe://cax/local/" + role)
		dnsNames := []string{"localhost", role + ".localhost"}
		if AgencySuffix(role) != "" {
			dnsNames = append(dnsNames, "review-"+role+".localhost")
		}
		cert := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: role}, DNSNames: dnsNames, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, URIs: []*url.URL{uri}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(48 * time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, cert, ca, &key.PublicKey, caKey)
		if err != nil {
			return err
		}
		if err := writePEM(filepath.Join(dir, "tls.crt"), "CERTIFICATE", der, 0644); err != nil {
			return err
		}
		der, err = x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return err
		}
		if err := writePEM(filepath.Join(dir, "tls.key"), "PRIVATE KEY", der, 0600); err != nil {
			return err
		}
	}
	return nil
}

func writePEM(path, typ string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer f.Close()
	return pem.Encode(f, &pem.Block{Type: typ, Bytes: data})
}

func LoadIdentity(root, role string) (Identity, error) {
	var zero Identity
	if !allowedRole(role) {
		return zero, errors.New("unknown role")
	}
	for _, dir := range []string{root, filepath.Join(root, role), filepath.Join(root, "public")} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
			return zero, errors.New("unsafe identity directory")
		}
	}
	keyPath := filepath.Join(root, role, "tls.key")
	info, err := os.Lstat(keyPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return zero, errors.New("unsafe TLS private key file")
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(root, role, "tls.crt"), keyPath)
	if err != nil {
		return zero, errors.New("invalid TLS identity")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || !certificateRole(leaf, role) {
		return zero, errors.New("TLS identity role mismatch")
	}
	cert.Leaf = leaf
	ca, err := os.ReadFile(filepath.Join(root, "public", "ca.crt"))
	if err != nil {
		return zero, errors.New("CA unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return zero, errors.New("invalid CA")
	}
	return Identity{Certificate: cert, Roots: roots, Role: role}, nil
}
