package logingov

import (
	"encoding/json"
	"os"
	"testing"
)

// Public discovery metadata captured from the actual Login.gov sandbox. Issuer
// equality includes the trailing slash; token validation must not skip it.
func TestSandboxIssuerMatchesPublishedDiscovery(t *testing.T) {
	data, err := os.ReadFile("testdata/sandbox-discovery.json")
	if err != nil {
		t.Fatal(err)
	}
	var discovery struct {
		Issuer string `json:"issuer"`
	}
	if err = json.Unmarshal(data, &discovery); err != nil {
		t.Fatal(err)
	}
	cfg := validConfig()
	cfg.Issuer = discovery.Issuer
	if err = Validate(cfg); err != nil {
		t.Fatal("actual sandbox issuer rejected", err)
	}
	if SandboxIssuer != discovery.Issuer {
		t.Fatal("configured issuer does not match public discovery")
	}
}
