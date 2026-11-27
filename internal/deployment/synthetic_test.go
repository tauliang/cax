package deployment

import (
	"encoding/json"
	"github.com/go-jose/go-jose/v4"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSyntheticProfileIsSeparateAndLocal(t *testing.T) {
	d := t.TempDir()
	m, err := SetupLocalWithOptions(filepath.Join(d, "keys"), filepath.Join(d, "config.jws"), SetupOptions{Provider: "synthetic", BasePort: 35080, SyntheticProfile: "synthetic-validated-v1"})
	if err != nil {
		t.Fatal(err)
	}
	if m.CSPID != "synthetic" || m.SyntheticProfile != "synthetic-validated-v1" || m.SyntheticIssuer != "http://127.0.0.1:35089/synthetic" || m.Version != "5.0.0" {
		t.Fatal("incorrect synthetic profile")
	}
	if _, err = Load(filepath.Join(d, "config.jws"), filepath.Join(d, "keys/public/config-signing.jwk"), "local", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(filepath.Join(d, "config.jws"), filepath.Join(d, "keys/public/config-signing.jwk"), "staging", time.Now()); err == nil {
		t.Fatal("staging accepted synthetic")
	}
	f := validFixture(t)
	signer := jose.JSONWebKey{Key: &f.signer.PublicKey, KeyID: "config-v1", Use: "sig", Algorithm: "ES256"}
	for _, change := range []func(*Manifest){func(m *Manifest) { m.SyntheticProfile = "wrong" }, func(m *Manifest) { m.SyntheticIssuer = "https://idp.int.identitysandbox.gov/" }, func(m *Manifest) { m.SyntheticIssuer = "http://127.0.0.1:35089" }, func(m *Manifest) { m.CSPID = "logingov" }, func(m *Manifest) { m.CSPID = "idme" }, func(m *Manifest) { m.Version = "4.0.0" }, func(m *Manifest) { m.IDMEIssuer = "https://api.idmelabs.com/oidc" }, func(m *Manifest) { m.Upstream = &Upstream{Issuer: "https://idp.int.identitysandbox.gov/"} }} {
		bad := m
		change(&bad)
		if validate(bad, signer, "local", time.Now()) {
			t.Fatal("mixed synthetic manifest accepted")
		}
	}

	for _, provider := range []string{"idme", "logingov", "other"} {
		d := t.TempDir()
		if _, err := SetupLocalWithOptions(filepath.Join(d, "keys"), filepath.Join(d, "config.jws"), SetupOptions{Provider: provider, BasePort: 35080, SyntheticProfile: "synthetic-validated-v1"}); err == nil {
			t.Fatal("foreign profile accepted", provider)
		}
	}
}

func TestSyntheticComposeConfigurationKeepsOwnedLoopbackNamespace(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker Compose unavailable")
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(repo, "var-synthetic-compose-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	run := func(action string) []byte {
		t.Helper()
		cmd := exec.Command("bash", "scripts/compose-local.sh", action)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "CAX_PROVIDER=synthetic", "CAX_SYNTHETIC_PROFILE=synthetic-validated-v1", "CAX_COMPOSE_DIR="+root, "CAX_COMPOSE_BASE_PORT=37080", "CAX_COMPOSE_PROJECT=cax-t09-config-only")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal("owned compose configuration failed", action, err)
		}
		return out
	}
	run("setup")
	var model struct {
		Services map[string]struct {
			NetworkMode string            `json:"network_mode"`
			Environment map[string]string `json:"environment"`
		}
	}
	if json.Unmarshal(run("config"), &model) != nil {
		t.Fatal("invalid resolved compose")
	}
	for _, role := range []string{"fixture", "gateway"} {
		s := model.Services[role]
		if s.NetworkMode != "service:cax" || s.Environment["CAX_SYNTHETIC_PROFILE"] != "synthetic-validated-v1" || s.Environment["CAX_ALLOW_FIXTURE"] != "true" {
			t.Fatal("synthetic profile lost namespace or opt-in", role)
		}
	}
	if model.Services["fixture"].Environment["FIXTURE_ISSUER"] != "http://127.0.0.1:37089/synthetic" {
		t.Fatal("issuer changed between host and container")
	}
}
