// Package conformance is an executable, wire-level kit for disposable synthetic adapters.
package conformance

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/go-jose/go-jose/v4"
)

var Required = []string{"status-v2", "requests-v2", "authorize-v2", "browser-launch-v1", "lifecycle-events-v1", "synthetic-control-v1"}
var Profiles = []string{"reference", "retirement", "health", "fafsa", "irs-tax", "logingov-fixture", "idme-fixture"}

type Config struct {
	Version       string          `json:"version"`
	Profile       string          `json:"profile"`
	Provider      string          `json:"provider"`
	Agency        string          `json:"agency"`
	Service       string          `json:"service"`
	Endpoint      string          `json:"endpoint"`
	ControlURL    string          `json:"control_url"`
	PKI           string          `json:"pki"`
	GatewayKeys   string          `json:"gateway_keys"`
	Signing       jose.JSONWebKey `json:"signing"`
	Encryption    jose.JSONWebKey `json:"encryption"`
	OperatorToken string          `json:"operator_token"`
	RunID         string          `json:"run_id"`
	Required      []string        `json:"required"`
	Optional      []string        `json:"optional"`
}
type Metadata struct {
	Version      string    `json:"version"`
	Agency       string    `json:"agency"`
	Service      string    `json:"service"`
	Endpoint     string    `json:"endpoint"`
	Versions     []string  `json:"federation_capabilities"`
	Capabilities []string  `json:"capabilities"`
	ExpiresAt    time.Time `json:"expires_at"`
}
type Case struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	Required bool   `json:"required"`
	Detail   string `json:"detail,omitempty"`
}
type Report struct {
	Version   string    `json:"version"`
	Profile   string    `json:"profile"`
	Provider  string    `json:"provider"`
	StartedAt time.Time `json:"started_at"`
	Passed    bool      `json:"passed"`
	Cases     []Case    `json:"cases"`
}

func localEndpoint(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback() && u.Port() != ""
}
func strict(data []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func ReadConfig(r io.Reader) (Config, error) {
	var c Config
	b, e := io.ReadAll(io.LimitReader(r, 131073))
	if e != nil {
		return c, e
	}
	if len(b) > 131072 || strict(b, &c) != nil || c.Version != "1.0.0" || !localEndpoint(c.Endpoint) || !localEndpoint(c.ControlURL) || !slices.Contains(Profiles, c.Profile) || !slices.Contains([]string{"synthetic", "logingov", "idme"}, c.Provider) || c.Agency != profileAgency(c.Profile) || c.Service == "" || len(c.RunID) < 16 || len(c.OperatorToken) < 32 || c.PKI == "" || c.GatewayKeys == "" || !c.Signing.Valid() || !c.Signing.IsPublic() || !c.Encryption.Valid() || !c.Encryption.IsPublic() {
		return c, errors.New("invalid synthetic conformance configuration")
	}
	return c, nil
}
func Negotiate(versions, advertised, required, optional []string) Report {
	r := Report{Version: "1.0.0", Passed: true, Cases: []Case{}}
	for _, group := range []struct {
		caps     []string
		required bool
	}{{required, true}, {optional, false}} {
		for _, cap := range group.caps {
			c := Case{Name: "capability/" + cap, Required: group.required, Status: "pass"}
			if !slices.Contains(Required, cap) {
				c.Name = "capability/unknown-optional"
				if group.required {
					c.Name = "capability/unknown-required"
				}
			}
			if !slices.Contains(Required, cap) || !slices.Contains(advertised, cap) || (!slices.Contains(versions, "v2") || !slices.Contains(versions, "v1")) {
				c.Status = "unsupported"
				c.Detail = "capability/version unavailable"
				if c.Required {
					r.Passed = false
				}
			}
			r.Cases = append(r.Cases, c)
		}
	}
	for _, cap := range advertised {
		if !slices.Contains(Required, cap) && !slices.Contains(required, cap) && !slices.Contains(optional, cap) {
			r.Cases = append(r.Cases, Case{Name: "capability/unknown-advertised", Status: "unsupported", Required: false, Detail: "unknown advertised extension"})
		}
	}
	if len(required) == 0 {
		r.Passed = false
		r.Cases = append(r.Cases, Case{Name: "capability/required-matrix", Status: "unsupported", Required: true, Detail: "required matrix cannot be empty"})
	}
	return r
}

// LoadConfig refuses symlinks and public/private-material configuration files.
func LoadConfig(path string) (Config, error) {
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return Config{}, errors.New("private config unavailable")
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 131072 {
		return Config{}, errors.New("private regular config required")
	}
	return ReadConfig(f)
}

func profileAgency(profile string) string {
	switch profile {
	case "health":
		return "agency-b"
	case "fafsa":
		return "agency-c"
	case "irs-tax":
		return "agency-d"
	default:
		return "agency-a"
	}
}
