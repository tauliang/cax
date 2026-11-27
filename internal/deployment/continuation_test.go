package deployment

import (
	"github.com/go-jose/go-jose/v4"
	"path/filepath"
	"testing"
	"time"
)

func TestContinuationManifestNegotiationRejectsLegacyUpgrade(t *testing.T) {
	dir := t.TempDir()
	m, err := SetupLocal(filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws"))
	if err != nil {
		t.Fatal(err)
	}
	f := validFixture(t)
	m.Version = "5.0.0"
	m.FederationCapabilities = append(m.FederationCapabilities, "verification_continuation_v1")
	if !validate(m, jose.JSONWebKey{Key: &f.signer.PublicKey, KeyID: "config-v1", Use: "sig", Algorithm: "ES256"}, "local", time.Now()) {
		t.Fatal("explicit v5 continuation capability rejected")
	}
	m.Version = "4.0.0"
	if validate(m, jose.JSONWebKey{Key: &f.signer.PublicKey, KeyID: "config-v1", Use: "sig", Algorithm: "ES256"}, "local", time.Now()) {
		t.Fatal("legacy version accepted continuation")
	}
}
func TestSetupNegotiatesVerificationWithoutChangingProviderProfile(t *testing.T) {
	dir := t.TempDir()
	root, path := filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws")
	m, err := SetupLocalWithOptions(root, path, SetupOptions{Provider: "logingov", BasePort: 34080, VerificationContinuation: true})
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "5.0.0" || m.Upstream.Scope != "openid" || m.Upstream.ACRValues != "urn:acr.login.gov:auth-only" {
		t.Fatal("capability upgraded provider request")
	}
	if _, err := Load(path, filepath.Join(root, "public/config-signing.jwk"), "local", time.Now()); err != nil {
		t.Fatal(err)
	}
	m.Version = "4.0.0"
	m.FederationCapabilities = m.FederationCapabilities[:4]
	m.Agencies[0].ActionRequirements[0].Version = "2.0.0"
	if validVerificationFeature(m) {
		t.Fatal("rule v2 entered legacy manifest")
	}
	m.Version = "5.0.0"
	if validVerificationFeature(m) {
		t.Fatal("missing capability accepted")
	}
}
