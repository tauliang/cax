package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/tauliang/cax/internal/agencyhttp"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/transport"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScenarioCLIUsesSignedMarkerAndMutualTLSForPlanAndApply(t *testing.T) {
	f := cliFixtureFor(t)
	id, err := transport.LoadIdentity(f.env["CAX_KEYS_DIR"], "agency-a")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if _, err := transport.Caller(r, "operator"); err != nil || r.Header.Get("Authorization") != "Bearer "+f.env["CAX_OPERATOR_TOKEN_A"] {
			t.Fatal("missing operator authentication")
		}
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "plan") {
			json.NewEncoder(w).Encode(agencyhttp.ScenarioPlan{Version: "1.0.0", Name: "timed-grants@1", Profile: "fixture", Actions: []string{"advance"}, Simulation: "Local agency simulation; provider identities, trust and security time are unchanged."})
			return
		}
		if r.Method == "POST" {
			var in agencyhttp.ScenarioInput
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Name != "timed-grants@1" || in.Seconds != 3600 {
				t.Error("wrong scenario body")
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"version": "1.0.0", "profile": "fixture", "agency": "agency-a", "business_offset_seconds": 3600, "delivery_fault": "none", "agency_unavailable": false, "injected_held_attempts": 0, "injected_replays": 0})
	}))
	server.TLS = id.ServerTLS()
	server.StartTLS()
	defer server.Close()
	f.manifest.Agencies[0].InternalURL = server.URL
	f.write(t)
	root, _ := filepath.EvalSymlinks(filepath.Dir(f.path))
	os.Chmod(root, 0700)
	if _, err = deployment.CreateLocalProject(root, "cli-scenario", f.path, f.env["CAX_KEYS_DIR"], map[string]string{"agency-a": f.env["CAX_OPERATOR_TOKEN_A"]}, false); err != nil {
		t.Fatal(err)
	}
	f.env["CAX_LOCAL_PROJECT_FILE"] = filepath.Join(root, "local-project.jws")
	for _, args := range [][]string{{"plan", "--name", "timed-grants@1"}, {"apply", "--name", "timed-grants@1", "--action", "advance", "--seconds", "3600"}, {"inspect"}, {"status"}, {"dry-run", "--name", "timed-grants@1"}} {
		var out, diagnostic bytes.Buffer
		if code := run(context.Background(), append([]string{"--agency", "agency-a", "scenario"}, args...), f.get, &out, &diagnostic); code != 0 {
			t.Fatal(code, diagnostic.String())
		}
		if strings.Contains(out.String(), f.env["CAX_OPERATOR_TOKEN_A"]) {
			t.Fatal("token leak")
		}
	}
	if calls != 5 {
		t.Fatal(calls)
	}
	f.env["CAX_LOCAL_PROJECT_FILE"] = "/absent/marker"
	var out, diagnostic bytes.Buffer
	if code := run(context.Background(), []string{"--agency", "agency-a", "scenario", "inspect"}, f.get, &out, &diagnostic); code == 0 || calls != 5 {
		t.Fatal("invalid marker reached server")
	}
}

func TestScenarioCLIRejectsUnscopedFlagsAndBadCredentialsBeforeNetwork(t *testing.T) {
	f := cliFixtureFor(t)
	root, _ := filepath.EvalSymlinks(filepath.Dir(f.path))
	os.Chmod(root, 0700)
	if _, err := deployment.CreateLocalProject(root, "cli-negatives", f.path, f.env["CAX_KEYS_DIR"], map[string]string{"agency-a": f.env["CAX_OPERATOR_TOKEN_A"]}, false); err != nil {
		t.Fatal(err)
	}
	f.env["CAX_LOCAL_PROJECT_FILE"] = filepath.Join(root, "local-project.jws")
	cases := [][]string{
		{}, {"unknown"}, {"inspect", "unexpected"}, {"inspect", "--name", "timed-grants@1"}, {"plan", "--name", "unknown@1"}, {"plan", "--name", "timed-grants@1", "--action", "advance"}, {"apply", "--name", "timed-grants@1", "--action", "change-system-clock"}, {"apply", "--name", "five-bundle-consent@1", "--action", "prepare-fixture", "--person", "email@example.test"}, {"apply", "--name", "events@1", "--action", "hold", "--person", "person-a"}, {"apply", "--name", "governance@1", "--action", "approve", "--starts-at", "invalid", "--expires-at", "invalid"}, {"inspect", "--unknown"},
	}
	for _, args := range cases {
		var out, diagnostic bytes.Buffer
		if code := run(context.Background(), append([]string{"--agency", "agency-a", "scenario"}, args...), f.get, &out, &diagnostic); code == 0 {
			t.Fatal("unsafe input accepted", args)
		}
		if out.Len() != 0 || strings.Contains(diagnostic.String(), f.env["CAX_OPERATOR_TOKEN_A"]) {
			t.Fatal("private diagnostic output")
		}
	}
	if len(f.requests) != 0 {
		t.Fatal("rejected input reached agency")
	}
	f.env["CAX_OPERATOR_TOKEN_A"] = strings.Repeat("z", 32)
	var out, diagnostic bytes.Buffer
	if run(context.Background(), []string{"--agency", "agency-a", "scenario", "inspect"}, f.get, &out, &diagnostic) == 0 || len(f.requests) != 0 {
		t.Fatal("wrong operator token reached agency")
	}
	delete(f.env, "CAX_CONFIG_FILE")
	if run(context.Background(), []string{"--agency", "agency-a", "scenario", "inspect"}, f.get, &out, &diagnostic) == 0 {
		t.Fatal("missing configuration accepted")
	}
}
