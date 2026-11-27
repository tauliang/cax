package deployment

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/trust"
)

const localProjectType = "cax-local-project-v1+jws"

// LocalResource is an ownership claim, not permission to discover or adopt a
// similarly named resource. Destructive tools must also match its live identity.
type LocalResource struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Service string `json:"service,omitempty"`
}

// LocalProject is purpose-separated from routing metadata and contains no
// subjects, tokens, database credentials or authentication evidence.
type LocalProject struct {
	Version        string            `json:"version"`
	Kind           string            `json:"kind"`
	Root           string            `json:"root"`
	Project        string            `json:"project"`
	Profile        string            `json:"profile"`
	RunID          string            `json:"run_id"`
	ConfigSHA256   string            `json:"config_sha256"`
	Controls       []string          `json:"controls"`
	OperatorHashes map[string]string `json:"operator_hashes"`
	Resources      []LocalResource   `json:"resources"`
}

var projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,62}$`)
var hashValue = regexp.MustCompile(`^[a-f0-9]{64}$`)

func privateProjectRoot(root string) bool {
	absolute, err := filepath.Abs(root)
	if err != nil || absolute != root || filepath.Clean(root) != root {
		return false
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil || resolved != root {
		return false
	}
	info, err := os.Lstat(root)
	return err == nil && info.IsDir() && info.Mode().Perm() == 0700
}

// LocalProviderProfile classifies already verified local routing metadata.
func LocalProviderProfile(m Manifest) string {
	if m.Mode != "local" {
		return ""
	}
	if m.CSPID == "logingov" && m.Upstream != nil && m.Upstream.Issuer == logingov.SandboxIssuer {
		return "logingov-real"
	}
	if m.CSPID == "synthetic" && m.SyntheticProfile == "synthetic-validated-v1" {
		return "fixture"
	}
	if m.CSPID == "idme" && strings.HasPrefix(m.IDMEIssuer, "http://127.0.0.1:") {
		return "fixture"
	}
	if m.CSPID == "logingov" && m.Upstream != nil && strings.HasPrefix(m.Upstream.Issuer, "http://127.0.0.1:") {
		return "fixture"
	}
	return ""
}
func controlsFor(profile string) []string {
	controls := []string{"agency-decisions", "agency-events"}
	if profile == "fixture" {
		controls = append(controls, "business-clock", "fixture-accounts", "fixture-assurance", "agency-failure")
	}
	return controls
}
func (p LocalProject) valid() bool {
	if p.Version != "1.0.0" || p.Kind != "local-synthetic-project" || !filepath.IsAbs(p.Root) || filepath.Clean(p.Root) != p.Root || !projectName.MatchString(p.Project) || !hashValue.MatchString(p.RunID) || !hashValue.MatchString(p.ConfigSHA256) || (p.Profile != "fixture" && p.Profile != "logingov-real") || !slices.Equal(p.Controls, controlsFor(p.Profile)) || len(p.OperatorHashes) < 1 || len(p.OperatorHashes) > 4 || p.Resources == nil || len(p.Resources) > 32 {
		return false
	}
	for agency, hash := range p.OperatorHashes {
		if !slices.Contains([]string{"agency-a", "agency-b", "agency-c", "agency-d"}, agency) || !hashValue.MatchString(hash) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, r := range p.Resources {
		if !slices.Contains([]string{"container", "network", "volume", "image"}, r.Kind) || !identifier(r.ID) || !(identifier(r.Name) || r.Kind == "image" && regexp.MustCompile(`^[a-z0-9][a-z0-9_-]+:local$`).MatchString(r.Name)) || seen[r.Kind+":"+r.ID] {
			return false
		}
		if r.Kind != "volume" && !hashValue.MatchString(r.ID) {
			return false
		}
		if r.Kind == "image" && !slices.Contains([]string{p.Project + "-cax:local", p.Project + "-fixture:local", p.Project + "-gateway:local", p.Project + "-agency:local", p.Project + "-operator:local"}, r.Name) {
			return false
		}
		if r.Kind == "container" && !slices.Contains([]string{"cax", "gateway", "fixture", "postgres", "agency-a", "agency-b", "agency-c", "agency-d", "operator"}, r.Service) {
			return false
		}
		if r.Kind != "container" && r.Service != "" {
			return false
		}
		seen[r.Kind+":"+r.ID] = true
	}
	return true
}
func (p LocalProject) Authorize(agency, token string) bool {
	if len(token) < 32 || len(token) > 256 {
		return false
	}
	hash := sha256.Sum256([]byte(token))
	expected, ok := p.OperatorHashes[agency]
	return ok && subtle.ConstantTimeCompare([]byte(hex.EncodeToString(hash[:])), []byte(expected)) == 1
}
func (p LocalProject) Allows(control string) bool {
	return p.valid() && slices.Contains(p.Controls, control)
}

func CreateLocalProject(root, project, config, keys string, tokens map[string]string, real bool) (LocalProject, error) {
	if !privateProjectRoot(root) || !projectName.MatchString(project) {
		return LocalProject{}, ErrInvalid
	}
	m, err := Load(config, filepath.Join(keys, "public/config-signing.jwk"), "local", time.Now())
	if err != nil {
		return LocalProject{}, ErrInvalid
	}
	profile := LocalProviderProfile(m)
	if profile == "" || real != (profile == "logingov-real") {
		return LocalProject{}, ErrInvalid
	}
	raw, err := readBounded(config, 65536, false)
	if err != nil {
		return LocalProject{}, ErrInvalid
	}
	digest := sha256.Sum256(raw)
	run := make([]byte, 32)
	if _, err = rand.Read(run); err != nil {
		return LocalProject{}, err
	}
	p := LocalProject{Version: "1.0.0", Kind: "local-synthetic-project", Root: root, Project: project, Profile: profile, RunID: hex.EncodeToString(run), ConfigSHA256: hex.EncodeToString(digest[:]), Controls: controlsFor(profile), OperatorHashes: map[string]string{}, Resources: []LocalResource{}}
	for agency, token := range tokens {
		if len(token) < 32 || len(token) > 256 {
			return LocalProject{}, ErrInvalid
		}
		sum := sha256.Sum256([]byte(token))
		p.OperatorHashes[agency] = hex.EncodeToString(sum[:])
	}
	if err = writeLocalProject(p, keys, false); err != nil {
		return LocalProject{}, err
	}
	return p, nil
}

func writeLocalProject(p LocalProject, keys string, replace bool) error {
	if !p.valid() || !privateProjectRoot(p.Root) {
		return ErrInvalid
	}
	authority, err := trust.LoadKeys(filepath.Join(keys, "authority/signing"))
	if err != nil {
		return ErrInvalid
	}
	signed, err := trust.Sign(p, authority.Signing, localProjectType)
	if err != nil {
		return ErrInvalid
	}
	path := filepath.Join(p.Root, "local-project.jws")
	if replace {
		// The caller has already authenticated the old marker. An exclusive temporary
		// file and atomic rename avoid a partial signed manifest on interruption.
		path = filepath.Join(p.Root, "local-project.next")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrInvalid
	}
	_, writeErr := io.WriteString(f, signed)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		return ErrInvalid
	}
	if replace {
		return os.Rename(path, filepath.Join(p.Root, "local-project.jws"))
	}
	return nil
}

// SealLocalResources can only update a previously signed project's inventory;
// it cannot adopt another project's root, provider, controls or credentials.
func SealLocalResources(root, config, keys, agency, token string, resources []LocalResource) error {
	p, err := LoadLocalProject(filepath.Join(root, "local-project.jws"), config, filepath.Join(keys, "public/config-signing.jwk"))
	if err != nil || p.Root != root || !p.Authorize(agency, token) {
		return ErrInvalid
	}
	p.Resources = resources
	return writeLocalProject(p, keys, true)
}

func LoadLocalProject(marker, config, signerPath string) (LocalProject, error) {
	token, err := readBounded(marker, 65536, true)
	if err != nil {
		return LocalProject{}, ErrInvalid
	}
	signerJSON, err := readBounded(signerPath, 8192, false)
	if err != nil {
		return LocalProject{}, ErrInvalid
	}
	var signer jose.JSONWebKey
	if json.Unmarshal(signerJSON, &signer) != nil || !signingKey(signer) {
		return LocalProject{}, ErrInvalid
	}
	var raw json.RawMessage
	if trust.Verify(string(token), signer.Key.(*ecdsa.PublicKey), localProjectType, &raw) != nil {
		return LocalProject{}, ErrInvalid
	}
	var p LocalProject
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || !p.valid() {
		return LocalProject{}, ErrInvalid
	}
	configBytes, err := readBounded(config, 65536, false)
	if err != nil {
		return LocalProject{}, ErrInvalid
	}
	hash := sha256.Sum256(configBytes)
	if p.ConfigSHA256 != hex.EncodeToString(hash[:]) {
		return LocalProject{}, ErrInvalid
	}
	// Marker lifetime is independent of routing expiry so stopped projects can be
	// inspected/removed after expiry; runtime callers still load current metadata.
	var configRaw json.RawMessage
	if trust.Verify(string(configBytes), signer.Key.(*ecdsa.PublicKey), "cax-config+jws", &configRaw) != nil {
		return LocalProject{}, ErrInvalid
	}
	var m Manifest
	d = json.NewDecoder(bytes.NewReader(configRaw))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF || LocalProviderProfile(m) != p.Profile {
		return LocalProject{}, ErrInvalid
	}
	return p, nil
}
