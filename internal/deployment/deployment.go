// Package deployment loads signed, versioned routing metadata from an external
// trust anchor and provisions explicit local fixture deployments.
package deployment

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/trust"
)

type Upstream struct {
	ClientCertificate string `json:"client_certificate,omitempty"`
	Issuer            string `json:"issuer"`
	ClientID          string `json:"client_id"`
	RedirectURI       string `json:"redirect_uri"`
	Scope             string `json:"scope"`
	ACRValues         string `json:"acr_values"`
}

type Manifest struct {
	CAXInternalURL         string            `json:"cax_internal_url,omitempty"`
	SyntheticProfile       string            `json:"synthetic_profile,omitempty"`
	SyntheticIssuer        string            `json:"synthetic_issuer,omitempty"`
	FederationCapabilities []string          `json:"federation_capabilities,omitempty"`
	Upstream               *Upstream         `json:"upstream,omitempty"`
	Version                string            `json:"version"`
	Mode                   string            `json:"mode"`
	ExpiresAt              time.Time         `json:"expires_at"`
	CSPID                  string            `json:"csp_id"`
	IDMEIssuer             string            `json:"idme_issuer,omitempty"`
	GatewayIssuer          string            `json:"gateway_issuer"`
	PortalURL              string            `json:"portal_url"`
	GatewayPublicURL       string            `json:"gateway_public_url"`
	GatewayInternalURL     string            `json:"gateway_internal_url"`
	CAXSigning             jose.JSONWebKey   `json:"cax_signing"`
	GatewaySigning         jose.JSONWebKey   `json:"gateway_signing"`
	Agencies               []Agency          `json:"agencies"`
	Catalog                contracts.Catalog `json:"catalog"`
}
type Agency struct {
	ID                 string                         `json:"id"`
	ServiceID          string                         `json:"service_id"`
	PublicURL          string                         `json:"public_url"`
	ReviewerURL        string                         `json:"reviewer_url,omitempty"`
	InternalURL        string                         `json:"internal_url"`
	Signing            jose.JSONWebKey                `json:"signing"`
	Encryption         jose.JSONWebKey                `json:"encryption"`
	ActionRequirements []federation.ActionRequirement `json:"action_requirements,omitempty"`
	MinIAL             int                            `json:"min_ial"`
	MinAAL             int                            `json:"min_aal"`
	MinFAL             int                            `json:"min_fal"`
}

var ErrInvalid = errors.New("deployment: invalid configuration")

const maxManifestBytes = 65536

// Load verifies the externally pinned config signing key before decoding any
// routing metadata. It performs no network calls and returns only public keys.
func Load(manifestPath, publicSignerPath, mode string, now time.Time) (Manifest, error) {
	signerJSON, err := readBounded(publicSignerPath, 8192, false)
	if err != nil {
		return Manifest{}, ErrInvalid
	}
	var signer jose.JSONWebKey
	if err = json.Unmarshal(signerJSON, &signer); err != nil || !signingKey(signer) {
		return Manifest{}, ErrInvalid
	}
	token, err := readBounded(manifestPath, maxManifestBytes, false)
	if err != nil {
		return Manifest{}, ErrInvalid
	}
	var raw json.RawMessage
	if err = trust.Verify(string(token), signer.Key.(*ecdsa.PublicKey), "cax-config+jws", &raw); err != nil {
		return Manifest{}, ErrInvalid
	}
	var m Manifest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&m); err != nil {
		return Manifest{}, ErrInvalid
	}
	var extra any
	if err = d.Decode(&extra); err != io.EOF {
		return Manifest{}, ErrInvalid
	}
	if !validate(m, signer, mode, now) {
		return Manifest{}, ErrInvalid
	}
	return m, nil
}

func readBounded(path string, limit int64, private bool) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit || (private && info.Mode().Perm()&0077 != 0) {
		return nil, ErrInvalid
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, ErrInvalid
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || (private && info.Mode().Perm()&0077 != 0) {
		return nil, ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, ErrInvalid
	}
	return b, nil
}

func identifier(v string) bool {
	if len(v) < 1 || len(v) > 128 {
		return false
	}
	for _, r := range v {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}
func bareKey(k jose.JSONWebKey) bool {
	return k.Valid() && k.IsPublic() && identifier(k.KeyID) && k.CertificatesURL == nil && len(k.Certificates) == 0 && len(k.CertificateThumbprintSHA1) == 0 && len(k.CertificateThumbprintSHA256) == 0
}
func signingKey(k jose.JSONWebKey) bool {
	if !bareKey(k) || k.Use != "sig" || k.Algorithm != "ES256" {
		return false
	}
	ec, ok := k.Key.(*ecdsa.PublicKey)
	return ok && ec.Curve == elliptic.P256() && ec.X != nil && ec.Y != nil && ec.Curve.IsOnCurve(ec.X, ec.Y)
}
func encryptionKey(k jose.JSONWebKey) bool {
	if !bareKey(k) || k.Use != "enc" || k.Algorithm != "RSA-OAEP-256" {
		return false
	}
	rsaKey, ok := k.Key.(*rsa.PublicKey)
	return ok && rsaKey.N != nil && rsaKey.N.BitLen() >= 2048 && rsaKey.N.BitLen() <= 8192 && rsaKey.E >= 65537 && rsaKey.E%2 == 1
}
func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || (ip != nil && ip.IsLoopback())
}
func parsedURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == "" && u.ForceQuery == false
}
func origin(raw, mode string, internal bool) (string, bool) {
	u, ok := parsedURL(raw)
	if !ok || (u.Path != "" && u.Path != "/") {
		return "", false
	}
	if u.Scheme != "https" && (internal || mode != "local" || u.Scheme != "http" || !loopback(u.Hostname())) {
		return "", false
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return "", false
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), strconv.Itoa(number)), true
}

func validate(m Manifest, signer jose.JSONWebKey, mode string, now time.Time) bool {
	if (mode != "local" && mode != "staging") || m.Mode != mode || (m.Version != "1.0.0" && m.Version != "2.0.0" && m.Version != "3.0.0" && m.Version != "4.0.0" && m.Version != "5.0.0") || now.IsZero() || !m.ExpiresAt.After(now) || (mode == "local" && m.ExpiresAt.After(now.Add(24*time.Hour))) || (m.CSPID != "idme" && m.CSPID != "logingov" && m.CSPID != "synthetic") || m.GatewayIssuer != federation.GatewayIssuer || (len(m.Agencies) < 2 || len(m.Agencies) > 4) {
		return false
	}
	if m.CSPID != "synthetic" && (m.SyntheticProfile != "" || m.SyntheticIssuer != "") {
		return false
	}
	if m.CSPID == "synthetic" {
		if m.Version != "5.0.0" || m.IDMEIssuer != "" || m.Upstream != nil || !config.ValidSynthetic(mode, m.SyntheticIssuer, m.SyntheticProfile, true) {
			return false
		}
	} else if m.CSPID == "logingov" {
		if (m.Version != "2.0.0" && m.Version != "3.0.0" && m.Version != "4.0.0" && m.Version != "5.0.0") || m.IDMEIssuer != "" || m.Upstream == nil {
			return false
		}
		u := m.Upstream
		if u.Issuer == logingov.SandboxIssuer && strings.TrimSpace(u.ClientCertificate) == "" {
			return false
		}
		if u.RedirectURI != m.GatewayPublicURL+"/auth/logingov/callback" || logingov.Validate(logingov.Config{Mode: mode, Issuer: u.Issuer, ClientID: u.ClientID, RedirectURI: u.RedirectURI, Scope: u.Scope, ACRValues: u.ACRValues, AllowFixture: mode == "local" && u.Issuer != logingov.SandboxIssuer}) != nil {
			return false
		}
	} else if (m.Version != "1.0.0" && m.Version != "3.0.0" && m.Version != "4.0.0" && m.Version != "5.0.0") || m.Upstream != nil {
		return false
	} else if m.IDMEIssuer != "https://api.idmelabs.com/oidc" {
		u, ok := parsedURL(m.IDMEIssuer)
		if mode != "local" || !ok || (u.Scheme != "http" && u.Scheme != "https") || !loopback(u.Hostname()) {
			return false
		}
	}
	endpoints := map[string]bool{}
	publicHosts := map[string]bool{}
	checkOrigin := func(raw string, internal bool) bool {
		canonical, ok := origin(raw, mode, internal)
		if !ok || endpoints[canonical] {
			return false
		}
		endpoints[canonical] = true
		if !internal {
			u, _ := url.Parse(raw)
			// Check original bytes: Unicode lowercasing can erase evidence of
			// an IDNA alias before conventional ASCII label validation.
			for _, ch := range u.Hostname() {
				if ch > 127 {
					return false
				}
			}
			host := strings.ToLower(u.Hostname())
			if ip := net.ParseIP(host); ip != nil {
				host = ip.String()
			} else if !canonicalDNSHost(host) {
				return false
			}
			if publicHosts[host] {
				return false
			}
			publicHosts[host] = true
		}
		return true
	}
	if !checkOrigin(m.PortalURL, false) || !checkOrigin(m.GatewayPublicURL, false) || !checkOrigin(m.GatewayInternalURL, true) {
		return false
	}
	events := len(m.FederationCapabilities) == 6 && m.FederationCapabilities[5] == "lifecycle_events_v1"
	if events {
		if m.Version != "5.0.0" || !checkOrigin(m.CAXInternalURL, true) {
			return false
		}
		u, _ := url.Parse(m.CAXInternalURL)
		if mode == "local" && !loopback(u.Hostname()) {
			return false
		}
	} else if m.CAXInternalURL != "" {
		return false
	}
	kids := map[string]bool{}
	thumbprints := map[string]bool{}
	checkKey := func(k jose.JSONWebKey, signing bool) bool {
		if signing && !signingKey(k) || !signing && !encryptionKey(k) {
			return false
		}
		thumb, err := k.Thumbprint(crypto.SHA256)
		if err != nil {
			return false
		}
		fingerprint := hex.EncodeToString(thumb)
		if kids[k.KeyID] || thumbprints[fingerprint] {
			return false
		}
		kids[k.KeyID] = true
		thumbprints[fingerprint] = true
		return true
	}
	if !checkKey(signer, true) || !checkKey(m.CAXSigning, true) || !checkKey(m.GatewaySigning, true) {
		return false
	}
	agencies := map[string]Agency{}
	ids := map[string]bool{}
	for _, a := range m.Agencies {
		if !identifier(a.ID) || !identifier(a.ServiceID) || len(a.ID) > 64 || len(a.ServiceID) > 64 || ids[a.ID] || agencies[a.ServiceID].ID != "" || !checkOrigin(a.PublicURL, false) || !checkOrigin(a.InternalURL, true) || !checkKey(a.Signing, true) || !checkKey(a.Encryption, false) {
			return false
		}
		if m.Version == "3.0.0" || m.Version == "4.0.0" || m.Version == "5.0.0" {
			if !checkOrigin(a.ReviewerURL, false) {
				return false
			}
		} else if a.ReviewerURL != "" {
			return false
		}
		for _, level := range []int{a.MinIAL, a.MinAAL, a.MinFAL} {
			if level < 0 || level > 3 {
				return false
			}
		}
		ids[a.ID] = true
		agencies[a.ServiceID] = a
	}
	return validVerificationFeature(m) && validateCatalog(m.Catalog, agencies, mode) && (((m.Version != "4.0.0" && m.Version != "5.0.0") && legacyNoInformationFeature(m)) || ((m.Version == "4.0.0" || m.Version == "5.0.0") && validFederationCapabilities(m.FederationCapabilities) && validInformationFeature(m.FederationCapabilities, m.Catalog, agencies) && validateMetadata(m.Catalog) && compatibleHints(m.Catalog, agencies) && validateActionPolicies(m.Catalog, agencies, m.CSPID)))
}

// Restrict public names to conventional ASCII DNS labels. Browsers normalize
// Unicode and alternative numeric-IP URL forms differently from net/url; those
// aliases must not let different roles receive the same host-only cookies.
func canonicalDNSHost(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	last := labels[len(labels)-1]
	if len(last) == 0 || last[0] < 'a' || last[0] > 'z' {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

func validateCatalog(c contracts.Catalog, agencies map[string]Agency, mode string) bool {
	if len(c.Services) != len(agencies) || len(c.Services) < 2 || len(c.Services) > 4 || len(c.Bundles) < 1 || len(c.Bundles) > 5 {
		return false
	}
	seen := map[string]bool{}
	for _, s := range c.Services {
		a, ok := agencies[s.Id]
		if !ok || seen[s.Id] || s.Agency != a.ID || !s.Simulation || strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Description) == "" || len(s.AllowedActions) == 0 || len(s.AllowedActions) > 8 {
			return false
		}
		u, ok := parsedURL(s.SupportUrl)
		if !ok {
			return false
		}
		supportOrigin, ok := origin(u.Scheme+"://"+u.Host, mode, false)
		if !ok {
			return false
		}
		agencyOrigin, _ := origin(a.PublicURL, mode, false)
		if supportOrigin != agencyOrigin {
			return false
		}
		actions := map[string]bool{}
		for _, action := range s.AllowedActions {
			switch action {
			case "view_status", "request_access", "cancel_request", "launch", "information_handoff":
			default:
				return false
			}
			if actions[action] {
				return false
			}
			actions[action] = true
		}
		seen[s.Id] = true
	}

	bundleIDs := map[string]bool{}
	for _, bundle := range c.Bundles {
		if (bundle.Id != "retirement-demo" && bundle.Id != "college-student-demo" && bundle.Id != "veteran-demo" && bundle.Id != "parent-caregiver-demo" && bundle.Id != "job-transition-demo") || bundleIDs[bundle.Id] || !identifier(bundle.Version) || strings.TrimSpace(bundle.Name) == "" || strings.TrimSpace(bundle.Description) == "" || len(bundle.ServiceIds) < 1 || len(bundle.ServiceIds) > 4 {
			return false
		}
		bundleIDs[bundle.Id] = true
		bundled := map[string]bool{}
		for _, id := range bundle.ServiceIds {
			if !seen[id] || bundled[id] {
				return false
			}
			bundled[id] = true
		}
	}
	return true
}

// validateMetadata checks signed v4 declarations; these hints do not authorize actions.
func validateMetadata(c contracts.Catalog) bool {
	for _, b := range c.Bundles {
		if len(b.Name) > 120 || len(b.Description) > 512 {
			return false
		}
	}
	for _, s := range c.Services {
		if len(s.Name) > 120 || len(s.Description) > 512 || len(s.SupportUrl) > 2048 {
			return false
		}
		if s.Purpose == nil || strings.TrimSpace(*s.Purpose) == "" || len(*s.Purpose) > 512 || s.AssuranceHint == nil || !s.AssuranceHint.Valid() || s.Capabilities == nil || len(*s.Capabilities) == 0 || len(*s.Capabilities) > 3 || s.ActionRequirements == nil || len(*s.ActionRequirements) != len(s.AllowedActions) {
			return false
		}
		caps := map[contracts.ServiceCapabilities]bool{}
		for _, cap := range *s.Capabilities {
			if !cap.Valid() || caps[cap] {
				return false
			}
			caps[cap] = true
		}
		actions := map[string]bool{}
		for _, action := range s.AllowedActions {
			actions[action] = true
		}
		// Capabilities describe exactly the action families exposed by this service.
		if caps[contracts.ServiceCapabilitiesStatus] != actions["view_status"] ||
			caps[contracts.ServiceCapabilitiesRequest] != (actions["request_access"] || actions["cancel_request"]) ||
			caps[contracts.ServiceCapabilitiesLaunch] != actions["launch"] {
			return false
		}
		graph := map[string][]string{}
		for _, req := range *s.ActionRequirements {
			action := string(req.Action)
			if !actions[action] || graph[action] != nil || !req.AssuranceHint.Valid() || strings.TrimSpace(req.Display) == "" || len(req.Display) > 512 || len(req.Prerequisites) > 4 {
				return false
			}
			graph[action] = []string{}
			seen := map[string]bool{}
			for _, p := range req.Prerequisites {
				id := string(p)
				if !actions[id] || seen[id] {
					return false
				}
				seen[id] = true
				graph[action] = append(graph[action], id)
			}
		}
		visiting, done := map[string]bool{}, map[string]bool{}
		var visit func(string) bool
		visit = func(id string) bool {
			if visiting[id] {
				return false
			}
			if done[id] {
				return true
			}
			visiting[id] = true
			for _, dep := range graph[id] {
				if !visit(dep) {
					return false
				}
			}
			visiting[id] = false
			done[id] = true
			return true
		}
		for id := range graph {
			if !visit(id) {
				return false
			}
		}
	}
	return true
}

// A declared auth-only-compatible policy cannot require proven assurance levels.
func compatibleHints(c contracts.Catalog, agencies map[string]Agency) bool {
	for _, s := range c.Services {
		a := agencies[s.Id]
		if a.MinIAL == 0 && a.MinAAL == 0 && a.MinFAL == 0 {
			continue
		}
		if s.AssuranceHint != nil && *s.AssuranceHint == contracts.ServiceAssuranceHintAuthOnlySufficient {
			return false
		}
		if s.ActionRequirements != nil {
			for _, r := range *s.ActionRequirements {
				if r.AssuranceHint == contracts.ActionRequirementAssuranceHintAuthOnlySufficient {
					return false
				}
			}
		}
	}
	return true
}

// validateActionPolicies preserves old v4 manifests that lack these optional
// contracts; once present they must cover every advertised action exactly.
func validateActionPolicies(c contracts.Catalog, agencies map[string]Agency, csp string) bool {
	for _, s := range c.Services {
		rules := agencies[s.Id].ActionRequirements
		if rules == nil {
			continue
		}
		if len(rules) != len(s.AllowedActions) {
			return false
		}
		actions := map[string]bool{}
		for _, action := range s.AllowedActions {
			actions[action] = true
		}
		seen := map[string]bool{}
		for _, r := range rules {
			if !r.Valid() || !actions[r.Action] || seen[r.Action] {
				return false
			}
			seen[r.Action] = true
			compatible := r.IAL == 0 && r.AAL == 0 && r.FAL == 0 && r.MaxAuthAgeSeconds == 0
			accepted := false
			for _, v := range r.AcceptedCSPs {
				if v == csp {
					accepted = true
				}
			}
			if s.AssuranceHint != nil && *s.AssuranceHint == contracts.ServiceAssuranceHintAuthOnlySufficient && (!compatible || !accepted) {
				return false
			}
			if s.ActionRequirements != nil {
				for _, display := range *s.ActionRequirements {
					if string(display.Action) == r.Action && display.AssuranceHint == contracts.ActionRequirementAssuranceHintAuthOnlySufficient && (!compatible || !accepted) {
						return false
					}
				}
			}
		}
	}
	return true
}

func validFederationCapabilities(c []string) bool {
	if len(c) == 6 && c[5] == "lifecycle_events_v1" {
		c = c[:5]
	}
	if len(c) == 5 && c[4] == "verification_continuation_v1" {
		c = c[:4]
	}
	return len(c) == 1 && c[0] == "v1" || len(c) == 2 && c[0] == "v1" && c[1] == "v2" || (len(c) == 3 || len(c) == 4 && c[3] == "timed_grants_v1") && c[0] == "v1" && c[1] == "v2" && c[2] == "information_response_v1"
}
func legacyNoInformationFeature(m Manifest) bool {
	for _, cap := range m.FederationCapabilities {
		if cap == "information_response_v1" || cap == "timed_grants_v1" {
			return false
		}
	}
	for _, service := range m.Catalog.Services {
		for _, action := range service.AllowedActions {
			if action == "information_handoff" {
				return false
			}
		}
	}
	for _, agency := range m.Agencies {
		for _, rule := range agency.ActionRequirements {
			if rule.Action == "information_handoff" {
				return false
			}
		}
	}
	return true
}

func validInformationFeature(c []string, catalog contracts.Catalog, agencies map[string]Agency) bool {
	if !validFederationCapabilities(c) {
		return false
	}
	feature := len(c) >= 3
	for _, service := range catalog.Services {
		allowed, rule := false, false
		for _, action := range service.AllowedActions {
			if action == "information_handoff" {
				allowed = true
			}
		}
		for _, requirement := range agencies[service.Id].ActionRequirements {
			if requirement.Action == "information_handoff" {
				rule = true
			}
		}
		if allowed != feature || rule != feature {
			return false
		}
	}
	return true
}

// v1-v4 never infer support from richer rules or a successful authentication.
func validVerificationFeature(m Manifest) bool {
	enabled := m.Version == "5.0.0"
	has := len(m.FederationCapabilities) >= 5 && m.FederationCapabilities[4] == "verification_continuation_v1"
	if enabled != has {
		return false
	}
	for _, cap := range m.FederationCapabilities {
		if cap == "verification_continuation_v1" && !enabled {
			return false
		}
	}
	for _, a := range m.Agencies {
		for _, r := range a.ActionRequirements {
			if !enabled && r.Version != "1.0.0" {
				return false
			}
		}
	}
	return true
}
