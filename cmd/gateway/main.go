// gateway runs the private identity gateway with signed deployment metadata.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/gateway"
	"github.com/tauliang/cax/internal/idme"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/runtimeapp"
	"github.com/tauliang/cax/internal/synthetic"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

// Build constructs the real provider adapter and both listeners. It reads only
// gateway private material, agency derivation roots, and signed public keys.
func Build(ctx context.Context, settings runtimeapp.Settings, getenv func(string) string) ([]runtimeapp.Listener, error) {
	m := settings.Manifest
	if !time.Now().Before(m.ExpiresAt) {
		return nil, errors.New("gateway runtime: configuration expired")
	}
	keys, err := trust.LoadKeys(filepath.Join(settings.KeysDir, "gateway"))
	if err != nil {
		return nil, errors.New("gateway runtime: private keys unavailable")
	}
	identity, err := transport.LoadIdentity(settings.KeysDir, "gateway")
	if err != nil {
		return nil, errors.New("gateway runtime: service identity unavailable")
	}
	gatewaySigning, ok := m.GatewaySigning.Key.(*ecdsa.PublicKey)
	if !ok || gatewaySigning == nil || !keys.Signing.PublicKey.Equal(gatewaySigning) {
		return nil, errors.New("gateway runtime: signing key does not match signed configuration")
	}
	caxSigning, ok := m.CAXSigning.Key.(*ecdsa.PublicKey)
	if !ok || caxSigning == nil {
		return nil, errors.New("gateway runtime: invalid CAX signing key")
	}
	agencies := make(map[string]gateway.Agency, len(m.Agencies))
	for _, agency := range m.Agencies {
		encryption, ok := agency.Encryption.Key.(*rsa.PublicKey)
		if !ok || encryption == nil {
			return nil, errors.New("gateway runtime: invalid agency encryption key")
		}
		derivation, err := deployment.LoadDerivation(settings.KeysDir, agency.ID)
		if err != nil {
			return nil, errors.New("gateway runtime: agency derivation key unavailable")
		}
		agencies[agency.ID] = gateway.Agency{LifecycleEvents: slices.Contains(m.FederationCapabilities, "lifecycle_events_v1"), MinIAL: agency.MinIAL, MinAAL: agency.MinAAL, MinFAL: agency.MinFAL, ActionRequirements: agency.ActionRequirements, ServiceID: agency.ServiceID, Encryption: encryption, Derivation: derivation, InformationResponse: slices.Contains(m.FederationCapabilities, "information_response_v1")}
	}
	allow := getenv("CAX_ALLOW_FIXTURE")
	if allow != "" && allow != "true" && allow != "false" {
		return nil, errors.New("gateway runtime: fixture opt-in must be explicit")
	}
	profile := getenv("CAX_SYNTHETIC_PROFILE")
	if m.CSPID != "synthetic" && (profile != "" || m.SyntheticProfile != "" || m.SyntheticIssuer != "") {
		return nil, errors.New("gateway runtime: synthetic controls forbidden")
	}
	observeClaims, err := claimReportObserver(m, allow, getenv("LOGIN_GOV_CLAIM_REPORT_DIR"))
	if err != nil {
		return nil, err
	}
	var provider gateway.Client
	if m.CSPID == "logingov" {
		if m.Upstream == nil {
			return nil, errors.New("gateway runtime: Login.gov configuration missing")
		}
		u := m.Upstream
		key, err := logingov.LoadSigningKey(getenv("LOGIN_GOV_PRIVATE_KEY_FILE"))
		if err != nil {
			return nil, errors.New("gateway runtime: Login.gov signing key unavailable")
		}
		adapter, err := logingov.New(ctx, logingov.Config{ClientCertificate: u.ClientCertificate, Mode: m.Mode, Issuer: u.Issuer, ClientID: u.ClientID, RedirectURI: u.RedirectURI, Scope: u.Scope, ACRValues: u.ACRValues, AllowFixture: allow == "true", ObserveClaims: observeClaims}, key)
		if err != nil {
			return nil, errors.New("gateway runtime: Login.gov configuration or discovery unavailable")
		}
		provider = adapter
	} else if m.CSPID == "synthetic" {
		if profile != m.SyntheticProfile || !config.ValidSynthetic(m.Mode, m.SyntheticIssuer, profile, allow == "true") {
			return nil, errors.New("gateway runtime: invalid synthetic profile")
		}
		adapter, err := synthetic.New(ctx, config.Config{Mode: m.Mode, PublicURL: m.PortalURL, GatewayURL: m.GatewayPublicURL, Issuer: m.SyntheticIssuer, SyntheticProfile: profile, ClientID: getenv("IDME_CLIENT_ID"), ClientSecret: getenv("IDME_CLIENT_SECRET"), Scope: getenv("IDME_SCOPE"), AllowFixture: allow == "true"})
		if err != nil {
			return nil, errors.New("gateway runtime: synthetic discovery unavailable")
		}
		provider = adapter
	} else if m.CSPID == "idme" {
		upstream := config.Config{Mode: m.Mode, PublicURL: m.PortalURL, GatewayURL: m.GatewayPublicURL, Issuer: m.IDMEIssuer, ClientID: getenv("IDME_CLIENT_ID"), ClientSecret: getenv("IDME_CLIENT_SECRET"), Scope: getenv("IDME_SCOPE"), AllowFixture: allow == "true"}
		if err := config.Validate(upstream); err != nil {
			return nil, errors.New("gateway runtime: invalid ID.me configuration")
		}
		adapter, err := idme.New(ctx, upstream)
		if err != nil {
			return nil, errors.New("gateway runtime: provider discovery unavailable")
		}
		provider = adapter
	} else {
		return nil, errors.New("gateway runtime: unsupported provider")
	}
	service, err := gateway.New(gateway.Options{MetadataExpiresAt: m.ExpiresAt, VerificationContinuation: slices.Contains(m.FederationCapabilities, "verification_continuation_v1"), CSPID: m.CSPID, Client: provider, Keys: keys, CAXSigning: caxSigning, Agencies: agencies, PortalURL: m.PortalURL, PublicURL: m.GatewayPublicURL})
	if err != nil {
		return nil, errors.New("gateway runtime: invalid service configuration")
	}
	return listenerPlan(settings, identity, service.Handler())
}

func listenerPlan(settings runtimeapp.Settings, identity transport.Identity, handler http.Handler) ([]runtimeapp.Listener, error) {
	m := settings.Manifest
	public, err := runtimeapp.Address(m.GatewayPublicURL, m.Mode)
	if err != nil {
		return nil, errors.New("gateway runtime: invalid public listener")
	}
	internal, err := runtimeapp.Address(m.GatewayInternalURL, m.Mode)
	if err != nil {
		return nil, errors.New("gateway runtime: invalid internal listener")
	}
	publicURL, _ := url.Parse(m.GatewayPublicURL)
	internalURL, _ := url.Parse(m.GatewayInternalURL)
	if internalURL.Scheme != "https" {
		return nil, errors.New("gateway runtime: internal TLS required")
	}
	var publicTLS *tls.Config
	if publicURL.Scheme == "https" {
		publicTLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{identity.Certificate}, ClientAuth: tls.NoClientCert}
	}
	fresh := transport.Secure(runtimeapp.Fresh(handler, m.ExpiresAt, time.Now))
	return []runtimeapp.Listener{{Addr: public, Handler: fresh, TLS: publicTLS}, {Addr: internal, Handler: fresh, TLS: identity.ServerTLS()}}, nil
}

func run(ctx context.Context, getenv func(string) string) error {
	settings, err := runtimeapp.Load(getenv)
	if err != nil {
		return err
	}
	listeners, err := Build(ctx, settings, getenv)
	if err != nil {
		return err
	}
	return runtimeapp.Run(ctx, listeners)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "Gateway failed:", err)
		os.Exit(1)
	}
}
