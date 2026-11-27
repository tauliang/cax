package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/tauliang/cax/internal/runtimeapp"
	"github.com/tauliang/cax/internal/trust"
)

func TestGatewayKeyReplacementRequiresMatchingSignedMetadata(t *testing.T) {
	f := loginGovRuntimeFixture(t)
	ctx := context.Background()
	assertReady := func() {
		t.Helper()
		settings, err := runtimeapp.Load(f.get)
		must(t, err)
		listeners, err := Build(ctx, settings, f.get)
		must(t, err)
		w := httptest.NewRecorder()
		listeners[0].Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, settings.Manifest.GatewayPublicURL+"/readyz", nil))
		if w.Code != 200 {
			t.Fatal("gateway not ready with matching trust material")
		}
	}
	assertReady()
	root := filepath.Join(f.settings.KeysDir, "gateway")
	old, err := trust.LoadKeys(root)
	must(t, err)
	replacement, err := trust.NewKeys()
	must(t, err)
	replacement.Derivation = old.Derivation
	retired := t.TempDir()
	// Keep local TLS and agency derivation roots in place for this rotation.
	// Only the generated fixture signing and encryption files are replaced.
	for _, file := range []string{"signing.pem", "encryption.pem", "derivation.pem"} {
		must(t, os.Rename(filepath.Join(root, file), filepath.Join(retired, file)))
	}
	must(t, trust.WriteKeys(root, replacement))
	loaded, err := trust.LoadKeys(root)
	must(t, err)
	if loaded.Signing.Equal(old.Signing) || loaded.Encryption.Equal(old.Encryption) ||
		!loaded.Signing.Equal(replacement.Signing) || !loaded.Encryption.Equal(replacement.Encryption) {
		t.Fatal("gateway did not load replacement signing and encryption keys")
	}
	settings, err := runtimeapp.Load(f.get)
	must(t, err)
	if _, err := Build(ctx, settings, f.get); err == nil {
		t.Fatal("gateway accepted new private keys with the old signed public key")
	}
	f.settings.Manifest.GatewaySigning.Key = &replacement.Signing.PublicKey
	f.write(t)
	assertReady()
}
