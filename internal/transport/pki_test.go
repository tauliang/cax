package transport

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRealMutualTLSAndServerRolePinning(t *testing.T) {
	root := t.TempDir()
	if err := Provision(root); err != nil {
		t.Fatal(err)
	}
	agency, err := LoadIdentity(root, "agency-a")
	if err != nil {
		t.Fatal(err)
	}
	cax, err := LoadIdentity(root, "cax")
	if err != nil {
		t.Fatal(err)
	}
	operator, err := LoadIdentity(root, "operator")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(Secure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		thumb, err := Caller(r, "cax")
		if err != nil {
			Error(w, 403, "forbidden", "Not authorized.")
			return
		}
		if len(thumb) != 43 {
			t.Error("noncanonical thumbprint")
		}
		JSON(w, 200, map[string]bool{"authorized": true})
	})))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = agency.ServerTLS()
	srv.StartTLS()
	defer srv.Close()
	for _, tt := range []struct {
		name   string
		client *http.Client
		want   int
	}{
		{"authorized", cax.Client("agency-a"), 200},
		{"wrong caller", operator.Client("agency-a"), 403},
		{"no client identity", &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: cax.Roots, MinVersion: tls.VersionTLS13}}}, 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := tt.client.Get(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != tt.want {
				t.Fatalf("status %d want %d", res.StatusCode, tt.want)
			}
		})
	}
	if res, err := cax.Client("gateway").Get(srv.URL); err == nil {
		res.Body.Close()
		t.Fatal("wrong server role accepted")
	}
	localHostURL := strings.Replace(srv.URL, "127.0.0.1", "agency-a.localhost", 1)
	res, err := cax.Client("agency-a").Get(localHostURL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	oldTLS := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: cax.Roots, MaxVersion: tls.VersionTLS12}}}
	if res, err := oldTLS.Get(srv.URL); err == nil {
		res.Body.Close()
		t.Fatal("TLS 1.2 accepted")
	}
	if err := Provision(root); err == nil {
		t.Fatal("existing PKI overwritten")
	}
}

func TestUnsafeKeyFilesAndDirectoriesFailClosed(t *testing.T) {
	root := t.TempDir()
	if err := Provision(root); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(root, "../cax"); err == nil {
		t.Fatal("unknown role accepted")
	}
	key := filepath.Join(root, "cax", "tls.key")
	original, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(root, "cax"); err == nil {
		t.Fatal("world-readable key accepted")
	}
	os.Chmod(key, 0600)
	if err := os.WriteFile(key, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(root, "cax"); err == nil {
		t.Fatal("invalid key accepted")
	}
	os.WriteFile(key, original, 0600)
	if err := os.Chmod(root, 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(root, "cax"); err == nil {
		t.Fatal("writable key directory accepted")
	}
	os.Chmod(root, 0700)
	if err := os.WriteFile(filepath.Join(root, "public", "ca.crt"), []byte("invalid"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(root, "cax"); err == nil {
		t.Fatal("invalid CA accepted")
	}
	if certificateRole(&x509.Certificate{}, "cax") {
		t.Fatal("certificate without role accepted")
	}
}
