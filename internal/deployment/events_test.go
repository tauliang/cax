package deployment

import (
	"github.com/go-jose/go-jose/v4"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLifecycleNegotiationHasPinnedPrivateTargetForEveryCSP(t *testing.T) {
	for _, provider := range []string{"idme", "logingov", "synthetic"} {
		t.Run(provider, func(t *testing.T) {
			root := t.TempDir()
			opts := SetupOptions{BasePort: 36080, Provider: provider, LifecycleEvents: true}
			if provider == "synthetic" {
				opts.SyntheticProfile = "synthetic-validated-v1"
			}
			m, err := SetupLocalWithOptions(filepath.Join(root, "keys"), filepath.Join(root, "config.jws"), opts)
			if err != nil {
				t.Fatal(err)
			}
			if m.Version != "5.0.0" || !slices.Contains(m.FederationCapabilities, "lifecycle_events_v1") || m.CAXInternalURL != "https://cax.localhost:37440" {
				t.Fatal("missing pinned delivery target")
			}
			if _, err = Load(filepath.Join(root, "config.jws"), filepath.Join(root, "keys/public/config-signing.jwk"), "local", time.Now()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLifecyclePortAndSignedOriginBoundariesBeforeProvisioning(t *testing.T) {
	for _, base := range []int{65535 - 1365 + 1, 65535} {
		root := t.TempDir()
		keys := filepath.Join(root, "keys")
		if _, err := SetupLocalWithOptions(keys, filepath.Join(root, "config.jws"), SetupOptions{Provider: "idme", BasePort: base, LifecycleEvents: true}); err == nil {
			t.Fatal("out-of-range derived port accepted")
		}
		if _, err := os.Stat(keys); !os.IsNotExist(err) {
			t.Fatal("invalid port wrote private state")
		}
	}
	root := t.TempDir()
	m, err := SetupLocalWithOptions(filepath.Join(root, "keys"), filepath.Join(root, "config.jws"), SetupOptions{Provider: "idme", BasePort: 65535 - 1365, LifecycleEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	f := validFixture(t)
	signer := jose.JSONWebKey{Key: &f.signer.PublicKey, KeyID: "config-v1", Use: "sig", Algorithm: "ES256"}
	for _, bad := range []string{"", m.GatewayInternalURL, "http://cax.localhost:65530", "https://cax.localhost:65536", "https://cax.localhost:65530/path", "https://user@cax.localhost:65530", "https://cax.localhost:65530?webhook=x", "https://outside.example:65530"} {
		copy := m
		copy.CAXInternalURL = bad
		if validate(copy, signer, "local", time.Now()) {
			t.Fatalf("unsafe event origin accepted: %s", bad)
		}
	}
}
