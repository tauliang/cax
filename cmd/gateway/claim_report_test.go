package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/logingov"
)

func TestClaimReportRestrictedToPrivateLocalRealProfile(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	private := filepath.Join(dir, "private")
	must(t, os.Mkdir(private, 0700))
	public := filepath.Join(dir, "public")
	must(t, os.Mkdir(public, 0755))
	link := filepath.Join(dir, "link")
	must(t, os.Symlink(private, link))
	real := deployment.Manifest{Mode: "local", CSPID: "logingov", Upstream: &deployment.Upstream{Issuer: logingov.SandboxIssuer}}
	if observer, err := claimReportObserver(real, "false", ""); observer != nil || err != nil {
		t.Fatal("no opt-in should disable claim reporting")
	}
	for _, tc := range []struct {
		manifest deployment.Manifest
		fixture  string
		dir      string
	}{
		{real, "true", private},
		{deployment.Manifest{Mode: "staging", CSPID: "logingov", Upstream: real.Upstream}, "false", private},
		{deployment.Manifest{Mode: "local", CSPID: "idme"}, "false", private},
		{deployment.Manifest{Mode: "local", CSPID: "logingov", Upstream: &deployment.Upstream{Issuer: "http://localhost:8080"}}, "false", private},
		{real, "false", public},
		{real, "false", link},
		{real, "false", "relative"},
	} {
		if observer, err := claimReportObserver(tc.manifest, tc.fixture, tc.dir); observer != nil || err == nil {
			t.Fatal("unsafe configuration enabled claim reporting")
		}
	}

	observer, err := claimReportObserver(real, "false", private)
	must(t, err)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { observer(logingov.ClaimReport{ClaimTypes: map[string]string{"iss": "string"}}) })
	}
	wg.Wait()
	path := filepath.Join(private, "logingov-claim-presence.json")
	info, err := os.Stat(path)
	must(t, err)
	if info.Mode().Perm() != 0600 {
		t.Fatal("claim report must be private")
	}
	data, err := os.ReadFile(path)
	must(t, err)
	if strings.Count(string(data), "\"claim_types\"") != 1 || !strings.Contains(string(data), "\"iss\":\"string\"") {
		t.Fatal("expected a single report")
	}
	observer(logingov.ClaimReport{})
	if _, err := claimReportObserver(real, "false", private); err == nil {
		t.Fatal("existing report must not be reused")
	}
}

func TestClaimReportCannotFollowAFileCreatedAfterStartup(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	dir := filepath.Join(root, "private")
	must(t, os.Mkdir(dir, 0700))
	real := deployment.Manifest{Mode: "local", CSPID: "logingov", Upstream: &deployment.Upstream{Issuer: logingov.SandboxIssuer}}
	observer, err := claimReportObserver(real, "false", dir)
	must(t, err)
	target := filepath.Join(dir, "target")
	must(t, os.WriteFile(target, []byte("preserve"), 0600))
	must(t, os.Symlink(target, filepath.Join(dir, "logingov-claim-presence.json")))
	observer(logingov.ClaimReport{ClaimTypes: map[string]string{"iss": "string"}})
	data, err := os.ReadFile(target)
	must(t, err)
	if string(data) != "preserve" {
		t.Fatal("report overwrote an existing file")
	}
}
