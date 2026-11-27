package conformance

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

func (r *runner) certificates() {
	r.test("certificate-rollover-rebinds-assertions", func() error {
		// Only the generated test CA is used. No registered/provider certificate is read.
		id, e := transport.LoadIdentity(r.c.PKI, "cax")
		if e != nil {
			return e
		}
		caPEM, e := os.ReadFile(filepath.Join(r.c.PKI, "public", "ca.crt"))
		if e != nil {
			return e
		}
		block, _ := pem.Decode(caPEM)
		if block == nil {
			return errCase
		}
		ca, e := x509.ParseCertificate(block.Bytes)
		if e != nil {
			return e
		}
		keyPEM, e := os.ReadFile(filepath.Join(r.c.PKI, "authority", "ca.key"))
		if e != nil {
			return e
		}
		block, _ = pem.Decode(keyPEM)
		if block == nil {
			return errCase
		}
		caKey, e := x509.ParsePKCS8PrivateKey(block.Bytes)
		if e != nil {
			return e
		}
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return e
		}
		template := *id.Certificate.Leaf
		template.SerialNumber = big.NewInt(time.Now().UnixNano())
		template.Raw = nil
		der, e := x509.CreateCertificate(rand.Reader, &template, ca, &key.PublicKey, caKey)
		if e != nil {
			return e
		}
		leaf, e := x509.ParseCertificate(der)
		if e != nil {
			return e
		}
		id.Certificate = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
		client := id.Client(r.c.Agency)
		defer client.CloseIdleConnections()
		in, e := r.input(token(), "status", nil)
		if e != nil {
			return e
		}
		code, _, e := r.send(client, "/federation/v2/access-status:batch", in)
		if expect(code, 403, e) != nil {
			return errCase
		}
		old := r.thumb
		r.thumb = trust.Thumbprint(leaf)
		defer func() { r.thumb = old }()
		in, e = r.input(token(), "status", nil)
		if e != nil {
			return e
		}
		code, _, e = r.send(client, "/federation/v2/access-status:batch", in)
		return expect(code, 200, e)
	})
	r.test("untrusted-certificate-chain", func() error {
		id, e := transport.LoadIdentity(r.c.PKI, "cax")
		if e != nil {
			return e
		}
		template := *id.Certificate.Leaf
		template.IsCA = true
		template.KeyUsage |= x509.KeyUsageCertSign
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return e
		}
		template.PublicKey = &key.PublicKey
		der, e := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
		if e != nil {
			return e
		}
		id.Certificate = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
		client := id.Client(r.c.Agency)
		defer client.CloseIdleConnections()
		in, e := r.input(token(), "status", nil)
		if e != nil {
			return e
		}
		code, _, e := r.send(client, "/federation/v2/access-status:batch", in)
		if e == nil && code != 403 {
			return errCase
		}
		return nil
	})
}
