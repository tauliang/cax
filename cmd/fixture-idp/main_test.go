package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func environment(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}
func TestLocalDefaultsAndExplicitEnvironment(t *testing.T) {
	opts, address, err := loadOptions(environment(nil))
	if err != nil {
		t.Fatal(err)
	}
	if opts.Issuer != "http://127.0.0.1:8089" || opts.ClientID != "fixture-client" || opts.ClientSecret != "fixture-secret" || opts.RedirectURI != "http://gateway.localhost:8081/auth/idme/callback" || opts.PortalOrigin != "http://cax.localhost:8080" || address != "127.0.0.1:8089" {
		t.Fatal("development defaults changed")
	}
	_, address, err = loadOptions(environment(map[string]string{"FIXTURE_ISSUER": "http://127.0.0.1"}))
	if err != nil || address != "127.0.0.1:80" {
		t.Fatal("explicit HTTP issuer without port must use the HTTP default")
	}
	opts, address, err = loadOptions(environment(map[string]string{"CAX_MODE": "local", "FIXTURE_ISSUER": "http://localhost:9090", "IDME_CLIENT_ID": "custom-client", "IDME_CLIENT_SECRET": "custom-fixture-secret", "FIXTURE_REDIRECT_URI": "http://127.0.0.1:9091/callback", "CAX_FULLSTACK_URL": "http://cax.localhost:9092"}))
	if err != nil || opts.ClientID != "custom-client" || opts.ClientSecret != "custom-fixture-secret" || opts.RedirectURI != "http://127.0.0.1:9091/callback" || opts.PortalOrigin != "http://cax.localhost:9092" || address != "127.0.0.1:9090" {
		t.Fatal("explicit fixture configuration ignored")
	}
	for _, values := range []map[string]string{{"CAX_MODE": "staging"}, {"CAX_MODE": "production"}, {"FIXTURE_ISSUER": "http://evil.example:8089"}, {"FIXTURE_ISSUER": "https://127.0.0.1:8089"}, {"FIXTURE_ISSUER": "http://[::1]:8089"}, {"FIXTURE_ISSUER": "http://["}, {"FIXTURE_ISSUER": "http://127.0.0.1:0"}, {"FIXTURE_ISSUER": "http://127.0.0.1:99999"}} {
		if _, _, err := loadOptions(environment(values)); err == nil {
			t.Fatalf("unsafe program config accepted: %v", values)
		}
	}
}
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return address
}
func TestProgramServesOnlyLoopbackAndShutsDown(t *testing.T) {
	address := freeAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- run(ctx, environment(map[string]string{"FIXTURE_ISSUER": "http://" + address})) }()
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(3 * time.Second)
	for {
		r, err := client.Get("http://" + address + "/healthz")
		if err == nil {
			r.Body.Close()
			if r.StatusCode != 200 {
				t.Fatal("health endpoint unavailable")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fixture failed to shut down")
	}
	if _, err := net.DialTimeout("tcp4", address, 100*time.Millisecond); err == nil {
		t.Fatal("listener survived shutdown")
	}
}
func TestProgramRejectsConfigurationAndOccupiedListener(t *testing.T) {
	if err := run(context.Background(), environment(map[string]string{"CAX_MODE": "staging"})); err == nil {
		t.Fatal("staging fixture started")
	}
	if err := run(context.Background(), environment(map[string]string{"FIXTURE_REDIRECT_URI": "https://external.example/callback"})); err == nil {
		t.Fatal("invalid provider options ignored")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	err = run(context.Background(), environment(map[string]string{"FIXTURE_ISSUER": "http://127.0.0.1:" + strconv.Itoa(port)}))
	if err == nil || !strings.Contains(err.Error(), "listener") {
		t.Fatalf("occupied address result=%v", err)
	}
}

func TestContainerBindingRequiresExplicitLocalOptIn(t *testing.T) {
	_, address, err := loadOptions(environment(map[string]string{"CAX_MODE": "local", "CAX_LOCAL_CONTAINER": "true"}))
	if err != nil || address != "0.0.0.0:8089" {
		t.Fatal("explicit local container binding unavailable")
	}
	for _, values := range []map[string]string{{"CAX_LOCAL_CONTAINER": "true"}, {"CAX_MODE": "staging", "CAX_LOCAL_CONTAINER": "true"}, {"CAX_MODE": "local", "CAX_LOCAL_CONTAINER": "false"}, {"CAX_MODE": "local", "CAX_LOCAL_CONTAINER": "yes"}} {
		if _, _, err := loadOptions(environment(values)); err == nil {
			t.Fatal("unsafe container opt-in accepted")
		}
	}
}

func TestLoginGovFixtureLoadsOnlyPublicClientKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "client.pub.pem")
	raw, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: raw}), 0644); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"FIXTURE_CLIENT_PUBLIC_KEY_FILE": path, "LOGIN_GOV_CLIENT_ID": "registered-mock-client"}
	opts, _, err := loadOptions(environment(values))
	if err != nil || opts.ClientID != "registered-mock-client" || opts.ClientPublicKey == nil || !opts.ClientPublicKey.Equal(&key.PublicKey) {
		t.Fatal("client public configuration not loaded", err)
	}
	for _, data := range [][]byte{[]byte("invalid pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("bad DER")}), make([]byte, 8193)} {
		os.WriteFile(path, data, 0644)
		if _, _, err = loadOptions(environment(values)); err == nil {
			t.Fatal("invalid public key loaded")
		}
	}
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	raw, _ = x509.MarshalPKIXPublicKey(&ec.PublicKey)
	os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: raw}), 0644)
	if _, _, err = loadOptions(environment(values)); err == nil {
		t.Fatal("non-RSA client key loaded")
	}
	values["FIXTURE_CLIENT_PUBLIC_KEY_FILE"] = filepath.Join(dir, "missing")
	if _, _, err = loadOptions(environment(values)); err == nil {
		t.Fatal("missing public key loaded")
	}
}
func TestSyntheticBinaryRequiresExplicitLocalOptIn(t *testing.T) {
	good := map[string]string{"CAX_MODE": "local", "CAX_ALLOW_FIXTURE": "true", "CAX_SYNTHETIC_PROFILE": "synthetic-validated-v1", "FIXTURE_ISSUER": "http://127.0.0.1:35089/synthetic", "FIXTURE_REDIRECT_URI": "http://gateway.localhost:35081/auth/synthetic/callback"}
	if o, _, err := loadOptions(environment(good)); err != nil || o.SyntheticProfile != "synthetic-validated-v1" {
		t.Fatal("explicit synthetic rejected", err)
	}
	for _, key := range []string{"CAX_MODE", "CAX_ALLOW_FIXTURE"} {
		bad := map[string]string{}
		for k, v := range good {
			bad[k] = v
		}
		delete(bad, key)
		if _, _, err := loadOptions(environment(bad)); err == nil {
			t.Fatal("implicit synthetic admitted")
		}
	}
	good["CAX_MODE"] = "staging"
	if _, _, err := loadOptions(environment(good)); err == nil {
		t.Fatal("staging synthetic admitted")
	}
}
