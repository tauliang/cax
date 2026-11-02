package deployment

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// Exercise the launcher with genuine signed v1, v2 and v3 state and inspect
// the resolved Compose model, rather than assuming an override was selected.
func TestComposeReviewerPortsFollowSignedCapability(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker Compose CLI unavailable")
	}
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("Docker Compose CLI unavailable")
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(repo, "var-reviewer-compose-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	for _, p := range []string{"env", "db-init", "config", "keys/public"} {
		if err = os.MkdirAll(filepath.Join(root, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"env/fixture.env", "env/gateway.env", "env/agency-a.env", "env/agency-b.env", "env/operator.env", "db-init/admin-password", "db-init/init.sql"} {
		if err = os.WriteFile(filepath.Join(root, p), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	marker, _ := json.Marshal(map[string]any{"base": 30080, "project": "cax-reviewer-test", "path": root})
	if err = os.WriteFile(filepath.Join(root, ".compose-ready"), marker, 0600); err != nil {
		t.Fatal(err)
	}
	f := validFixture(t)
	signer, err := os.ReadFile(f.signerPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "keys/public/config-signing.jwk"), signer, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		change   func(*Manifest)
		reviewer bool
	}{
		{"v1", nil, false}, {"v2", asLoginGov, false}, {"v3", func(m *Manifest) {
			m.Version = "3.0.0"
			for i := range m.Agencies {
				m.Agencies[i].ReviewerURL = fmt.Sprintf("http://review-%s.localhost:%d", m.Agencies[i].ID, 30100+i)
			}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.write(t, tc.change, "cax-config+jws")
			token, err := os.ReadFile(f.manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(root, "config/config.jws"), token, 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", filepath.Join(repo, "scripts/compose-local.sh"), "legacy-inspect")
			cmd.Dir = repo
			cmd.Env = append(os.Environ(), "CAX_COMPOSE_DIR="+root, "CAX_COMPOSE_BASE_PORT=30080", "CAX_COMPOSE_PROJECT=cax-reviewer-test")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("config: %v: %s", err, out)
			}
			var model struct {
				Services map[string]struct {
					Ports []struct {
						Published string `json:"published"`
					} `json:"ports"`
				} `json:"services"`
			}
			if err = json.Unmarshal(out, &model); err != nil {
				t.Fatalf("config JSON: %v %s", err, out)
			}
			ports := map[string]bool{}
			for _, p := range model.Services["cax"].Ports {
				ports[p.Published] = true
			}
			for _, p := range []string{"30100", "30101", "30102", "30103"} {
				if ports[p] != tc.reviewer {
					t.Errorf("reviewer port %s presence=%v", p, ports[p])
				}
			}
		})
	}
}

func TestFreshComposeProvisioningPublishesReviewerPortsAndPrivateCredentials(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker Compose CLI unavailable")
	}
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("Docker Compose CLI unavailable")
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(repo, "var-reviewer-compose-fresh-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	env := append(os.Environ(), "CAX_COMPOSE_DIR="+root, "CAX_COMPOSE_BASE_PORT=31080", "CAX_COMPOSE_PROJECT=cax-reviewer-fresh")
	run := func(action string) []byte {
		t.Helper()
		cmd := exec.Command("bash", filepath.Join(repo, "scripts/compose-local.sh"), action)
		cmd.Dir = repo
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", action, err, out)
		}
		return out
	}
	run("setup")
	out := run("config")
	var model struct {
		Services map[string]struct {
			Ports []struct {
				Published string `json:"published"`
			} `json:"ports"`
		} `json:"services"`
	}
	if err = json.Unmarshal(out, &model); err != nil {
		t.Fatal(err)
	}
	ports := map[string]bool{}
	for _, p := range model.Services["cax"].Ports {
		ports[p.Published] = true
	}
	for _, port := range []string{"31100", "31101", "31102", "31103"} {
		if !ports[port] {
			t.Errorf("missing port %s", port)
		}
	}
	snapshot := func() map[string][32]byte {
		t.Helper()
		files := map[string][32]byte{}
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] = sha256.Sum256(data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	before := snapshot()
	run("setup")
	if after := snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatal("repeated Compose setup changed existing state")
	}
	for _, name := range []string{"agency-a", "agency-b", "agency-c", "agency-d"} {
		for _, file := range []string{"reviewer.json", "reviewer-admin.json"} {
			p := filepath.Join(root, "layouts", name, name, file)
			info, err := os.Stat(p)
			if err != nil || info.Mode().Perm()&0077 != 0 {
				t.Fatalf("unsafe credential %s: %v", p, err)
			}
			if _, err = os.Stat(filepath.Join(root, "layouts", "cax", name, file)); !os.IsNotExist(err) {
				t.Fatalf("credential present in CAX layout: %s", file)
			}
		}
	}
}
