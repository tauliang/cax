package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/trust"
)

func TestRequiresExplicitFixtureFlagBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	manifest := filepath.Join(dir, "config.jws")
	var out, errs bytes.Buffer
	code := run([]string{"--keys-dir", root, "--manifest-file", manifest}, &out, &errs)
	if code == 0 {
		t.Fatal("implicit fixture setup admitted")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("setup wrote keys without explicit fixture opt-in")
	}
	if !strings.Contains(errs.String(), "--local-fixture") {
		t.Fatal("missing explicit opt-in explanation")
	}
}

func TestExplicitLocalSetupWritesLoadableConfigWithoutPrintingSecrets(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	manifest := filepath.Join(dir, "config.jws")
	var out, errs bytes.Buffer
	if code := run([]string{"--local-fixture", "--keys-dir", root, "--manifest-file", manifest}, &out, &errs); code != 0 {
		t.Fatalf("setup exit=%d: %s", code, errs.String())
	}
	if _, err := deployment.Load(manifest, filepath.Join(root, "public", "config-signing.jwk"), "local", time.Now()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String()+errs.String(), "fixture-secret") || strings.Contains(out.String()+errs.String(), "CAX_OPERATOR_TOKEN") {
		t.Fatal("setup printed credentials")
	}
	if code := run([]string{"--local-fixture", "--keys-dir", root, "--manifest-file", manifest}, &out, &errs); code == 0 {
		t.Fatal("repeated setup overwrote deployment")
	}
}

func TestUsageAndInvalidFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want int
	}{{[]string{"--help"}, 0}, {[]string{"--unknown"}, 2}, {[]string{"--local-fixture", "unexpected"}, 2}} {
		var out, errs bytes.Buffer
		if code := run(tc.args, &out, &errs); code != tc.want {
			t.Fatalf("args %v: code%d want%d", tc.args, code, tc.want)
		}
	}
}

func TestExplicitCustomBasePort(t *testing.T) {
	dir := t.TempDir()
	root, manifest := filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws")
	var out, errs bytes.Buffer
	if code := run([]string{"--local-fixture", "--base-port", "18080", "--keys-dir", root, "--manifest-file", manifest}, &out, &errs); code != 0 {
		t.Fatalf("custom base code%d: %s", code, errs.String())
	}
	m, err := deployment.Load(manifest, filepath.Join(root, "public", "config-signing.jwk"), "local", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if m.PortalURL != "http://cax.localhost:18080" || m.IDMEIssuer != "http://127.0.0.1:18089" {
		t.Fatal("custom base ignored")
	}
}

func TestInspectReviewerCapabilityRequiresValidSignedMetadata(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	manifest := filepath.Join(dir, "config.jws")
	m, err := deployment.SetupLocal(root, manifest)
	if err != nil {
		t.Fatal(err)
	}
	inspect := func() (int, string) {
		var out, errs bytes.Buffer
		code := run([]string{"--inspect-reviewer", "--keys-dir", root, "--manifest-file", manifest}, &out, &errs)
		return code, out.String()
	}
	if code, out := inspect(); code != 0 || out != "enabled\n" {
		t.Fatalf("v3: %d %q", code, out)
	}
	signer, err := trust.LoadKeys(filepath.Join(root, "authority", "signing"))
	if err != nil {
		t.Fatal(err)
	}
	m.Version = "1.0.0"
	m.FederationCapabilities = nil
	for i := range m.Agencies {
		m.Agencies[i].ReviewerURL = ""
		m.Agencies[i].ActionRequirements = nil
		service := &m.Catalog.Services[i]
		service.AllowedActions = service.AllowedActions[:len(service.AllowedActions)-1]
	}
	token, err := trust.Sign(m, signer.Signing, "cax-config+jws")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(manifest, []byte(token), 0644); err != nil {
		t.Fatal(err)
	}
	if code, out := inspect(); code != 0 || out != "disabled\n" {
		t.Fatalf("v1: %d %q", code, out)
	}
	if err = os.WriteFile(manifest, []byte("tampered"), 0644); err != nil {
		t.Fatal(err)
	}
	if code, _ := inspect(); code == 0 {
		t.Fatal("tampered signed metadata accepted")
	}
	var out, errs bytes.Buffer
	if code := run([]string{"--inspect-reviewer", "--local-fixture"}, &out, &errs); code != 2 {
		t.Fatalf("conflicting modes %d", code)
	}
}
