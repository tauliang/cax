package main

import (
	"bytes"
	"encoding/json"
	"github.com/tauliang/cax/internal/deployment"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectCommandsRequireOperatorAndPreserveState(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	keys, config := filepath.Join(root, "keys"), filepath.Join(root, "config.jws")
	if _, err := deployment.SetupLocalWithBasePort(keys, config, 35080); err != nil {
		t.Fatal(err)
	}
	args := []string{"--keys-dir", keys, "--manifest-file", config, "--project-action", "init", "--project-name", "cax-unit"}
	var out, diagnostic bytes.Buffer
	if code := run(args, &out, &diagnostic); code == 0 {
		t.Fatal("missing operator credentials accepted")
	}
	t.Setenv("CAX_OPERATOR_TOKEN_A", strings.Repeat("a", 32))
	out.Reset()
	diagnostic.Reset()
	if code := run(args, &out, &diagnostic); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	args = []string{"--keys-dir", keys, "--manifest-file", config, "--project-action", "inspect"}
	out.Reset()
	diagnostic.Reset()
	if code := run(args, &out, &diagnostic); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var got map[string]any
	if json.Unmarshal(out.Bytes(), &got) != nil || got["project"] != "cax-unit" || strings.Contains(out.String(), strings.Repeat("a", 32)) || got["operator_hashes"] != nil {
		t.Fatal(out.String())
	}
	t.Setenv("CAX_OPERATOR_TOKEN_A", strings.Repeat("b", 32))
	out.Reset()
	if code := run(args, &out, &diagnostic); code == 0 || out.Len() != 0 {
		t.Fatal("unauthorized inspection")
	}
}

func TestInspectLocalReportsOnlyVerifiedProfile(t *testing.T) {
	root := t.TempDir()
	keys, config := filepath.Join(root, "keys"), filepath.Join(root, "config.jws")
	if _, err := deployment.SetupLocalWithBasePort(keys, config, 36080); err != nil {
		t.Fatal(err)
	}
	var out, diagnostic bytes.Buffer
	if code := run([]string{"--inspect-local", "--keys-dir", keys, "--manifest-file", config}, &out, &diagnostic); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var result map[string]any
	if json.Unmarshal(out.Bytes(), &result) != nil || result["profile"] != "fixture" || len(result) != 3 {
		t.Fatal(out.String())
	}
}

func TestProjectSealRejectsMalformedInventoryAndWrongPurpose(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	keys, config := filepath.Join(root, "keys"), filepath.Join(root, "config.jws")
	if _, err := deployment.SetupLocalWithBasePort(keys, config, 35080); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 32)
	t.Setenv("CAX_OPERATOR_TOKEN_A", token)
	if _, err := deployment.CreateLocalProject(root, "seal-project", config, keys, map[string]string{"agency-a": token}, false); err != nil {
		t.Fatal(err)
	}
	inventory := filepath.Join(root, "resources.json")
	args := []string{"--keys-dir", keys, "--manifest-file", config, "--project-action", "seal", "--resource-file", inventory}
	var out, diagnostic bytes.Buffer
	if run(args, &out, &diagnostic) == 0 {
		t.Fatal("missing inventory accepted")
	}
	for _, raw := range []string{`[{"kind":"volume","id":"seal-project_postgres","name":"seal-project_postgres","private":"forbidden"}]`, `[] {}`, `null`} {
		os.WriteFile(inventory, []byte(raw), 0600)
		out.Reset()
		if run(args, &out, &diagnostic) == 0 || out.Len() != 0 {
			t.Fatal("malformed inventory accepted")
		}
	}
	os.WriteFile(inventory, []byte(`[{"kind":"volume","id":"seal-project_postgres","name":"seal-project_postgres"}]`), 0600)
	if run(args, &out, &diagnostic) != 0 {
		t.Fatal(diagnostic.String())
	}
	p, err := deployment.LoadLocalProject(filepath.Join(root, "local-project.jws"), config, filepath.Join(keys, "public/config-signing.jwk"))
	if err != nil || len(p.Resources) != 1 {
		t.Fatal(err)
	}
	for _, action := range []string{"unknown", "init"} {
		out.Reset()
		if projectCommand(action, "", keys, config, "", false, &out, &diagnostic) == 0 {
			t.Fatal("unsafe action accepted")
		}
	}
	out.Reset()
	if projectCommand("inspect", "another-project", keys, config, "", false, &out, &diagnostic) == 0 {
		t.Fatal("project collision accepted")
	}
}
