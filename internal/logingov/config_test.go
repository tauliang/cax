package logingov

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func validConfig() Config {
	return Config{Mode: "staging", Issuer: SandboxIssuer, ClientID: "urn:gov:gsa:openidconnect:sp:cax", RedirectURI: "https://gateway.example/auth/logingov/callback", Scope: "openid", ACRValues: "urn:acr.login.gov:auth-only"}
}
func TestSandboxConfiguration(t *testing.T) {
	c := validConfig()
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.Issuer = "https://secure.login.gov" }, func(c *Config) { c.ClientID = "" }, func(c *Config) { c.RedirectURI = "https://user:secret@gateway.example/cb" }, func(c *Config) { c.RedirectURI = "http://gateway.example/cb" }, func(c *Config) { c.Scope = "openid email" }, func(c *Config) { c.ACRValues = "urn:acr.login.gov:verified" }, func(c *Config) { c.AllowFixture = true }, func(c *Config) { c.Mode = "production" }, func(c *Config) { c.Issuer = "https://idp.int.identitysandbox.gov/unapproved" },
	} {
		bad := c
		change(&bad)
		if Validate(bad) == nil {
			t.Fatalf("unsafe configuration accepted: %+v", bad)
		}
	}
	c.Mode = "local"
	c.AllowFixture = true
	c.Issuer = "http://127.0.0.1:8089"
	c.RedirectURI = "http://gateway.localhost:8081/auth/logingov/callback"
	if Validate(c) != nil {
		t.Fatal("explicit local mock rejected")
	}
	c.Issuer = "http://evil.example"
	if Validate(c) == nil {
		t.Fatal("remote fixture accepted")
	}
}
func TestPrivateKeyLoading(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "client.key")
	for _, block := range []*pem.Block{{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}, {Type: "PRIVATE KEY", Bytes: mustPKCS8(t, key)}} {
		if err = os.WriteFile(path, pem.EncodeToMemory(block), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := LoadSigningKey(path)
		if err != nil || !got.PublicKey.Equal(&key.PublicKey) {
			t.Fatal("valid private key rejected", err)
		}
	}
	os.Chmod(path, 0644)
	if _, err = LoadSigningKey(path); err == nil {
		t.Fatal("public key permissions accepted")
	}
	os.Chmod(path, 0600)
	link := filepath.Join(dir, "link")
	os.Symlink(path, link)
	if _, err = LoadSigningKey(link); err == nil {
		t.Fatal("symlink accepted")
	}
	for _, data := range [][]byte{[]byte("malformed"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("invalid")}), []byte(string(make([]byte, 17000)))} {
		os.WriteFile(path, data, 0600)
		if _, err = LoadSigningKey(path); err == nil {
			t.Fatal("bad key accepted")
		}
	}
	if _, err = LoadSigningKey(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing key accepted")
	}
}
func mustPKCS8(t *testing.T, key *rsa.PrivateKey) []byte {
	t.Helper()
	b, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func TestSigningKeySpecialFileRejectedWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.fifo")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := LoadSigningKey(path); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO key accepted")
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("key loader blocked on a special file")
		// Release the old blocking open so a red regression leaves no goroutine.
		writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0600)
		if err == nil {
			writer.Close()
		}
		<-done
	}
}

func TestRealIssuerRejectsFixtureOptInEvenLocally(t *testing.T) {
	c := validConfig()
	c.Mode = "local"
	c.AllowFixture = true
	if Validate(c) == nil {
		t.Fatal("real issuer accepted synthetic opt-in")
	}
}
