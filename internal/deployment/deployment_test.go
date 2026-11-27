package deployment

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"math/big"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

type signedFixture struct {
	manifest                 Manifest
	signer                   *ecdsa.PrivateKey
	manifestPath, signerPath string
	now                      time.Time
}

func validFixture(t *testing.T) *signedFixture {
	t.Helper()
	now := time.Now().UTC()
	cax, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	a, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	b, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sig := func(key *ecdsa.PublicKey, id string) jose.JSONWebKey {
		return jose.JSONWebKey{Key: key, KeyID: id, Algorithm: "ES256", Use: "sig"}
	}
	enc := func(keys trust.Keys, id string) jose.JSONWebKey {
		return jose.JSONWebKey{Key: &keys.Encryption.PublicKey, KeyID: id, Algorithm: "RSA-OAEP-256", Use: "enc"}
	}
	m := Manifest{Version: "1.0.0", Mode: "local", ExpiresAt: now.Add(time.Hour), CSPID: "idme", IDMEIssuer: "http://127.0.0.1:8089", GatewayIssuer: federation.GatewayIssuer, PortalURL: "http://cax.localhost:8080", GatewayPublicURL: "http://gateway.localhost:8081", GatewayInternalURL: "https://gateway.localhost:9441", CAXSigning: sig(&cax.Signing.PublicKey, "cax-v1"), GatewaySigning: sig(&gateway.Signing.PublicKey, "gateway-v1"), Agencies: []Agency{
		{ID: "agency-a", ServiceID: "retirement", PublicURL: "http://agency-a.localhost:8082", InternalURL: "https://agency-a.localhost:9442", Signing: sig(&a.Signing.PublicKey, "agency-a-v1"), Encryption: enc(a, "agency-a-enc-v1")},
		{ID: "agency-b", ServiceID: "health", PublicURL: "http://agency-b.localhost:8083", InternalURL: "https://agency-b.localhost:9443", Signing: sig(&b.Signing.PublicKey, "agency-b-v1"), Encryption: enc(b, "agency-b-enc-v1")},
	}, Catalog: contracts.Catalog{Services: []contracts.Service{
		{Id: "retirement", Agency: "agency-a", Name: "Retirement Services Demo", Description: "Simulated synthetic retirement status and access requests.", Simulation: true, AllowedActions: []string{"view_status", "request_access", "cancel_request", "launch"}, SupportUrl: "http://agency-a.localhost:8082/support"},
		{Id: "health", Agency: "agency-b", Name: "Health Coverage Demo", Description: "Simulated synthetic health coverage status and access requests.", Simulation: true, AllowedActions: []string{"view_status", "request_access", "cancel_request", "launch"}, SupportUrl: "http://agency-b.localhost:8083/support"},
	}, Bundles: []contracts.Bundle{{Id: "retirement-demo", Name: "Retirement demo", Description: "Editable recommendations only; selecting services grants no entitlement.", Version: "1.0.0", ServiceIds: []string{"retirement", "health"}}}}}
	dir := t.TempDir()
	f := &signedFixture{manifest: m, signer: signer, manifestPath: filepath.Join(dir, "config.jws"), signerPath: filepath.Join(dir, "signer.jwk"), now: now}
	pub, _ := json.Marshal(sig(&signer.PublicKey, "config-v1"))
	if err = os.WriteFile(f.signerPath, pub, 0644); err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *signedFixture) write(t *testing.T, change func(*Manifest), typ string) {
	t.Helper()
	m := f.manifest
	// Deep-copy mutable slices so mutation cases remain independent.
	data, _ := json.Marshal(m)
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(&m)
	}
	token, err := trust.Sign(m, f.signer, typ)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.manifestPath, []byte(token), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestSignedManifestValidatesTrustAndCatalogBeforeRouting(t *testing.T) {
	f := validFixture(t)
	f.write(t, nil, "cax-config+jws")
	got, err := Load(f.manifestPath, f.signerPath, "local", f.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "1.0.0" || len(got.Agencies) != 2 || len(got.Catalog.Services) != 2 || len(got.Catalog.Bundles) != 1 {
		t.Fatalf("invalid loaded catalog: %+v", got)
	}
	for _, change := range []func(*Manifest){
		func(m *Manifest) { m.Version = "2" }, func(m *Manifest) { m.Mode = "staging" }, func(m *Manifest) { m.ExpiresAt = f.now }, func(m *Manifest) { m.ExpiresAt = f.now.Add(25 * time.Hour) }, func(m *Manifest) { m.CSPID = "other-csp" }, func(m *Manifest) { m.GatewayIssuer = "urn:attacker" },
		func(m *Manifest) { m.Agencies[1].ID = m.Agencies[0].ID }, func(m *Manifest) { m.Agencies[1].ServiceID = m.Agencies[0].ServiceID }, func(m *Manifest) { m.Agencies[1].InternalURL = m.Agencies[0].InternalURL }, func(m *Manifest) { m.PortalURL = m.GatewayPublicURL }, func(m *Manifest) { m.GatewayInternalURL = "http://gateway.localhost:9441" },
		func(m *Manifest) { m.Agencies[0].Signing = m.CAXSigning }, func(m *Manifest) { m.Agencies[1].Encryption = m.Agencies[0].Encryption }, func(m *Manifest) { m.Agencies[0].Signing.Use = "enc" }, func(m *Manifest) { m.Agencies[0].Encryption.Algorithm = "RSA1_5" }, func(m *Manifest) { m.CAXSigning.KeyID = "" },
		func(m *Manifest) { m.Catalog.Services[0].Simulation = false }, func(m *Manifest) { m.Catalog.Services[0].Id = "unknown-service" }, func(m *Manifest) { m.Catalog.Services[0].Agency = "agency-b" }, func(m *Manifest) { m.Catalog.Services[0].SupportUrl = "https://attacker.example/support" }, func(m *Manifest) { m.Catalog.Services[0].AllowedActions = []string{"approve"} }, func(m *Manifest) { m.Catalog.Bundles[0].ServiceIds = []string{"unknown-service"} }, func(m *Manifest) { m.Catalog.Bundles[0].Id = "unexpected-bundle" },
	} {
		f.write(t, change, "cax-config+jws")
		if _, err = Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
			t.Fatal("invalid signed metadata admitted")
		}
	}
}

func useStagingOrigins(m *Manifest) {
	m.Mode = "staging"
	m.PortalURL = "https://cax.example"
	m.GatewayPublicURL = "https://gateway.example"
	m.GatewayInternalURL = "https://gateway-internal.example"
	for i := range m.Agencies {
		m.Agencies[i].PublicURL = "https://" + m.Agencies[i].ID + ".example"
		m.Agencies[i].InternalURL = "https://" + m.Agencies[i].ID + "-internal.example"
		m.Catalog.Services[i].SupportUrl = m.Agencies[i].PublicURL + "/support"
	}
}

func TestManifestRejectsUnsafeOriginsAndStagingFixture(t *testing.T) {
	f := validFixture(t)
	for _, origin := range []string{"http://public.example", "https://user:secret@agency.example", "https://agency.example/path", "https://agency.example?redirect=evil", "https://agency.example#fragment", "file:///tmp/site", "%invalid"} {
		f.write(t, func(m *Manifest) { m.Agencies[0].PublicURL = origin }, "cax-config+jws")
		if _, err := Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
			t.Fatalf("unsafe origin admitted: %s", origin)
		}
	}
	stage := func(m *Manifest) {
		useStagingOrigins(m)
		m.IDMEIssuer = "https://api.idmelabs.com/oidc"
	}
	f.write(t, stage, "cax-config+jws")
	if _, err := Load(f.manifestPath, f.signerPath, "staging", f.now); err != nil {
		t.Fatal(err)
	}
	for _, issuer := range []string{"http://127.0.0.1:8089", "https://api.id.me/oidc", "https://api.idmelabs.com/oidc/", "https://user:secret@api.idmelabs.com/oidc"} {
		f.write(t, func(m *Manifest) { stage(m); m.IDMEIssuer = issuer }, "cax-config+jws")
		if _, err := Load(f.manifestPath, f.signerPath, "staging", f.now); err == nil {
			t.Fatalf("staging issuer admitted: %s", issuer)
		}
	}
	f.write(t, func(m *Manifest) {
		stage(m)
		m.Agencies[0].PublicURL = "http://agency-a.localhost:8082"
		m.Catalog.Services[0].SupportUrl = m.Agencies[0].PublicURL + "/support"
	}, "cax-config+jws")
	if _, err := Load(f.manifestPath, f.signerPath, "staging", f.now); err == nil {
		t.Fatal("staging accepted public HTTP")
	}
}

func TestManifestRejectsPrivateKeysTamperingAndWrongPinnedSigner(t *testing.T) {
	f := validFixture(t)
	f.write(t, func(m *Manifest) { m.CAXSigning.Key = f.signer }, "cax-config+jws")
	if _, err := Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
		t.Fatal("private JWK admitted")
	}
	f.write(t, nil, "wrong-config+jws")
	if _, err := Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
		t.Fatal("wrong signed document type admitted")
	}
	f.write(t, nil, "cax-config+jws")
	data, _ := os.ReadFile(f.manifestPath)
	parts := strings.Split(string(data), ".")
	parts[1] = "e30"
	os.WriteFile(f.manifestPath, []byte(strings.Join(parts, ".")), 0644)
	if _, err := Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
		t.Fatal("modified signed config admitted")
	}
	f.write(t, nil, "cax-config+jws")
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []jose.JSONWebKey{{Key: &other.PublicKey, KeyID: "other", Algorithm: "ES256", Use: "sig"}, {Key: f.signer, KeyID: "private", Algorithm: "ES256", Use: "sig"}} {
		data, _ := json.Marshal(key)
		os.WriteFile(f.signerPath, data, 0644)
		if _, err = Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
			t.Fatal("untrusted signer admitted")
		}
	}
	os.WriteFile(f.manifestPath, bytes.Repeat([]byte("x"), 65537), 0644)
	if _, err = Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
		t.Fatal("oversized manifest admitted")
	}
}

func TestLocalSetupSeparatesKeysAndDoesNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	path := filepath.Join(dir, "config.jws")
	m, err := SetupLocal(root, path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Load(path, filepath.Join(root, "public", "config-signing.jwk"), "local", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "local" || m.IDMEIssuer != "http://127.0.0.1:8089" || got.ExpiresAt.After(time.Now().Add(24*time.Hour)) {
		t.Fatal("invalid local setup")
	}
	a, err := LoadDerivation(root, "agency-a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadDerivation(root, "agency-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 32 || len(b) != 32 || bytes.Equal(a, b) {
		t.Fatal("agency subject roots are shared or weak")
	}
	for _, role := range []string{"cax", "gateway", "agency-a", "agency-b", "operator"} {
		if _, err = trust.LoadKeys(filepath.Join(root, role)); err != nil {
			t.Fatal(err)
		}
		if _, err = transport.LoadIdentity(root, role); err != nil {
			t.Fatal(err)
		}
	}
	envPath := filepath.Join(dir, "local.env")
	env, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(envPath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("unsafe env file mode: %v %v", info, err)
	}
	for _, value := range []string{"CAX_MODE='local'", "CAX_ALLOW_FIXTURE='true'", "IDME_CLIENT_ID='fixture-client'", "IDME_CLIENT_SECRET='fixture-secret'", "IDME_SCOPE='openid fixture'", "CAX_OPERATOR_TOKEN_A=", "CAX_OPERATOR_TOKEN_B="} {
		if !bytes.Contains(env, []byte(value)) {
			t.Fatalf("local environment missing %s", value)
		}
	}
	public, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(public, []byte("fixture-secret")) || bytes.Contains(public, []byte("postgres://")) {
		t.Fatal("public metadata contains credentials")
	}
	signingPath := filepath.Join(root, "gateway", "signing.pem")
	before, err := os.ReadFile(signingPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = SetupLocal(root, path); err == nil {
		t.Fatal("repeated setup replaced existing deployment")
	}
	after, _ := os.ReadFile(signingPath)
	if !bytes.Equal(before, after) {
		t.Fatal("setup overwrote existing keys")
	}
	if _, err = LoadDerivation(root, "../agency-a"); err == nil {
		t.Fatal("path traversal admitted")
	}
}

func TestPublicKeysRejectWrongStrengthTypesUsesAndRemoteReferences(t *testing.T) {
	f := validFixture(t)
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	remote, _ := url.Parse("https://attacker.example/cert.pem")
	for _, change := range []func(*Manifest){
		func(m *Manifest) { m.CAXSigning.Key = &p384.PublicKey },
		func(m *Manifest) { m.GatewaySigning.Algorithm = "HS256" },
		func(m *Manifest) { m.GatewaySigning.Key = []byte("symmetric-secret") },
		func(m *Manifest) { m.GatewaySigning.CertificatesURL = remote },
		func(m *Manifest) { m.GatewaySigning.KeyID = m.CAXSigning.KeyID },
		func(m *Manifest) { m.GatewaySigning.Key = m.CAXSigning.Key },
		func(m *Manifest) { m.Agencies[0].Encryption.Key = &rsa.PublicKey{N: big.NewInt(65537), E: 65537} },
		func(m *Manifest) { m.Agencies[0].Encryption.Use = "sig" },
		func(m *Manifest) { m.Agencies[0].MinAAL = 4 },
		func(m *Manifest) { m.Agencies[0].MinIAL = -1 },
		func(m *Manifest) { m.Agencies[0].ID = "invalid identity" },
		func(m *Manifest) { m.Agencies[0].ID = "" },
	} {
		f.write(t, change, "cax-config+jws")
		if _, err = Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
			t.Fatal("unsafe key or agency policy accepted")
		}
	}
}

func TestCatalogRejectsAmbiguousOrUnsupportedRecommendations(t *testing.T) {
	f := validFixture(t)
	for _, change := range []func(*Manifest){
		func(m *Manifest) { m.Catalog.Services = m.Catalog.Services[:1] },
		func(m *Manifest) { m.Catalog.Services[1] = m.Catalog.Services[0] },
		func(m *Manifest) { m.Catalog.Services[0].Name = " " },
		func(m *Manifest) { m.Catalog.Services[0].Description = "" },
		func(m *Manifest) { m.Catalog.Services[0].AllowedActions = nil },
		func(m *Manifest) { m.Catalog.Services[0].AllowedActions = []string{"launch", "launch"} },
		func(m *Manifest) {
			m.Catalog.Services[0].SupportUrl = "https://user:private@agency-a.localhost/support"
		},
		func(m *Manifest) { m.Catalog.Services[0].SupportUrl = "ftp://agency-a.localhost/support" },
		func(m *Manifest) { m.Catalog.Bundles = nil },
		func(m *Manifest) { m.Catalog.Bundles[0].ServiceIds = []string{"retirement", "retirement"} },
		func(m *Manifest) { m.Catalog.Bundles[0].Version = "" },
	} {
		f.write(t, change, "cax-config+jws")
		if _, err := Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
			t.Fatal("ambiguous catalog accepted")
		}
	}
}

func TestLoaderRejectsUnknownFieldsMalformedFilesAndInvalidClock(t *testing.T) {
	f := validFixture(t)
	f.write(t, nil, "cax-config+jws")
	if _, err := Load(f.manifestPath, f.signerPath, "production", f.now); err == nil {
		t.Fatal("unknown deployment mode accepted")
	}
	if _, err := Load(f.manifestPath, f.signerPath, "local", time.Time{}); err == nil {
		t.Fatal("unset trusted clock accepted")
	}
	raw, _ := json.Marshal(f.manifest)
	var unknown map[string]any
	json.Unmarshal(raw, &unknown)
	unknown["database_dsn"] = "postgres://private"
	signed, err := trust.Sign(unknown, f.signer, "cax-config+jws")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f.manifestPath, []byte(signed), 0644)
	if _, err = Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
		t.Fatal("unknown private metadata admitted")
	}
	f.write(t, nil, "cax-config+jws")
	for _, path := range []string{filepath.Join(t.TempDir(), "missing"), t.TempDir()} {
		if _, err = Load(path, f.signerPath, "local", f.now); err == nil {
			t.Fatal("missing/nonregular manifest admitted")
		}
	}
	for _, data := range [][]byte{[]byte("not-json"), bytes.Repeat([]byte("x"), 8193)} {
		os.WriteFile(f.signerPath, data, 0644)
		if _, err = Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
			t.Fatal("invalid signer file admitted")
		}
	}
	if _, err = Load(f.manifestPath, filepath.Join(t.TempDir(), "missing"), "local", f.now); err == nil {
		t.Fatal("missing pin admitted")
	}
}

func TestDerivationRejectsSymlinksAndPublicModes(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "gateway")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agency-a.derivation")
	secret := bytes.Repeat([]byte{3}, 32)
	if err := os.WriteFile(path, secret, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadDerivation(root, "agency-a"); err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("valid secret %v", err)
	}
	for _, size := range []int{31, 33} {
		os.WriteFile(path, bytes.Repeat([]byte{3}, size), 0600)
		if _, err := LoadDerivation(root, "agency-a"); err == nil {
			t.Fatalf("secret size%d admitted", size)
		}
	}
	os.WriteFile(path, secret, 0600)
	os.Chmod(path, 0644)
	if _, err := LoadDerivation(root, "agency-a"); err == nil {
		t.Fatal("public derivation secret admitted")
	}
	os.Chmod(path, 0600)
	os.Chmod(dir, 0755)
	if _, err := LoadDerivation(root, "agency-a"); err == nil {
		t.Fatal("public gateway directory admitted")
	}
	os.Chmod(dir, 0700)
	os.Chmod(root, 0755)
	if _, err := LoadDerivation(root, "agency-a"); err == nil {
		t.Fatal("public key root admitted")
	}
	os.Chmod(root, 0700)
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, secret, 0600)
	os.Remove(path)
	os.Symlink(outside, path)
	if _, err := LoadDerivation(root, "agency-a"); err == nil {
		t.Fatal("symlink derivation admitted")
	}
	os.Remove(path)
	os.Remove(dir)
	os.Symlink(filepath.Dir(outside), dir)
	if _, err := LoadDerivation(root, "agency-a"); err == nil {
		t.Fatal("symlink gateway directory admitted")
	}
}

func TestSetupRefusesPartialOrUnsafeDestinationsBeforeReplacingAnything(t *testing.T) {
	for _, which := range []string{"key", "manifest", "env", "symlink", "public-root"} {
		t.Run(which, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "keys")
			manifest := filepath.Join(dir, "config.jws")
			sentinel := []byte("preserve-existing-file")
			target := ""
			switch which {
			case "key":
				os.MkdirAll(filepath.Join(root, "gateway"), 0700)
				target = filepath.Join(root, "gateway", "signing.pem")
			case "manifest":
				target = manifest
			case "env":
				target = filepath.Join(dir, "local.env")
			case "symlink":
				actual := filepath.Join(dir, "actual")
				os.Mkdir(actual, 0700)
				os.Symlink(actual, root)
			case "public-root":
				os.Mkdir(root, 0755)
			}
			if target != "" {
				if err := os.WriteFile(target, sentinel, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := SetupLocal(root, manifest); err == nil {
				t.Fatal("unsafe/partial destination accepted")
			}
			if target != "" {
				after, err := os.ReadFile(target)
				if err != nil || !bytes.Equal(after, sentinel) {
					t.Fatal("existing content overwritten")
				}
			}
			if _, err := os.Lstat(filepath.Join(root, "public", "ca.crt")); !os.IsNotExist(err) {
				t.Fatal("failed preflight wrote CA material")
			}
		})
	}
	if _, err := SetupLocal("", "config.jws"); err == nil {
		t.Fatal("empty key path admitted")
	}
	if _, err := SetupLocal(t.TempDir(), ""); err == nil {
		t.Fatal("empty manifest path admitted")
	}
}

// Arbitrary local path characters must stay data when local.env is sourced.
func TestEnvironmentQuotingPreservesPathsAndUnrelatedFiles(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "keys' $HOME $(printf unsafe)")
	manifest := filepath.Join(dir, "config.jws")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(root, "existing-note")
	if err := os.WriteFile(note, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupLocal(root, manifest); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(note)
	if err != nil || string(after) != "keep me" {
		t.Fatal("unrelated file changed")
	}
	script := `. "$1"; test "$CAX_KEYS_DIR" = "$2" && test "$IDME_SCOPE" = 'openid fixture' && test "${#CAX_OPERATOR_TOKEN_A}" -ge 43 && test "$CAX_OPERATOR_TOKEN_A" != "$CAX_OPERATOR_TOKEN_B"`
	cmd := exec.Command("sh", "-c", script, "local-env-check", filepath.Join(dir, "local.env"), root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("environment could not be sourced safely: %v %s", err, out)
	}
}
