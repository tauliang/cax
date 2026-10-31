package deployment

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/transport"
)

func TestCollegeDemoProvisioning(t *testing.T) {
	dir := t.TempDir()
	root, manifest := filepath.Join(dir, "keys"), filepath.Join(dir, "config.jws")
	m, err := SetupLocalWithOptions(root, manifest, SetupOptions{BasePort: 18080, Provider: "logingov"})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Agencies) != 4 || len(m.Catalog.Services) != 4 || len(m.Catalog.Bundles) != 2 {
		t.Fatalf("college services missing: %d agencies, %d services, %d bundles", len(m.Agencies), len(m.Catalog.Services), len(m.Catalog.Bundles))
	}
	loaded, err := Load(manifest, filepath.Join(root, "public/config-signing.jwk"), "local", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Catalog.Services[2].Id != "fafsa" || loaded.Catalog.Services[3].Id != "irs-tax" {
		t.Fatal("student services absent from signed catalog")
	}
	if loaded.Agencies[2].PublicURL != "http://agency-c.localhost:18084" || loaded.Agencies[3].PublicURL != "http://agency-d.localhost:18085" {
		t.Fatal("student service routes collide")
	}
	var roots [][]byte
	for _, a := range loaded.Agencies {
		key, err := LoadDerivation(root, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, prior := range roots {
			if bytes.Equal(key, prior) {
				t.Fatal("shared agency derivation root")
			}
		}
		roots = append(roots, key)
		if _, err := transport.LoadIdentity(root, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	env, err := os.ReadFile(filepath.Join(dir, "local.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"CAX_OPERATOR_TOKEN_C=", "CAX_OPERATOR_TOKEN_D=", "CAX_AGENCY_C_PUBLIC_URL=", "CAX_AGENCY_D_PUBLIC_URL="} {
		if !bytes.Contains(env, []byte(name)) {
			t.Fatalf("missing %s", name)
		}
	}
	agencies := map[string]Agency{}
	for _, a := range m.Agencies {
		agencies[a.ServiceID] = a
	}
	for _, change := range []func(*contracts.Catalog){
		func(c *contracts.Catalog) { c.Bundles[1].ServiceIds = []string{"fafsa", "unknown"} },
		func(c *contracts.Catalog) { c.Bundles[1].ServiceIds = []string{"fafsa", "fafsa"} },
		func(c *contracts.Catalog) { c.Bundles[1].Id = c.Bundles[0].Id },
	} {
		candidate := m.Catalog
		candidate.Bundles = append([]contracts.Bundle(nil), m.Catalog.Bundles...)
		change(&candidate)
		if validateCatalog(candidate, agencies, "local") {
			t.Fatal("invalid student bundle admitted")
		}
	}
}
