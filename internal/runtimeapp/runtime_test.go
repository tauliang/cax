package runtimeapp

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/deployment"
)

func TestSignedSettingsAndDefaults(t *testing.T) {
	dir := t.TempDir()
	keys := filepath.Join(dir, "keys")
	manifest := filepath.Join(dir, "config.jws")
	if _, err := deployment.SetupLocal(keys, manifest); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"CAX_MODE": "local", "CAX_KEYS_DIR": keys, "CAX_CONFIG_FILE": manifest, "CAX_CONFIG_SIGNER": filepath.Join(keys, "public", "config-signing.jwk")}
	get := func(k string) string { return env[k] }
	s, err := Load(get)
	if err != nil || s.KeysDir != keys || s.Manifest.Mode != "local" {
		t.Fatalf("settings: %v", err)
	}
	for _, key := range []string{"CAX_KEYS_DIR", "CAX_CONFIG_FILE", "CAX_CONFIG_SIGNER", "CAX_MODE"} {
		v := env[key]
		delete(env, key)
		if _, err := Load(get); err == nil {
			t.Fatalf("missing %s accepted", key)
		}
		env[key] = v
	}
	env["CAX_CONFIG_SIGNER"] = filepath.Join(dir, "missing")
	if _, err := Load(get); err == nil {
		t.Fatal("untrusted config accepted")
	}
}

func TestAddress(t *testing.T) {
	for _, tc := range []struct{ url, mode, want string }{{"http://cax.localhost:8080", "local", "127.0.0.1:8080"}, {"https://localhost:9441", "local", "127.0.0.1:9441"}, {"https://service.example:443", "staging", "service.example:443"}, {"https://service.example", "staging", "service.example:443"}, {"http://127.0.0.1", "local", "127.0.0.1:80"}} {
		got, err := Address(tc.url, tc.mode)
		if err != nil || got != tc.want {
			t.Errorf("%s: %q %v", tc.url, got, err)
		}
	}
	for _, url := range []string{"http://evil.example:8080", "http://user:pass@localhost:80", "http://localhost/path", "http://localhost/?q=x", "bad", "ftp://localhost:1"} {
		if _, err := Address(url, "local"); err == nil {
			t.Errorf("accepted %s", url)
		}
	}
	if _, err := Address("http://staging.example:80", "staging"); err == nil {
		t.Fatal("insecure staging")
	}
	if _, err := Address("https://localhost", "production"); err == nil {
		t.Fatal("unknown mode")
	}
}

func TestContainerBindingRequiresExplicitLocalMode(t *testing.T) {
	for _, tc := range []struct{ addr, mode, flag, want string }{{"127.0.0.1:18080", "local", "true", "0.0.0.0:18080"}, {"127.0.0.1:18080", "local", "", "127.0.0.1:18080"}} {
		got, err := containerAddress(tc.addr, tc.mode, tc.flag)
		if err != nil || got != tc.want {
			t.Fatal(got, err)
		}
	}
	for _, tc := range []struct{ addr, mode, flag string }{{"127.0.0.1:18080", "staging", "true"}, {"127.0.0.1:18080", "", "true"}, {"127.0.0.1:18080", "local", "false"}, {"service.example:8080", "local", "true"}, {"bad", "local", "true"}} {
		if _, err := containerAddress(tc.addr, tc.mode, tc.flag); err == nil {
			t.Fatal("unsafe container binding accepted")
		}
	}
}

func TestFreshAndGracefulServing(t *testing.T) {
	now := time.Now()
	calls := 0
	handler := Fresh(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(204) }), now.Add(time.Minute), func() time.Time { return now })
	for _, path := range []string{"/api/catalog", "/healthz"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 204 {
			t.Fatal(w.Code)
		}
	}
	now = now.Add(time.Minute)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/catalog", nil))
	if w.Code != 503 || calls != 2 {
		t.Fatal("expired metadata served")
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, []Listener{{Addr: addr, Handler: handler}}) }()
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, e := client.Get("http://" + addr + "/healthz")
		if e == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(e)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if err := Run(context.Background(), nil); err == nil {
		t.Fatal("empty listeners")
	}
	if err := Run(context.Background(), []Listener{{Addr: "127.0.0.1:0"}}); err == nil {
		t.Fatal("nil handler")
	}
	occupied, _ := net.Listen("tcp", "127.0.0.1:0")
	defer occupied.Close()
	if err := Run(context.Background(), []Listener{{Addr: occupied.Addr().String(), Handler: handler}}); err == nil {
		t.Fatal("bind failure ignored")
	}
	// A second bind failure must release the first listener.
	if err := Run(context.Background(), []Listener{{Addr: addr, Handler: handler}, {Addr: occupied.Addr().String(), Handler: handler}}); err == nil {
		t.Fatal("second bind ignored")
	}
	again, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal("partial startup leaked listener")
	}
	again.Close()
}

func TestTLSServerShutdown(t *testing.T) {
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	cert := fixture.TLS.Certificates[0]
	fixture.Close()
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, []Listener{{Addr: addr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), TLS: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}}})
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := fixture.Client().Get("https://" + addr)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != 204 {
				t.Fatal(resp.StatusCode)
			}
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStartHookRetriesWithoutBlockingPublicPages(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	calls := atomic.Int32{}
	go func() {
		done <- Run(ctx, []Listener{{Addr: addr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), Start: func(ctx context.Context) error {
			if calls.Add(1) == 1 {
				return errors.New("temporarily unavailable")
			}
			return nil
		}}})
	}()
	deadline := time.Now().Add(3 * time.Second)
	for calls.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("startup hook did not retry")
		}
		time.Sleep(10 * time.Millisecond)
	}
	response, err := http.Get("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 204 {
		t.Fatal(response.StatusCode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestForeignSyntheticEnvironmentControlRejected(t *testing.T) {
	d := t.TempDir()
	root, path := filepath.Join(d, "keys"), filepath.Join(d, "config.jws")
	if _, err := deployment.SetupLocal(root, path); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"CAX_MODE": "local", "CAX_KEYS_DIR": root, "CAX_CONFIG_FILE": path, "CAX_CONFIG_SIGNER": filepath.Join(root, "public/config-signing.jwk"), "CAX_SYNTHETIC_PROFILE": "synthetic-validated-v1"}
	if _, err := Load(func(k string) string { return env[k] }); err == nil {
		t.Fatal("ordinary profile accepted synthetic control")
	}
}
