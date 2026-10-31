package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/deployment"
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
