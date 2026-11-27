package main

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/portal"
	"github.com/tauliang/cax/internal/runtimeapp"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

// Metrics are available only on an explicitly enabled, signed local fixture.
func fixtureMetricsAllowed(m deployment.Manifest, getenv func(string) string) bool {
	if getenv("CAX_PERFORMANCE_METRICS") != "true" || getenv("CAX_ALLOW_FIXTURE") != "true" || m.Mode != "local" || !slices.Contains(m.FederationCapabilities, "lifecycle_events_v1") {
		return false
	}
	issuer := ""
	switch m.CSPID {
	case "logingov":
		if m.Upstream != nil {
			issuer = m.Upstream.Issuer
		}
	case "idme":
		issuer = m.IDMEIssuer
	case "synthetic":
		issuer = m.SyntheticIssuer
	default:
		return false
	}
	u, err := url.Parse(issuer)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || (ip != nil && ip.IsLoopback())
}

func build(s runtimeapp.Settings, getenv func(string) string) ([]runtimeapp.Listener, error) {
	keys, err := trust.LoadKeys(filepath.Join(s.KeysDir, "cax"))
	if err != nil {
		return nil, errors.New("CAX signing keys unavailable")
	}
	pinned, ok := s.Manifest.CAXSigning.Key.(*ecdsa.PublicKey)
	if !ok || !keys.Signing.PublicKey.Equal(pinned) {
		return nil, errors.New("CAX signing identity mismatch")
	}
	identity, err := transport.LoadIdentity(s.KeysDir, "cax")
	if err != nil {
		return nil, errors.New("CAX service identity unavailable")
	}
	routes := map[string]portal.Agency{}
	for _, a := range s.Manifest.Agencies {
		key, ok := a.Signing.Key.(*ecdsa.PublicKey)
		if !ok {
			return nil, errors.New("invalid agency signing identity")
		}
		routes[a.ServiceID] = portal.Agency{ID: a.ID, ServiceID: a.ServiceID, PublicURL: a.PublicURL, InternalURL: a.InternalURL, Signing: key}
	}
	web := getenv("CAX_WEB_DIR")
	if web == "" {
		web = "web/dist"
	}
	v2 := false
	for _, capability := range s.Manifest.FederationCapabilities {
		if capability == "v2" {
			v2 = true
		}
	}
	metrics := fixtureMetricsAllowed(s.Manifest, getenv)
	if getenv("CAX_PERFORMANCE_METRICS") == "true" && !metrics {
		return nil, errors.New("performance metrics require an explicit local fixture")
	}
	p, err := portal.New(portal.Options{PerformanceMetrics: metrics, LifecycleEvents: slices.Contains(s.Manifest.FederationCapabilities, "lifecycle_events_v1"), VerificationContinuation: slices.Contains(s.Manifest.FederationCapabilities, "verification_continuation_v1"), FederationV2: v2, TimedGrants: slices.Contains(s.Manifest.FederationCapabilities, "timed_grants_v1"), InformationResponse: slices.Contains(s.Manifest.FederationCapabilities, "information_response_v1"), CSPID: s.Manifest.CSPID, Keys: keys, Identity: identity, GatewayURL: s.Manifest.GatewayInternalURL, GatewayPublicURL: s.Manifest.GatewayPublicURL, PortalURL: s.Manifest.PortalURL, Agencies: routes, Catalog: s.Manifest.Catalog, WebDir: web, ValidUntil: s.Manifest.ExpiresAt})
	if err != nil {
		return nil, errors.New("CAX routing configuration unavailable")
	}
	addr, err := runtimeapp.Address(s.Manifest.PortalURL, s.Manifest.Mode)
	if err != nil {
		return nil, err
	}
	listener := runtimeapp.Listener{Addr: addr, Handler: runtimeapp.Fresh(p.Handler(), s.Manifest.ExpiresAt, nil), Start: p.Bootstrap}
	if strings.HasPrefix(s.Manifest.PortalURL, "https://") {
		listener.TLS = identity.ServerTLS()
	}
	listeners := []runtimeapp.Listener{listener}
	if slices.Contains(s.Manifest.FederationCapabilities, "lifecycle_events_v1") {
		internal, err := runtimeapp.Address(s.Manifest.CAXInternalURL, s.Manifest.Mode)
		if err != nil {
			return nil, err
		}
		listeners = append(listeners, runtimeapp.Listener{Addr: internal, Handler: runtimeapp.Fresh(p.EventHandler(), s.Manifest.ExpiresAt, nil), TLS: identity.ServerTLS()})
	}
	return listeners, nil
}
func run(ctx context.Context, getenv func(string) string) error {
	s, err := runtimeapp.Load(getenv)
	if err != nil {
		return err
	}
	listeners, err := build(s, getenv)
	if err != nil {
		return err
	}
	return runtimeapp.Run(ctx, listeners)
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "CAX stopped:", err)
		os.Exit(1)
	}
}
