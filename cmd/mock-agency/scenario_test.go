package main

import (
	"crypto/tls"
	"crypto/x509"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/transport"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestScenarioRuntimeRequiresSignedMarkerAndUsesInternalListenerOnly(t *testing.T) {
	f := agencyFixtureFor(t)
	f.env["CAX_LOCAL_PROJECT_FILE"] = "/absent/project.jws"
	if _, close, err := build(f.get); err == nil {
		close()
		t.Fatal("invalid marker ignored")
	}
	root, _ := filepath.EvalSymlinks(filepath.Dir(f.path))
	os.Chmod(root, 0700)
	p, err := deployment.CreateLocalProject(root, "test-runtime", f.path, f.env["CAX_KEYS_DIR"], map[string]string{"agency-a": f.env["CAX_OPERATOR_TOKEN_A"]}, false)
	if err != nil {
		t.Fatal(err)
	}
	f.env["CAX_LOCAL_PROJECT_FILE"] = filepath.Join(p.Root, "local-project.jws")
	listeners, close, err := build(f.get)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	path := "/operator/scenarios/v1/inspect"
	r := httptest.NewRequest("GET", path, nil)
	w := httptest.NewRecorder()
	listeners[0].Handler.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatal("public scenario endpoint", w.Code)
	}
	id, err := transport.LoadIdentity(f.env["CAX_KEYS_DIR"], "operator")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(id.Certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest("GET", path, nil)
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	r.Header.Set("Authorization", "Bearer "+f.env["CAX_OPERATOR_TOKEN_A"])
	w = httptest.NewRecorder()
	listeners[1].Handler.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
