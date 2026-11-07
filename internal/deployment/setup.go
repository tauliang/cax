package deployment

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

// SetupLocal is explicitly fixture-only. It refuses existing output files and
// preserves prior keys, including after a partially completed setup.
func SetupLocal(rootDir, manifestPath string) (Manifest, error) {
	return SetupLocalWithBasePort(rootDir, manifestPath, 8080)
}

// SetupLocalWithBasePort provisions an explicit local port range and preserves
// the same no-overwrite guarantees as SetupLocal.
func SetupLocalWithBasePort(rootDir, manifestPath string, base int) (Manifest, error) {
	return SetupLocalWithOptions(rootDir, manifestPath, SetupOptions{BasePort: base, Provider: "idme"})
}

type SetupOptions struct {
	LifecycleEvents                                                                                                 bool
	SyntheticProfile                                                                                                string
	VerificationContinuation                                                                                        bool
	LoginGovCertificateFile                                                                                         string
	BasePort                                                                                                        int
	Provider                                                                                                        string
	LoginGovIssuer, LoginGovClientID, LoginGovRedirectURI, LoginGovScope, LoginGovACRValues, LoginGovPrivateKeyFile string
}

func SetupLocalWithOptions(rootDir, manifestPath string, opts SetupOptions) (Manifest, error) {
	base := opts.BasePort
	if opts.LifecycleEvents {
		opts.VerificationContinuation = true
	}
	if (opts.Provider == "synthetic" && (opts.SyntheticProfile != "synthetic-validated-v1" || opts.LoginGovIssuer != "" || opts.LoginGovClientID != "" || opts.LoginGovPrivateKeyFile != "" || opts.LoginGovCertificateFile != "" || opts.LoginGovRedirectURI != "")) || (opts.Provider != "synthetic" && opts.SyntheticProfile != "") {
		return Manifest{}, ErrInvalid
	}
	if opts.Provider == "synthetic" {
		opts.VerificationContinuation = true
		opts.LifecycleEvents = true
	}
	if opts.Provider == "" {
		opts.Provider = "idme"
	}
	if opts.Provider != "idme" && opts.Provider != "logingov" && opts.Provider != "synthetic" {
		return Manifest{}, ErrInvalid
	}
	if base < 1024 || base > 65535-1365 {
		return Manifest{}, ErrInvalid
	}
	origin := func(scheme, host string, offset int) string {
		return fmt.Sprintf("%s://%s:%d", scheme, host, base+offset)
	}
	if strings.TrimSpace(rootDir) == "" || strings.TrimSpace(manifestPath) == "" {
		return Manifest{}, ErrInvalid
	}
	root, err := filepath.Abs(rootDir)
	if err != nil {
		return Manifest{}, ErrInvalid
	}
	manifest, err := filepath.Abs(manifestPath)
	if err != nil {
		return Manifest{}, ErrInvalid
	}
	var upstream *Upstream
	var clientCertificate string
	keyFile := opts.LoginGovPrivateKeyFile
	mock := false
	if opts.Provider == "logingov" {
		if opts.LoginGovIssuer == "" {
			opts.LoginGovIssuer = origin("http", "127.0.0.1", 9)
		}
		mock = opts.LoginGovIssuer != logingov.SandboxIssuer
		if opts.LoginGovClientID == "" && mock {
			opts.LoginGovClientID = "fixture-client"
		}
		if opts.LoginGovRedirectURI == "" {
			opts.LoginGovRedirectURI = origin("http", "gateway.localhost", 1) + "/auth/logingov/callback"
		}
		if opts.LoginGovScope == "" {
			opts.LoginGovScope = "openid"
		}
		if opts.LoginGovACRValues == "" {
			opts.LoginGovACRValues = logingov.AuthOnly
		}
		c := logingov.Config{Mode: "local", AllowFixture: mock, Issuer: opts.LoginGovIssuer, ClientID: opts.LoginGovClientID, RedirectURI: opts.LoginGovRedirectURI, Scope: opts.LoginGovScope, ACRValues: opts.LoginGovACRValues}
		if logingov.Validate(c) != nil || c.RedirectURI != origin("http", "gateway.localhost", 1)+"/auth/logingov/callback" {
			return Manifest{}, ErrInvalid
		}
		if mock {
			if keyFile != "" {
				return Manifest{}, ErrInvalid
			}
			keyFile = filepath.Join(root, "gateway", "login-gov-client.pem")
		} else {
			key, err := logingov.LoadSigningKey(keyFile)
			if err != nil {
				return Manifest{}, ErrInvalid
			}
			data, err := readBounded(opts.LoginGovCertificateFile, 16384, false)
			if err != nil {
				return Manifest{}, ErrInvalid
			}
			clientCertificate = string(data)
			if logingov.ValidateSigningCertificate(clientCertificate, key, time.Now()) != nil {
				return Manifest{}, ErrInvalid
			}
		}
		upstream = &Upstream{ClientCertificate: clientCertificate, Issuer: c.Issuer, ClientID: c.ClientID, RedirectURI: c.RedirectURI, Scope: c.Scope, ACRValues: c.ACRValues}
	}
	roles := []string{"gateway", "cax", "agency-a", "agency-b", "agency-c", "agency-d", "operator"}
	directories := []string{root, filepath.Join(root, "public"), filepath.Join(root, "authority"), filepath.Join(root, "authority", "signing")}
	paths := []string{manifest, filepath.Join(filepath.Dir(manifest), "local.env"), filepath.Join(root, "public", "ca.crt"), filepath.Join(root, "public", "config-signing.jwk"), filepath.Join(root, "authority", "ca.key")}
	keyDirs := []string{filepath.Join(root, "authority", "signing")}
	for _, role := range roles {
		dir := filepath.Join(root, role)
		directories = append(directories, dir)
		keyDirs = append(keyDirs, dir)
		paths = append(paths, filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
	}
	for _, dir := range keyDirs {
		for _, file := range []string{"signing.pem", "encryption.pem", "derivation.pem"} {
			paths = append(paths, filepath.Join(dir, file))
		}
	}

	for _, agencyID := range []string{"agency-a", "agency-b", "agency-c", "agency-d"} {
		paths = append(paths, filepath.Join(root, "gateway", agencyID+".derivation"), filepath.Join(root, agencyID, "reviewer.json"), filepath.Join(root, agencyID, "reviewer-admin.json"))
	}
	if mock {
		paths = append(paths, keyFile, filepath.Join(root, "public", "login-gov-client.pub.pem"))
	}
	for _, dir := range directories {
		if info, err := os.Lstat(dir); err == nil {
			if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
				return Manifest{}, ErrInvalid
			}
		} else if !os.IsNotExist(err) {
			return Manifest{}, ErrInvalid
		}
	}
	for _, path := range paths {
		if _, err := os.Lstat(path); err == nil || !os.IsNotExist(err) {
			return Manifest{}, ErrInvalid
		}
	}
	for _, dir := range directories {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return Manifest{}, ErrInvalid
		}
	}
	if err = os.MkdirAll(filepath.Dir(manifest), 0700); err != nil {
		return Manifest{}, ErrInvalid
	}
	if err = transport.Provision(root); err != nil {
		return Manifest{}, ErrInvalid
	}
	keys := map[string]trust.Keys{}
	for _, role := range roles {
		key, err := trust.NewKeys()
		if err != nil {
			return Manifest{}, ErrInvalid
		}
		if err = trust.WriteKeys(filepath.Join(root, role), key); err != nil {
			return Manifest{}, ErrInvalid
		}
		keys[role] = key
	}
	authority, err := trust.NewKeys()
	if err != nil {
		return Manifest{}, ErrInvalid
	}
	if err = trust.WriteKeys(filepath.Join(root, "authority", "signing"), authority); err != nil {
		return Manifest{}, ErrInvalid
	}
	signer := jose.JSONWebKey{Key: &authority.Signing.PublicKey, KeyID: "config-v1", Algorithm: "ES256", Use: "sig"}
	signing := func(role string) jose.JSONWebKey {
		return jose.JSONWebKey{Key: &keys[role].Signing.PublicKey, KeyID: role + "-signing-v1", Algorithm: "ES256", Use: "sig"}
	}
	encryption := func(role string) jose.JSONWebKey {
		return jose.JSONWebKey{Key: &keys[role].Encryption.PublicKey, KeyID: role + "-encryption-v1", Algorithm: "RSA-OAEP-256", Use: "enc"}
	}
	m := Manifest{FederationCapabilities: []string{"v1", "v2", "information_response_v1", "timed_grants_v1"}, Version: "4.0.0", Mode: "local", ExpiresAt: time.Now().UTC().Add(24*time.Hour - time.Minute), CSPID: "idme", IDMEIssuer: origin("http", "127.0.0.1", 9), GatewayIssuer: federation.GatewayIssuer, PortalURL: origin("http", "cax.localhost", 0), GatewayPublicURL: origin("http", "gateway.localhost", 1), GatewayInternalURL: origin("https", "gateway.localhost", 1361), CAXSigning: signing("cax"), GatewaySigning: signing("gateway"), Agencies: []Agency{
		{ID: "agency-a", ServiceID: "retirement", PublicURL: origin("http", "agency-a.localhost", 2), InternalURL: origin("https", "agency-a.localhost", 1362), Signing: signing("agency-a"), Encryption: encryption("agency-a")},
		{ID: "agency-b", ServiceID: "health", PublicURL: origin("http", "agency-b.localhost", 3), InternalURL: origin("https", "agency-b.localhost", 1363), Signing: signing("agency-b"), Encryption: encryption("agency-b")},
		{ID: "agency-c", ServiceID: "fafsa", PublicURL: origin("http", "agency-c.localhost", 4), InternalURL: origin("https", "agency-c.localhost", 1364), Signing: signing("agency-c"), Encryption: encryption("agency-c")},
		{ID: "agency-d", ServiceID: "irs-tax", PublicURL: origin("http", "agency-d.localhost", 5), InternalURL: origin("https", "agency-d.localhost", 1365), Signing: signing("agency-d"), Encryption: encryption("agency-d")},
	}}
	if opts.VerificationContinuation {
		m.Version = "5.0.0"
		m.FederationCapabilities = append(m.FederationCapabilities, "verification_continuation_v1")
	}
	if opts.LifecycleEvents {
		m.FederationCapabilities = append(m.FederationCapabilities, "lifecycle_events_v1")
		m.CAXInternalURL = origin("https", "cax.localhost", 1360)
	}
	for i := range m.Agencies {
		m.Agencies[i].ReviewerURL = origin("http", "review-"+m.Agencies[i].ID+".localhost", 20+i)
	}
	if upstream != nil {
		m.CSPID = "logingov"
		m.IDMEIssuer = ""
		m.Upstream = upstream
	}
	if opts.Provider == "synthetic" {
		m.CSPID = "synthetic"
		m.SyntheticProfile = opts.SyntheticProfile
		m.SyntheticIssuer = m.IDMEIssuer + "/synthetic"
		m.IDMEIssuer = ""
	}
	m.Catalog = contracts.Catalog{Services: []contracts.Service{
		{Id: "retirement", Agency: "agency-a", Name: "Retirement Services Demo", Description: "Simulated retirement services using synthetic records. Connect to view status or request access.", Simulation: true, SupportUrl: m.Agencies[0].PublicURL + "/support", AllowedActions: []string{"view_status", "request_access", "cancel_request", "launch"}},
		{Id: "health", Agency: "agency-b", Name: "Health Coverage Demo", Description: "Simulated health coverage using synthetic records. Connect to view status or request access.", Simulation: true, SupportUrl: m.Agencies[1].PublicURL + "/support", AllowedActions: []string{"view_status", "request_access", "cancel_request", "launch"}},
		{Id: "fafsa", Agency: "agency-c", Name: "FAFSA Application Demo", Description: "Explore a simulated student aid application status and access request using synthetic records. No real FAFSA application is submitted.", Simulation: true, SupportUrl: m.Agencies[2].PublicURL + "/support", AllowedActions: []string{"view_status", "request_access", "cancel_request", "launch"}},
		{Id: "irs-tax", Agency: "agency-d", Name: "IRS Tax Records Demo", Description: "Explore simulated tax record access for your own account using synthetic records. No real IRS records are retrieved.", Simulation: true, SupportUrl: m.Agencies[3].PublicURL + "/support", AllowedActions: []string{"view_status", "request_access", "cancel_request", "launch"}},
	}, Bundles: []contracts.Bundle{{Id: "retirement-demo", Name: "Retirement demo recommendations", Description: "Edit these synthetic recommendations for your own account. Selection grants no access or eligibility; agency prerequisites apply.", Version: "1.0.0", ServiceIds: []string{"retirement", "health"}}, {Id: "college-student-demo", Name: "College Student Demo", Description: "Explore synthetic student aid and tax records for your own account. Selection grants no access or eligibility; agency prerequisites apply.", Version: "1.0.0", ServiceIds: []string{"fafsa", "irs-tax"}}}}

	m.Catalog.Bundles = append(m.Catalog.Bundles,
		contracts.Bundle{Id: "veteran-demo", Name: "Veteran Demo", Version: "1.0.0", Description: "Explore synthetic recommendations for your own account. Selection does not establish veteran status or eligibility; agency prerequisites apply.", ServiceIds: []string{"health", "irs-tax"}},
		contracts.Bundle{Id: "parent-caregiver-demo", Name: "Parent/Caregiver Demo", Version: "1.0.0", Description: "Explore synthetic recommendations for your own account. Selection grants no household or caregiver delegation; agency prerequisites apply.", ServiceIds: []string{"health", "irs-tax"}},
		contracts.Bundle{Id: "job-transition-demo", Name: "Job Transition Demo", Version: "1.0.0", Description: "Explore synthetic recommendations for your own account. Selection grants no access or eligibility; agency prerequisites apply.", ServiceIds: []string{"health", "irs-tax", "retirement"}},
	)
	for i := range m.Catalog.Services {
		service := &m.Catalog.Services[i]
		service.AllowedActions = append(service.AllowedActions, "information_handoff")
		purpose := "Explore synthetic status and access for your own account; the agency controls prerequisites."
		hint := contracts.ServiceAssuranceHintAuthOnlySufficient
		capabilities := []contracts.ServiceCapabilities{contracts.ServiceCapabilitiesStatus, contracts.ServiceCapabilitiesRequest, contracts.ServiceCapabilitiesLaunch}
		requirements := make([]contracts.ActionRequirement, 0, len(service.AllowedActions))
		for _, action := range service.AllowedActions {
			requirements = append(requirements, contracts.ActionRequirement{Action: contracts.ActionRequirementAction(action), AssuranceHint: contracts.ActionRequirementAssuranceHintAuthOnlySufficient, Display: "Synthetic action for your own account; agency prerequisites apply. Auth-only meets this demo policy; returned assurance evidence is not inferred.", Prerequisites: []contracts.ActionRequirementPrerequisites{}})
		}
		service.Purpose, service.AssuranceHint, service.Capabilities, service.ActionRequirements = &purpose, &hint, &capabilities, &requirements
	}

	for i := range m.Agencies {
		for _, action := range m.Catalog.Services[i].AllowedActions {
			m.Agencies[i].ActionRequirements = append(m.Agencies[i].ActionRequirements, federation.ActionRequirement{Version: "1.0.0", Action: action, AcceptedCSPs: []string{m.CSPID}, VerificationCapability: "none"})
		}
	}

	if m.CSPID == "synthetic" {
		hint := contracts.ServiceAssuranceHint("stronger_required")
		m.Catalog.Services[0].AssuranceHint = &hint
		for i := range m.Agencies[0].ActionRequirements {
			r := &m.Agencies[0].ActionRequirements[i]
			if r.Action == "launch" {
				r.Version = "2.0.0"
				r.AAL = 2
				r.MaxAuthAgeSeconds = 60
				r.VerificationCapability = "provider_continuation"
			}
		}
		for i := range *m.Catalog.Services[0].ActionRequirements {
			r := &(*m.Catalog.Services[0].ActionRequirements)[i]
			if r.Action == "launch" {
				r.AssuranceHint = contracts.ActionRequirementAssuranceHint("stronger_required")
				r.Display = "Local simulation: fresh synthetic evidence is required; the agency grant remains authoritative."
			}
		}
	}

	for _, agencyID := range []string{"agency-a", "agency-b", "agency-c", "agency-d"} {
		rootKey := make([]byte, 32)
		rand.Read(rootKey)
		if err = writeNew(filepath.Join(root, "gateway", agencyID+".derivation"), rootKey, 0600); err != nil {
			return Manifest{}, ErrInvalid
		}
	}
	for _, a := range m.Agencies {
		for _, c := range []struct{ file, id string }{{"reviewer.json", "local-reviewer"}, {"reviewer-admin.json", "local-admin"}} {
			secret := make([]byte, 32)
			if _, err = rand.Read(secret); err != nil {
				return Manifest{}, ErrInvalid
			}
			credential, err := json.Marshal(map[string]string{"id": c.id, "password": base64.RawURLEncoding.EncodeToString(secret), "source": "seeded-local"})
			if err != nil {
				return Manifest{}, ErrInvalid
			}
			if err = writeNew(filepath.Join(root, a.ID, c.file), credential, 0600); err != nil {
				return Manifest{}, ErrInvalid
			}
		}
	}
	pub, err := json.Marshal(signer)
	if err != nil {
		return Manifest{}, ErrInvalid
	}
	signerPath := filepath.Join(root, "public", "config-signing.jwk")
	if err = writeNew(signerPath, pub, 0644); err != nil {
		return Manifest{}, ErrInvalid
	}
	signed, err := trust.Sign(m, authority.Signing, "cax-config+jws")
	if err != nil {
		return Manifest{}, ErrInvalid
	}
	if err = writeNew(manifest, []byte(signed), 0644); err != nil {
		return Manifest{}, ErrInvalid
	}
	token := func() string { b := make([]byte, 32); rand.Read(b); return base64.RawURLEncoding.EncodeToString(b) }
	env := [][2]string{{"CAX_MODE", "local"}, {"CAX_ALLOW_FIXTURE", "true"}, {"CAX_KEYS_DIR", root}, {"CAX_CONFIG_FILE", manifest}, {"CAX_CONFIG_SIGNER", signerPath}, {"IDME_CLIENT_ID", "fixture-client"}, {"IDME_CLIENT_SECRET", "fixture-secret"}, {"IDME_ISSUER", m.IDMEIssuer}, {"IDME_SCOPE", "openid fixture"}, {"FIXTURE_ISSUER", m.IDMEIssuer}, {"FIXTURE_REDIRECT_URI", m.GatewayPublicURL + "/auth/idme/callback"}, {"CAX_FULLSTACK_URL", m.PortalURL}, {"CAX_AGENCY_A_PUBLIC_URL", m.Agencies[0].PublicURL}, {"CAX_AGENCY_B_PUBLIC_URL", m.Agencies[1].PublicURL}, {"CAX_OPERATOR_TOKEN_A", token()}, {"CAX_OPERATOR_TOKEN_B", token()}}
	if m.CSPID == "synthetic" {
		for i := range env {
			switch env[i][0] {
			case "IDME_CLIENT_SECRET":
				env[i][1] = token()
			case "FIXTURE_ISSUER":
				env[i][1] = m.SyntheticIssuer
			case "FIXTURE_REDIRECT_URI":
				env[i][1] = m.GatewayPublicURL + "/auth/synthetic/callback"
			}
		}
		env = append(env, [2]string{"CAX_SYNTHETIC_PROFILE", m.SyntheticProfile})
	}
	if upstream != nil {
		if mock {
			key, err := rsa.GenerateKey(rand.Reader, 3072)
			if err != nil {
				return Manifest{}, ErrInvalid
			}
			if err = writeNew(keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); err != nil {
				return Manifest{}, ErrInvalid
			}
			public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
			if err != nil {
				return Manifest{}, ErrInvalid
			}
			if err = writeNew(filepath.Join(root, "public", "login-gov-client.pub.pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public}), 0644); err != nil {
				return Manifest{}, ErrInvalid
			}
		}
		env = [][2]string{{"CAX_MODE", "local"}, {"CAX_ALLOW_FIXTURE", fmt.Sprint(mock)}, {"CAX_KEYS_DIR", root}, {"CAX_CONFIG_FILE", manifest}, {"CAX_CONFIG_SIGNER", signerPath}, {"LOGIN_GOV_PRIVATE_KEY_FILE", keyFile}, {"LOGIN_GOV_CLIENT_ID", upstream.ClientID}, {"FIXTURE_ISSUER", upstream.Issuer}, {"FIXTURE_REDIRECT_URI", upstream.RedirectURI}, {"FIXTURE_CLIENT_PUBLIC_KEY_FILE", filepath.Join(root, "public", "login-gov-client.pub.pem")}, {"CAX_FULLSTACK_URL", m.PortalURL}, {"CAX_AGENCY_A_PUBLIC_URL", m.Agencies[0].PublicURL}, {"CAX_AGENCY_B_PUBLIC_URL", m.Agencies[1].PublicURL}, {"CAX_OPERATOR_TOKEN_A", token()}, {"CAX_OPERATOR_TOKEN_B", token()}}
	}
	for i, suffix := range []string{"C", "D"} {
		env = append(env, [2]string{"CAX_AGENCY_" + suffix + "_PUBLIC_URL", m.Agencies[i+2].PublicURL}, [2]string{"CAX_OPERATOR_TOKEN_" + suffix, token()})
	}
	var text strings.Builder
	for _, entry := range env {
		text.WriteString(entry[0] + "=" + shellQuote(entry[1]) + "\n")
	}
	if err = writeNew(filepath.Join(filepath.Dir(manifest), "local.env"), []byte(text.String()), 0600); err != nil {
		return Manifest{}, ErrInvalid
	}
	return m, nil
}
func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
func writeNew(path string, data []byte, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return ErrInvalid
	}
	if _, err = file.Write(data); err != nil {
		file.Close()
		os.Remove(path)
		return ErrInvalid
	}
	if err = file.Close(); err != nil {
		os.Remove(path)
		return ErrInvalid
	}
	return nil
}

// LoadDerivation reads only an agency-specific gateway root; no agency or CAX
// process needs access to these private subject derivation secrets.
func LoadDerivation(rootDir, agencyID string) ([]byte, error) {
	if transport.AgencySuffix(agencyID) == "" {
		return nil, ErrInvalid
	}
	root := filepath.Clean(rootDir)
	for _, dir := range []string{root, filepath.Join(root, "gateway")} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return nil, ErrInvalid
		}
	}
	b, err := readBounded(filepath.Join(root, "gateway", agencyID+".derivation"), 32, true)
	if err != nil || len(b) != 32 {
		return nil, ErrInvalid
	}
	return b, nil
}
