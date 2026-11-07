package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testAdminDSN string

// Tests own one ephemeral cluster and a separate database/role per store.
func TestMain(m *testing.M) {
	testAdminDSN = os.Getenv("CAX_TEST_DATABASE_URL")
	if testAdminDSN != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "cax-agency-pg-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	data := filepath.Join(dir, "data")
	run := func(name string, args ...string) error {
		b, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w: %s", name, err, b)
		}
		return nil
	}
	if err = run("initdb", "-D", data, "--no-locale", "-E", "UTF8", "--auth=trust"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if err = run("pg_ctl", "-D", data, "-l", filepath.Join(dir, "postgres.log"), "-o", fmt.Sprintf("-h 127.0.0.1 -p %d -k %s -F", port, dir), "-w", "start"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	testAdminDSN = fmt.Sprintf("postgres://%s@127.0.0.1:%d/postgres?sslmode=disable", os.Getenv("USER"), port)
	code := m.Run()
	if err := run("pg_ctl", "-D", data, "-m", "immediate", "-w", "stop"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

type agencyFixture struct {
	env      map[string]string
	manifest deployment.Manifest
	signer   trust.Keys
	path     string
}

func agencyFixtureFor(t *testing.T) *agencyFixture {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	path := filepath.Join(dir, "config.jws")
	manifest, err := deployment.SetupLocal(root, path)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := trust.LoadKeys(filepath.Join(root, "authority", "signing"))
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(context.Background(), testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	db := fmt.Sprintf("mockagency_%d", time.Now().UnixNano())
	if _, err = admin.Exec(context.Background(), "CREATE DATABASE "+pgx.Identifier{db}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)")
		admin.Close(context.Background())
	})
	u, err := url.Parse(testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + db
	return &agencyFixture{manifest: manifest, signer: signer, path: path, env: map[string]string{"CAX_MODE": "local", "CAX_KEYS_DIR": root, "CAX_CONFIG_FILE": path, "CAX_CONFIG_SIGNER": filepath.Join(root, "public", "config-signing.jwk"), "CAX_AGENCY_ID": "agency-a", "CAX_AGENCY_A_DSN": u.String(), "CAX_AGENCY_B_DSN": u.String(), "CAX_OPERATOR_TOKEN_A": strings.Repeat("a", 32), "CAX_OPERATOR_TOKEN_B": strings.Repeat("b", 32)}}
}
func (f *agencyFixture) get(k string) string { return f.env[k] }
func (f *agencyFixture) write(t *testing.T) {
	t.Helper()
	signed, err := trust.Sign(f.manifest, f.signer.Signing, "cax-config+jws")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.path, []byte(signed), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildLoadsOwnAgencyAndSeparatesTLSListeners(t *testing.T) {
	f := agencyFixtureFor(t)
	listeners, close, err := build(f.get)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	if len(listeners) != 3 || listeners[2].Addr != "127.0.0.1:8100" || listeners[0].Addr != "127.0.0.1:8082" || listeners[0].TLS != nil || listeners[1].Addr != "127.0.0.1:9442" || listeners[1].TLS == nil {
		t.Fatalf("incorrect listeners: %+v", listeners)
	}
	for _, path := range []string{"/healthz", "/readyz", "/support"} {
		w := httptest.NewRecorder()
		listeners[0].Handler.ServeHTTP(w, httptest.NewRequest("GET", "http://agency-a.localhost:8082"+path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if path == "/support" && !strings.Contains(w.Body.String(), "synthetic") {
			t.Fatal("missing simulation notice")
		}
	}
	w := httptest.NewRecorder()
	listeners[0].Handler.ServeHTTP(w, httptest.NewRequest("POST", "http://agency-a.localhost:8082/federation/v1/access-status:batch", strings.NewReader(`{}`)))
	if w.Code != 403 {
		t.Fatalf("public citizen reached federation: %d", w.Code)
	}
	close()
	w = httptest.NewRecorder()
	listeners[0].Handler.ServeHTTP(w, httptest.NewRequest("GET", "http://agency-a.localhost:8082/readyz", nil))
	if w.Code != 503 {
		t.Fatalf("store not closed: %d", w.Code)
	}
}

func TestBuildSecondAgencyAndStagingTLS(t *testing.T) {
	f := agencyFixtureFor(t)
	f.env["CAX_AGENCY_ID"] = "agency-b"
	f.env["CAX_MODE"] = "staging"
	m := &f.manifest
	m.Mode = "staging"
	m.IDMEIssuer = "https://api.idmelabs.com/oidc"
	m.PortalURL = "https://cax.localhost:8080"
	m.GatewayPublicURL = "https://gateway.localhost:8081"
	for i := range m.Agencies {
		m.Agencies[i].PublicURL = strings.Replace(m.Agencies[i].PublicURL, "http:", "https:", 1)
		m.Agencies[i].ReviewerURL = strings.Replace(m.Agencies[i].ReviewerURL, "http:", "https:", 1)
		m.Catalog.Services[i].SupportUrl = m.Agencies[i].PublicURL + "/support"
	}
	f.write(t)
	if _, close, err := build(f.get); err == nil {
		if close != nil {
			close()
		}
		t.Fatal("staging accepted seeded-local credential")
	}
	for _, file := range []string{"reviewer.json", "reviewer-admin.json"} {
		credentialPath := filepath.Join(f.env["CAX_KEYS_DIR"], "agency-b", file)
		credential, err := os.ReadFile(credentialPath)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(credentialPath, bytes.ReplaceAll(credential, []byte("seeded-local"), []byte("agency")), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.write(t)
	listeners, close, err := build(f.get)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	if listeners[0].TLS == nil || listeners[1].TLS == nil || listeners[0].Addr != "agency-b.localhost:8083" {
		t.Fatalf("staging public TLS or agency selection incorrect: %+v", listeners)
	}
}

func TestConfigurationFailuresDoNotLeakSecrets(t *testing.T) {
	f := agencyFixtureFor(t)
	for _, change := range []func(){func() { f.env["CAX_MODE"] = "" }, func() { f.env["CAX_AGENCY_ID"] = "" }, func() { f.env["CAX_AGENCY_ID"] = "gateway" }, func() { f.env["CAX_AGENCY_A_DSN"] = "" }, func() {
		f.env["CAX_AGENCY_A_DSN"] = "postgres://secret@127.0.0.1:1/missing?sslmode=disable&connect_timeout=1"
	}, func() { f.env["CAX_OPERATOR_TOKEN_A"] = "short" }} {
		original := map[string]string{}
		for k, v := range f.env {
			original[k] = v
		}
		change()
		if listeners, close, err := build(f.get); err == nil {
			if close != nil {
				close()
			}
			t.Fatalf("invalid config accepted: %+v", listeners)
		}
		var out, errs bytes.Buffer
		if code := run(context.Background(), nil, f.get, &out, &errs); code == 0 || strings.Contains(errs.String(), "secret") {
			t.Fatalf("unsafe startup failure code=%d output=%s", code, errs.String())
		}
		f.env = original
	}
	root := f.env["CAX_KEYS_DIR"]
	key := filepath.Join(root, "agency-a", "signing.pem")
	original, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(key)
	if _, _, err = build(f.get); err == nil {
		t.Fatal("missing own keys accepted")
	}
	os.WriteFile(key, original, 0600)
	tlsKey := filepath.Join(root, "agency-a", "tls.key")
	os.Chmod(tlsKey, 0644)
	if _, _, err = build(f.get); err == nil {
		t.Fatal("unsafe TLS keys accepted")
	}
	os.Chmod(tlsKey, 0600)
	fresh, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	f.manifest.Agencies[0].Signing.Key = &fresh.Signing.PublicKey
	f.write(t)
	if _, _, err = build(f.get); err == nil {
		t.Fatal("wrong own keys accepted")
	}
}

func TestRunGracefullyStopsAndReportsListenerFailure(t *testing.T) {
	f := agencyFixtureFor(t)
	// Signed origins require a real port; reserve two ephemeral loopback ports
	// before exercising the cancelled runtime and deliberate listener collision.
	public, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	internal, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		public.Close()
		t.Fatal(err)
	}
	_, publicPort, _ := net.SplitHostPort(public.Addr().String())
	_, internalPort, _ := net.SplitHostPort(internal.Addr().String())
	public.Close()
	internal.Close()
	f.manifest.Agencies[0].PublicURL = "http://agency-a.localhost:" + publicPort
	f.manifest.Agencies[0].InternalURL = "https://agency-a.localhost:" + internalPort
	f.manifest.Catalog.Services[0].SupportUrl = f.manifest.Agencies[0].PublicURL + "/support"
	f.write(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errs bytes.Buffer
	if code := run(ctx, nil, f.get, &out, &errs); code != 0 {
		t.Fatalf("graceful shutdown: %d %s", code, errs.String())
	}
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	_, port, _ := net.SplitHostPort(occupied.Addr().String())
	f.manifest.Agencies[0].PublicURL = "http://agency-a.localhost:" + port
	f.manifest.Catalog.Services[0].SupportUrl = f.manifest.Agencies[0].PublicURL + "/support"
	f.write(t)
	if code := run(context.Background(), nil, f.get, &out, &errs); code == 0 {
		t.Fatal("listener failure ignored")
	}
	if code := run(context.Background(), []string{"--help"}, f.get, &out, &errs); code != 0 {
		t.Fatal("help failed")
	}
	if code := run(context.Background(), []string{"unexpected"}, f.get, &out, &errs); code != 2 {
		t.Fatal("positional argument accepted")
	}
}

func TestLifecycleDeliveryHookAndPrivateMetrics(t *testing.T) {
	f := agencyFixtureFor(t)
	// Reprovision only a new temporary metadata/key location with the negotiated
	// capability, retaining this test's own isolated agency database.
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	path := filepath.Join(dir, "config.jws")
	_, err := deployment.SetupLocalWithOptions(root, path, deployment.SetupOptions{Provider: "synthetic", SyntheticProfile: "synthetic-validated-v1", LifecycleEvents: true, BasePort: 37080})
	if err != nil {
		t.Fatal(err)
	}
	f.env["CAX_KEYS_DIR"] = root
	f.env["CAX_CONFIG_FILE"] = path
	f.env["CAX_CONFIG_SIGNER"] = filepath.Join(root, "public", "config-signing.jwk")
	listeners, close, err := build(f.get)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	if listeners[1].Start == nil || listeners[0].Start != nil {
		t.Fatal("delivery lifecycle not private")
	}
	w := httptest.NewRecorder()
	listeners[1].Handler.ServeHTTP(w, httptest.NewRequest("GET", "https://agency-a.localhost/internal/v1/delivery-metrics", nil))
	if w.Code != 403 {
		t.Fatal("metrics exposed without mTLS", w.Code)
	}
	rootID, err := transport.LoadIdentity(root, "cax")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "https://agency-a.localhost/internal/v1/delivery-metrics", nil)
	cert, err := x509.ParseCertificate(rootID.Certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}, PeerCertificates: []*x509.Certificate{cert}}
	w = httptest.NewRecorder()
	listeners[1].Handler.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"attempts":0`) {
		t.Fatal("private aggregate metrics", w.Code, w.Body.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = listeners[1].Start(ctx); err != nil {
		t.Fatal("cancelled startup failed to stop cleanly", err)
	}
}
