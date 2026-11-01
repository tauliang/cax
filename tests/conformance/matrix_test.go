package conformance

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecutableMatrixIndependentProfiles(t *testing.T) {
	dsn := os.Getenv("CAX_CONFORMANCE_DATABASE_URL")
	if dsn == "" {
		t.Skip("run scripts/conformance.py for owned PostgreSQL integration")
	}
	root := filepath.Join(filepath.Dir(os.Getenv("CAX_CONFORMANCE_PGDATA")), "test-"+token())
	t.Cleanup(func() { os.RemoveAll(root) })
	guard := guardProviderNetwork(t)
	reports, err := Matrix(context.Background(), root, dsn)
	if guard.denied.Load() != 0 {
		t.Fatal("kit attempted external provider traffic")
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 7 {
		t.Fatalf("profiles: %d", len(reports))
	}
	for _, r := range reports {
		found := false
		for _, c := range r.Cases {
			if c.Name == "owned-information-challenge" {
				found = true
			}
		}
		if !found {
			t.Fatal("missing owned information challenge matrix case")
		}
		if !r.Passed || len(r.Cases) < 30 {
			b, _ := json.MarshalIndent(r, "", "  ")
			t.Fatalf("matrix incomplete: %s", b)
		}
	}
}
func TestConfigRoundTripAndRequiredFloor(t *testing.T) {
	if _, err := ReadConfig(strings.NewReader(`{"version":"1.0.0","endpoint":"https://example.com:443","control_url":"https://127.0.0.1:9"}`)); err == nil {
		t.Fatal("external endpoint accepted")
	}
	r := Negotiate([]string{"v2"}, Required, nil, nil)
	if r.Passed {
		t.Fatal("empty suite passed")
	}
}

func TestHostCannotUseAdminOrUnguardedDatabase(t *testing.T) {
	dsn := os.Getenv("CAX_CONFORMANCE_DATABASE_URL")
	if dsn == "" {
		t.Skip("owned fixture required")
	}
	root := filepath.Join(t.TempDir(), "must-not-create")
	host, err := StartHost(context.Background(), root, dsn, "reference")
	if host != nil {
		host.Close()
	}
	if err == nil {
		t.Fatal("host accepted admin database outside owned per-profile allocation")
	}
	if _, err = os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("host allocated state before ownership guard")
	}
}
