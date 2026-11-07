package deployment

import (
	"bytes"
	"encoding/json"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/trust"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLocalProjectAuthenticatesPurposeConfigurationAndOperator(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	keys, config := filepath.Join(root, "keys"), filepath.Join(root, "config.jws")
	if _, err := SetupLocalWithOptions(keys, config, SetupOptions{BasePort: 32080, Provider: "synthetic", SyntheticProfile: "synthetic-validated-v1"}); err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{"agency-a": strings.Repeat("a", 32), "agency-b": strings.Repeat("b", 32)}
	p, err := CreateLocalProject(root, "cax-test-project", config, keys, tokens, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Profile != "fixture" || p.Version != "1.0.0" || p.ConfigSHA256 == "" || p.RunID == "" {
		t.Fatal(p)
	}
	signer := filepath.Join(keys, "public/config-signing.jwk")
	got, err := LoadLocalProject(filepath.Join(root, "local-project.jws"), config, signer)
	if err != nil || got.Root != root {
		t.Fatalf("load: %v", err)
	}
	if !got.Authorize("agency-a", tokens["agency-a"]) || got.Authorize("agency-b", tokens["agency-a"]) || got.Authorize("agency-a", "") {
		t.Fatal("operator token crossed role boundary")
	}
	if !got.Allows("business-clock") || got.Allows("system-clock") || got.Allows("gateway-key") {
		t.Fatal("control allowlist")
	}
	if _, err = CreateLocalProject(root, "cax-test-project", config, keys, tokens, false); err == nil {
		t.Fatal("overwrote marker")
	}
	original, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(config, append(original, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadLocalProject(filepath.Join(root, "local-project.jws"), config, signer); err == nil {
		t.Fatal("accepted changed configuration")
	}
}

func TestLocalProjectRejectsUnownedPathsAndProfileConfusion(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	keys, config := filepath.Join(root, "keys"), filepath.Join(root, "config.jws")
	if _, err := SetupLocalWithBasePort(keys, config, 32080); err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{"agency-a": strings.Repeat("a", 32)}
	for _, project := range []string{"", "../foreign", "project with spaces"} {
		if _, err := CreateLocalProject(root, project, config, keys, tokens, false); err == nil {
			t.Fatal("invalid project", project)
		}
	}
	if _, err := CreateLocalProject(root, "safe", config, keys, tokens, true); err == nil {
		t.Fatal("fixture accepted as real")
	}
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(root, link)
	if _, err := CreateLocalProject(link, "safe", config, keys, tokens, false); err == nil {
		t.Fatal("symlink accepted")
	}
	os.Chmod(root, 0755)
	if _, err := CreateLocalProject(root, "safe", config, keys, tokens, false); err == nil {
		t.Fatal("public root accepted")
	}
}

func TestLocalProjectSealsExactResourcesAndRejectsTampering(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	keys, config := filepath.Join(root, "keys"), filepath.Join(root, "config.jws")
	if _, err := SetupLocalWithBasePort(keys, config, 32080); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 32)
	p, err := CreateLocalProject(root, "cax-resources", config, keys, map[string]string{"agency-a": token}, false)
	if err != nil {
		t.Fatal(err)
	}
	marker, signer := filepath.Join(root, "local-project.jws"), filepath.Join(keys, "public/config-signing.jwk")
	resources := []LocalResource{{Kind: "container", ID: strings.Repeat("c", 64), Name: "cax-resources-cax-1", Service: "cax"}, {Kind: "network", ID: strings.Repeat("d", 64), Name: "cax-resources_local"}, {Kind: "volume", ID: "cax-resources_postgres", Name: "cax-resources_postgres"}}
	if err = SealLocalResources(root, config, keys, "agency-a", token, resources); err != nil {
		t.Fatal(err)
	}
	got, err := LoadLocalProject(marker, config, signer)
	if err != nil || !reflect.DeepEqual(got.Resources, resources) || got.RunID != p.RunID {
		t.Fatal("inventory not bound", err)
	}
	original, _ := os.ReadFile(marker)
	for _, items := range [][]LocalResource{nil, {{Kind: "image", ID: "shared-postgres", Name: "shared-postgres"}}, {{Kind: "container", ID: "foreign", Name: "foreign", Service: "unknown"}}, {{Kind: "volume", ID: "v", Name: "v", Service: "cax"}}, {resources[0], resources[0]}, {{Kind: "network", ID: "x", Name: "../foreign"}}} {
		if SealLocalResources(root, config, keys, "agency-a", token, items) == nil {
			t.Fatal("unsafe resources accepted", items)
		}
	}
	if SealLocalResources(root, config, keys, "agency-b", token, resources) == nil {
		t.Fatal("wrong agency authenticated")
	}
	if current, _ := os.ReadFile(marker); !bytes.Equal(original, current) {
		t.Fatal("rejected update changed signed state")
	}
	authority, err := trust.LoadKeys(filepath.Join(keys, "authority/signing"))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	raw, _ := json.Marshal(got)
	json.Unmarshal(raw, &fields)
	fields["unknown_control"] = "provider-key"
	wrong, _ := trust.Sign(fields, authority.Signing, localProjectType)
	os.WriteFile(marker, []byte(wrong), 0600)
	if _, err = LoadLocalProject(marker, config, signer); err == nil {
		t.Fatal("signed unknown field accepted")
	}
	wrong, _ = trust.Sign(got, authority.Signing, "cax-config+jws")
	os.WriteFile(marker, []byte(wrong), 0600)
	if _, err = LoadLocalProject(marker, config, signer); err == nil {
		t.Fatal("cross-purpose token accepted")
	}
	os.WriteFile(marker, original, 0600)
	os.Chmod(marker, 0644)
	if _, err = LoadLocalProject(marker, config, signer); err == nil {
		t.Fatal("public marker accepted")
	}
}

func TestLocalProjectValidationRejectsWrongProfilesAndPrivilegeClaims(t *testing.T) {
	for _, m := range []Manifest{{Mode: "staging", CSPID: "synthetic"}, {Mode: "local", CSPID: "unknown"}, {Mode: "local", CSPID: "idme", IDMEIssuer: "https://foreign.example/oidc"}, {Mode: "local", CSPID: "idme", IDMEIssuer: "https://api.idmelabs.com/oidc"}} {
		if LocalProviderProfile(m) != "" {
			t.Fatal("not a local fixture", m.CSPID)
		}
	}
	for _, m := range []Manifest{{Mode: "local", CSPID: "logingov", Upstream: &Upstream{Issuer: logingov.SandboxIssuer}}, {Mode: "local", CSPID: "logingov", Upstream: &Upstream{Issuer: "http://127.0.0.1:8089"}}} {
		if LocalProviderProfile(m) == "" {
			t.Fatal("recognized local profile rejected")
		}
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	keys, config := filepath.Join(root, "keys"), filepath.Join(root, "config.jws")
	if _, err := SetupLocalWithBasePort(keys, config, 32080); err != nil {
		t.Fatal(err)
	}
	for _, tokens := range []map[string]string{{}, {"agency-a": "short"}, {"foreign-agency": strings.Repeat("x", 32)}} {
		if _, err := CreateLocalProject(root, "guarded-project", config, keys, tokens, false); err == nil {
			t.Fatal("invalid operator privileges", tokens)
		}
	}
	p, err := CreateLocalProject(root, "guarded-project", config, keys, map[string]string{"agency-a": strings.Repeat("a", 32)}, false)
	if err != nil {
		t.Fatal(err)
	}
	p.Controls = append(p.Controls, "provider-claims")
	if p.Allows("provider-claims") {
		t.Fatal("unknown signed control permitted")
	}
}
