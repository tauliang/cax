package deployment

import (
	"encoding/json"
	"fmt"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFiveBundleSignedCatalog(t *testing.T) {
	dir := t.TempDir()
	root, path := filepath.Join(dir, "keys"), filepath.Join(dir, "manifest.jws")
	m, err := SetupLocal(root, path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"retirement-demo": {"retirement", "health"}, "college-student-demo": {"fafsa", "irs-tax"}, "veteran-demo": {"health", "irs-tax"}, "parent-caregiver-demo": {"health", "irs-tax"}, "job-transition-demo": {"health", "irs-tax", "retirement"}}
	if m.Version != "4.0.0" || len(m.Catalog.Bundles) != len(want) {
		t.Fatalf("fresh catalog version %s bundles %d", m.Version, len(m.Catalog.Bundles))
	}
	for _, b := range m.Catalog.Bundles {
		ids, ok := want[b.Id]
		if !ok || len(ids) != len(b.ServiceIds) {
			t.Fatalf("unexpected bundle %+v", b)
		}
		for i := range ids {
			if ids[i] != b.ServiceIds[i] {
				t.Fatalf("unexpected services %+v", b)
			}
		}
	}
	if len(m.FederationCapabilities) != 4 || m.FederationCapabilities[0] != "v1" || m.FederationCapabilities[1] != "v2" || m.FederationCapabilities[2] != "information_response_v1" {
		t.Fatal("missing baseline federation capability")
	}
	loaded, err := Load(path, filepath.Join(root, "public/config-signing.jwk"), "local", time.Now())
	if err != nil || len(loaded.Catalog.Bundles) != 5 {
		t.Fatalf("signed catalog: %v", err)
	}
}

func TestV4MetadataRejectsInvalidRequirements(t *testing.T) {
	dir := t.TempDir()
	m, err := SetupLocal(filepath.Join(dir, "keys"), filepath.Join(dir, "manifest.jws"))
	if err != nil {
		t.Fatal(err)
	}
	clone := func() contracts.Catalog {
		data, err := json.Marshal(m.Catalog)
		if err != nil {
			t.Fatal(err)
		}
		var c contracts.Catalog
		if err := json.Unmarshal(data, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	tests := map[string]func(*contracts.Catalog){
		"missing purpose": func(c *contracts.Catalog) { c.Services[0].Purpose = nil },
		"unknown prerequisite": func(c *contracts.Catalog) {
			(*c.Services[0].ActionRequirements)[0].Prerequisites = []contracts.ActionRequirementPrerequisites{"unknown"}
		},
		"cycle": func(c *contracts.Catalog) {
			r := *c.Services[0].ActionRequirements
			r[0].Prerequisites = []contracts.ActionRequirementPrerequisites{contracts.ActionRequirementPrerequisites(r[1].Action)}
			r[1].Prerequisites = []contracts.ActionRequirementPrerequisites{contracts.ActionRequirementPrerequisites(r[0].Action)}
		},
		"duplicate action":   func(c *contracts.Catalog) { r := *c.Services[0].ActionRequirements; r[1].Action = r[0].Action },
		"invalid capability": func(c *contracts.Catalog) { (*c.Services[0].Capabilities)[0] = "unknown" },
		"missing launch capability": func(c *contracts.Catalog) {
			caps := []contracts.ServiceCapabilities{"status", "request"}
			c.Services[0].Capabilities = &caps
		},
		"missing request capability": func(c *contracts.Catalog) {
			caps := []contracts.ServiceCapabilities{"status", "launch"}
			c.Services[0].Capabilities = &caps
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			c := clone()
			change(&c)
			if validateMetadata(c) {
				t.Fatal("invalid metadata accepted")
			}
		})
	}
}

func TestV4InvalidSignedConfigurationPublishesNothing(t *testing.T) {
	f := validFixture(t)
	dir := t.TempDir()
	m, err := SetupLocal(filepath.Join(dir, "keys"), filepath.Join(dir, "manifest.jws"))
	if err != nil {
		t.Fatal(err)
	}
	f.manifest = m
	cases := map[string]func(*Manifest){
		"contradictory assurance": func(m *Manifest) { m.Agencies[0].MinIAL = 1 },
		"unknown verification capability": func(m *Manifest) {
			m.Agencies[0].ActionRequirements = []federation.ActionRequirement{{Version: "1.0.0", Action: "launch", AcceptedCSPs: []string{"idme"}, AAL: 2, VerificationCapability: "magic"}}
		},
		"unknown CSP": func(m *Manifest) {
			m.Agencies[0].ActionRequirements = []federation.ActionRequirement{{Version: "1.0.0", Action: "launch", AcceptedCSPs: []string{"unknown"}, VerificationCapability: "none"}}
		},
		"oversized bundle": func(m *Manifest) { m.Catalog.Bundles[0].Name = strings.Repeat("x", 121) },
		"missing owner":    func(m *Manifest) { m.Catalog.Services[0].Agency = "" },
		"duplicate bundle": func(m *Manifest) { m.Catalog.Bundles[1].Id = m.Catalog.Bundles[0].Id },
		"unknown service":  func(m *Manifest) { m.Catalog.Bundles[0].ServiceIds[0] = "unknown" },
		"unsafe support":   func(m *Manifest) { m.Catalog.Services[0].SupportUrl = "https://evil.example/" },
		"expired":          func(m *Manifest) { m.ExpiresAt = f.now },
		"cycle": func(m *Manifest) {
			r := *m.Catalog.Services[0].ActionRequirements
			r[0].Prerequisites = []contracts.ActionRequirementPrerequisites{contracts.ActionRequirementPrerequisites(r[1].Action)}
			r[1].Prerequisites = []contracts.ActionRequirementPrerequisites{contracts.ActionRequirementPrerequisites(r[0].Action)}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f.write(t, change, "cax-config+jws")
			got, err := Load(f.manifestPath, f.signerPath, "local", f.now)
			if err == nil || len(got.Catalog.Bundles) != 0 {
				t.Fatal("invalid config published")
			}
		})
	}
	f.write(t, nil, "cax-config+jws")
	token, err := os.ReadFile(f.manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	token[len(token)/2] ^= 1
	if err = os.WriteFile(f.manifestPath, token, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(f.manifestPath, f.signerPath, "local", f.now)
	if err == nil || len(got.Catalog.Bundles) != 0 {
		t.Fatal("tampered config published")
	}
}

func TestLegacyV3TwoBundleSignedCatalogStillLoads(t *testing.T) {
	f := validFixture(t)
	f.write(t, func(m *Manifest) {
		m.Version = "3.0.0"
		for i := range m.Agencies {
			m.Agencies[i].ReviewerURL = fmt.Sprintf("http://review-%s.localhost:%d", m.Agencies[i].ID, 8100+i)
		}
		m.Catalog.Bundles = append(m.Catalog.Bundles, contracts.Bundle{Id: "college-student-demo", Version: "1.0.0", Name: "College", Description: "Legacy recommendations", ServiceIds: []string{"health"}})
	}, "cax-config+jws")
	got, err := Load(f.manifestPath, f.signerPath, "local", f.now)
	if err != nil || len(got.Catalog.Bundles) != 2 {
		t.Fatalf("legacy v3 catalog: %v", err)
	}
}

func TestInformationCapabilityRequiresV2AndSignedAction(t *testing.T) {
	dir := t.TempDir()
	m, err := SetupLocal(filepath.Join(dir, "keys"), filepath.Join(dir, "manifest.jws"))
	if err != nil {
		t.Fatal(err)
	}
	agencies := map[string]Agency{}
	for _, a := range m.Agencies {
		a.ActionRequirements = a.ActionRequirements[:len(a.ActionRequirements)-1]
		agencies[a.ServiceID] = a
	}
	for i := range m.Catalog.Services {
		service := &m.Catalog.Services[i]
		service.AllowedActions = service.AllowedActions[:len(service.AllowedActions)-1]
	}
	if !validInformationFeature([]string{"v1", "v2"}, m.Catalog, agencies) {
		t.Fatal("prior v2 profile should remain valid")
	}
	if validInformationFeature([]string{"v1", "information_response_v1"}, m.Catalog, agencies) {
		t.Fatal("capability without v2")
	}
	if validInformationFeature([]string{"v1", "v2", "information_response_v1"}, m.Catalog, agencies) {
		t.Fatal("capability without signed action")
	}
	for i := range m.Catalog.Services {
		service := &m.Catalog.Services[i]
		service.AllowedActions = append(service.AllowedActions, "information_handoff")
		a := agencies[service.Id]
		a.ActionRequirements = append(a.ActionRequirements, federation.ActionRequirement{Version: "1.0.0", Action: "information_handoff", AcceptedCSPs: []string{m.CSPID}, VerificationCapability: "none"})
		agencies[service.Id] = a
	}
	if !validInformationFeature([]string{"v1", "v2", "information_response_v1"}, m.Catalog, agencies) {
		t.Fatal("implemented signed capability rejected")
	}
	if validInformationFeature([]string{"v1", "v2"}, m.Catalog, agencies) {
		t.Fatal("unadvertised action accepted")
	}
}

func TestLegacyManifestCannotClaimUnnegotiatedInformationAction(t *testing.T) {
	f := validFixture(t)
	f.write(t, func(m *Manifest) {
		m.Version = "3.0.0"
		for i := range m.Agencies {
			m.Agencies[i].ReviewerURL = fmt.Sprintf("http://review-%s.localhost:%d", m.Agencies[i].ID, 8100+i)
		}
		m.Catalog.Services[0].AllowedActions = append(m.Catalog.Services[0].AllowedActions, "information_handoff")
	}, "cax-config+jws")
	if _, err := Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
		t.Fatal("unnegotiated information action accepted on v3")
	}
}

func TestPreviouslySignedV4V2ProfileStillLoads(t *testing.T) {
	dir := t.TempDir()
	root, path := filepath.Join(dir, "keys"), filepath.Join(dir, "manifest.jws")
	m, err := SetupLocal(root, path)
	if err != nil {
		t.Fatal(err)
	}
	m.FederationCapabilities = []string{"v1", "v2"}
	for i := range m.Catalog.Services {
		service := &m.Catalog.Services[i]
		service.AllowedActions = service.AllowedActions[:len(service.AllowedActions)-1]
		reqs := *service.ActionRequirements
		reqs = reqs[:len(reqs)-1]
		service.ActionRequirements = &reqs
		m.Agencies[i].ActionRequirements = m.Agencies[i].ActionRequirements[:len(m.Agencies[i].ActionRequirements)-1]
	}
	keys, err := trust.LoadKeys(filepath.Join(root, "authority", "signing"))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := trust.Sign(m, keys.Signing, "cax-config+jws")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(signed), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path, filepath.Join(root, "public/config-signing.jwk"), "local", time.Now())
	if err != nil || len(got.FederationCapabilities) != 2 {
		t.Fatalf("prior signed v4: %v", err)
	}
}
