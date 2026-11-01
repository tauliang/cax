package deployment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCustomBasePortProducesSignedConsistentOriginsAndEnvironment(t *testing.T) {
	dir := t.TempDir()
	root, path := filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws")
	m, err := SetupLocalWithBasePort(root, path, 18080)
	if err != nil {
		t.Fatal(err)
	}
	if m.PortalURL != "http://cax.localhost:18080" || m.GatewayPublicURL != "http://gateway.localhost:18081" || m.GatewayInternalURL != "https://gateway.localhost:19441" || m.IDMEIssuer != "http://127.0.0.1:18089" {
		t.Fatalf("wrong custom origins: %+v", m)
	}
	if m.Agencies[0].PublicURL != "http://agency-a.localhost:18082" || m.Agencies[0].InternalURL != "https://agency-a.localhost:19442" || m.Agencies[1].PublicURL != "http://agency-b.localhost:18083" || m.Agencies[1].InternalURL != "https://agency-b.localhost:19443" {
		t.Fatal("wrong agency ports")
	}
	if _, err = Load(path, filepath.Join(root, "public", "config-signing.jwk"), "local", time.Now()); err != nil {
		t.Fatal(err)
	}
	env, err := os.ReadFile(filepath.Join(dir, "local.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"FIXTURE_ISSUER='http://127.0.0.1:18089'", "FIXTURE_REDIRECT_URI='http://gateway.localhost:18081/auth/idme/callback'", "CAX_FULLSTACK_URL='http://cax.localhost:18080'", "CAX_AGENCY_A_PUBLIC_URL='http://agency-a.localhost:18082'", "CAX_AGENCY_B_PUBLIC_URL='http://agency-b.localhost:18083'"} {
		if !strings.Contains(string(env), line+"\n") {
			t.Fatalf("missing environment %s", line)
		}
	}
}

func TestInvalidBasePortCreatesNoFiles(t *testing.T) {
	for _, base := range []int{-1, 0, 1023, 64173, 65535} {
		dir := t.TempDir()
		root, path := filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws")
		if _, err := SetupLocalWithBasePort(root, path, base); err == nil {
			t.Fatalf("base%d admitted", base)
		}
		if _, err := os.Lstat(root); !os.IsNotExist(err) {
			t.Fatalf("invalid base%d wrote keys", base)
		}
	}
}

func TestReviewerOriginsAreDistinctAndSigned(t *testing.T) {
	dir := t.TempDir()
	m, err := SetupLocalWithBasePort(filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws"), 18080)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keys", "agency-a", "reviewer-admin.json")); err != nil {
		t.Fatalf("missing private admin credential: %v", err)
	}
	if m.Version != "4.0.0" || m.Agencies[0].ReviewerURL != "http://review-agency-a.localhost:18100" {
		t.Fatalf("reviewer origin: %+v", m.Agencies[0])
	}
	loaded, err := Load(filepath.Join(dir, "config.jws"), filepath.Join(dir, "keys", "public", "config-signing.jwk"), "local", time.Now())
	if err != nil || loaded.Agencies[0].ReviewerURL != m.Agencies[0].ReviewerURL {
		t.Fatalf("signed origin: %+v %v", loaded, err)
	}
}
