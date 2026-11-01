package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigRejectsUnsafeOrAmbiguousInputs(t *testing.T) {
	for _, raw := range []string{`{}`, `{"version":"1","extra":true}`, `{} {}`, strings.Repeat("x", 131073)} {
		if _, err := ReadConfig(strings.NewReader(raw)); err == nil {
			t.Errorf("accepted invalid config")
		}
	}
}
func TestRequiredCapabilityCannotProduceEmptyPass(t *testing.T) {
	r := Negotiate([]string{"v1"}, nil, []string{"status-v2", "future-required"}, []string{"future-optional"})
	if r.Passed || len(r.Cases) != 3 {
		t.Fatalf("missing requirements falsely passed: %+v", r)
	}
	for _, c := range r.Cases {
		if c.Status != "unsupported" {
			t.Fatalf("not explicit: %+v", c)
		}
	}
	r = Negotiate([]string{"v1", "v2"}, []string{"status-v2"}, []string{"status-v2"}, []string{"future-optional"})
	if !r.Passed || r.Cases[1].Status != "unsupported" {
		t.Fatalf("optional negotiation: %+v", r)
	}
}

func TestConfigFileMustBePrivateRegularAndNotSymlink(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.json")
	if err := os.WriteFile(file, []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(file); err == nil {
		t.Fatal("public config accepted")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(link); err == nil {
		t.Fatal("symlink config accepted")
	}
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("directory config accepted")
	}
}

func TestUnknownAdvertisementIsExplicitlyUnsupported(t *testing.T) {
	r := Negotiate([]string{"v1", "v2"}, []string{"status-v2", "future-advertised"}, []string{"status-v2"}, nil)
	if len(r.Cases) != 2 || r.Cases[1].Status != "unsupported" || r.Cases[1].Required {
		t.Fatal("unknown advertised extension silently ignored")
	}
}

func TestUnsupportedReportDoesNotReflectUntrustedCapabilityText(t *testing.T) {
	r := Negotiate([]string{"v2"}, []string{"status-v2", "private-subject"}, []string{"status-v2"}, nil)
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "private-subject") {
		t.Fatal("unsupported report reflected arbitrary metadata")
	}
}

func TestV2DoesNotImplicitlyAdvertiseRequiredV1Operations(t *testing.T) {
	r := Negotiate([]string{"v2"}, Required, Required, nil)
	if r.Passed {
		t.Fatal("unadvertised v1 create/launch endpoints implicitly trusted")
	}
}
