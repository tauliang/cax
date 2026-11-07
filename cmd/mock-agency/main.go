// mock-agency runs one visibly simulated agency with isolated credentials.
package main

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/agencyhttp"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/runtimeapp"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

var errConfig = errors.New("agency configuration rejected")

func samePublic(key any, expected jose.JSONWebKey) bool {
	actual := jose.JSONWebKey{Key: key}
	a, err := actual.Thumbprint(crypto.SHA256)
	if err != nil {
		return false
	}
	b, err := expected.Thumbprint(crypto.SHA256)
	return err == nil && string(a) == string(b)
}

func build(getenv func(string) string) ([]runtimeapp.Listener, func(), error) {
	settings, err := runtimeapp.Load(getenv)
	if err != nil {
		return nil, nil, errConfig
	}
	id := getenv("CAX_AGENCY_ID")
	suffix := transport.AgencySuffix(id)
	if suffix == "" {
		return nil, nil, errConfig
	}
	var metadata deployment.Agency
	for _, a := range settings.Manifest.Agencies {
		if a.ID == id {
			metadata = a
			break
		}
	}
	if metadata.ID == "" {
		return nil, nil, errConfig
	}
	keys, err := trust.LoadKeys(filepath.Join(settings.KeysDir, id))
	if err != nil {
		return nil, nil, errConfig
	}
	if !samePublic(&keys.Signing.PublicKey, metadata.Signing) || !samePublic(&keys.Encryption.PublicKey, metadata.Encryption) {
		return nil, nil, errConfig
	}
	identity, err := transport.LoadIdentity(settings.KeysDir, id)
	if err != nil {
		return nil, nil, errConfig
	}
	dsn, token := getenv("CAX_AGENCY_"+suffix+"_DSN"), getenv("CAX_OPERATOR_TOKEN_"+suffix)
	if strings.TrimSpace(dsn) == "" || len(token) < 32 {
		return nil, nil, errConfig
	}
	publicAddr, err := runtimeapp.Address(metadata.PublicURL, settings.Manifest.Mode)
	if err != nil {
		return nil, nil, errConfig
	}
	internalAddr, err := runtimeapp.Address(metadata.InternalURL, settings.Manifest.Mode)
	if err != nil {
		return nil, nil, errConfig
	}
	var scenario *agencyhttp.ScenarioControl
	if marker := getenv("CAX_LOCAL_PROJECT_FILE"); marker != "" {
		project, e := deployment.LoadLocalProject(marker, getenv("CAX_CONFIG_FILE"), getenv("CAX_CONFIG_SIGNER"))
		if e != nil {
			return nil, nil, errConfig
		}
		scenario, e = agencyhttp.NewScenarioControl(settings.Manifest, project, id, token)
		if e != nil {
			return nil, nil, errConfig
		}
	}
	options := agency.Options{AllowSyntheticEvidence: settings.Manifest.Mode == "local" && settings.Manifest.CSPID == "synthetic" && settings.Manifest.SyntheticProfile == "synthetic-validated-v1", AgencyID: id, PolicyVersion: "demo-policy-v1", MinIAL: metadata.MinIAL, MinAAL: metadata.MinAAL, MinFAL: metadata.MinFAL, CSPID: settings.Manifest.CSPID, ActionRequirements: metadata.ActionRequirements}
	if scenario != nil && scenario.Fixture() {
		options.AllowSyntheticBusinessClock = true
		options.BusinessNow = scenario.BusinessNow
	}
	store, err := agency.NewStoreWithOptions(context.Background(), dsn, metadata.ServiceID, options)
	if err != nil {
		return nil, nil, errConfig
	}
	server, err := agencyhttp.New(agencyhttp.Options{RejectFixtureEnrollment: settings.Manifest.CSPID == "logingov" && settings.Manifest.Upstream != nil && settings.Manifest.Upstream.Issuer == logingov.SandboxIssuer, LifecycleEvents: slices.Contains(settings.Manifest.FederationCapabilities, "lifecycle_events_v1"), CSPID: settings.Manifest.CSPID, TimedGrants: slices.Contains(settings.Manifest.FederationCapabilities, "timed_grants_v1"), InformationResponse: slices.Contains(settings.Manifest.FederationCapabilities, "information_response_v1"), Store: store, ID: id, ServiceID: metadata.ServiceID, PublicURL: metadata.PublicURL, PortalURL: settings.Manifest.PortalURL, GatewayURL: settings.Manifest.GatewayInternalURL, Keys: keys, GatewaySigning: settings.Manifest.GatewaySigning.Key.(*ecdsa.PublicKey), GatewayClient: identity.Client("gateway"), OperatorToken: token})
	if err != nil {
		store.Close()
		return nil, nil, errConfig
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /support", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<!doctype html><html lang=\"en\"><meta charset=\"utf-8\"><title>Simulated agency support</title><main><h1>Demo support</h1><p>This simulated agency uses synthetic records only. Contact the demo operator for access requests or corrections.</p></main></html>")
	})
	mux.Handle("/", server.Handler())
	handler := transport.Secure(runtimeapp.Fresh(mux, settings.Manifest.ExpiresAt, time.Now))
	var publicTLS *tls.Config
	if strings.HasPrefix(metadata.PublicURL, "https://") {
		publicTLS = identity.ServerTLS()
	}
	listeners := []runtimeapp.Listener{{Addr: publicAddr, Handler: handler, TLS: publicTLS}, {Addr: internalAddr, Handler: handler, TLS: identity.ServerTLS()}}
	if metadata.ReviewerURL != "" {
		reviewerAddr, e := runtimeapp.Address(metadata.ReviewerURL, settings.Manifest.Mode)
		if e != nil {
			store.Close()
			return nil, nil, errConfig
		}
		for _, item := range []struct{ file, role string }{{"reviewer.json", "reviewer"}, {"reviewer-admin.json", "agency-admin"}} {
			credentialPath := filepath.Join(settings.KeysDir, id, item.file)
			info, e := os.Lstat(credentialPath)
			if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
				store.Close()
				return nil, nil, errConfig
			}
			data, e := os.ReadFile(credentialPath)
			if e != nil {
				store.Close()
				return nil, nil, errConfig
			}
			var credential struct {
				ID       string `json:"id"`
				Password string `json:"password"`
				Source   string `json:"source"`
			}
			if json.Unmarshal(data, &credential) != nil || (credential.Source != "seeded-local" && credential.Source != "agency") || (settings.Manifest.Mode == "staging" && credential.Source != "agency") {
				store.Close()
				return nil, nil, errConfig
			}
			if e = store.ProvisionReviewer(context.Background(), agency.ReviewerPrincipal{ID: credential.ID, AgencyID: id, Roles: []string{item.role}}, credential.Password, credential.Source == "seeded-local"); e != nil {
				store.Close()
				return nil, nil, errConfig
			}
		}
		reviewerMux := http.NewServeMux()
		reviewerMux.Handle("/api/reviewer/", agencyhttp.NewReviewerHandler(store, metadata.ReviewerURL, settings.Manifest.Mode == "staging", time.Now, slices.Contains(settings.Manifest.FederationCapabilities, "information_response_v1")))
		webDir := getenv("CAX_REVIEWER_WEB_DIR")
		if webDir == "" {
			webDir = "agency-web/dist"
		}
		reviewerMux.Handle("/", http.FileServer(http.Dir(webDir)))
		var reviewerTLS *tls.Config
		if strings.HasPrefix(metadata.ReviewerURL, "https://") {
			reviewerTLS = identity.ServerTLS()
		}
		listeners = append(listeners, runtimeapp.Listener{Addr: reviewerAddr, Handler: transport.Secure(runtimeapp.Fresh(reviewerMux, settings.Manifest.ExpiresAt, time.Now)), TLS: reviewerTLS})
	}
	private := http.NewServeMux()
	internalHandler := http.Handler(handler)
	if scenario != nil {
		private.Handle("/operator/scenarios/v1/", scenario.Handler(store))
		internalHandler = scenario.Wrap(handler)
	}
	if slices.Contains(settings.Manifest.FederationCapabilities, "lifecycle_events_v1") {
		deliveryClient := identity.Client("cax")
		if scenario != nil {
			deliveryClient.Transport = scenario.DeliveryTransport(deliveryClient.Transport)
		}
		listeners[1].Start = func(ctx context.Context) error {
			return store.RunDelivery(ctx, agency.DeliveryOptions{URL: settings.Manifest.CAXInternalURL, Client: deliveryClient, Signing: keys.Signing, ValidUntil: settings.Manifest.ExpiresAt})
		}
		// Metrics are served only on the internal mTLS listener to the CAX role.
		private.HandleFunc("GET /internal/v1/delivery-metrics", func(w http.ResponseWriter, r *http.Request) {
			if _, err := transport.Caller(r, "cax"); err != nil {
				transport.Error(w, 403, "forbidden", "Not authorized.")
				return
			}
			transport.JSON(w, 200, store.DeliveryMetrics())
		})
	}
	private.Handle("/", internalHandler)
	listeners[1].Handler = transport.Secure(runtimeapp.Fresh(private, settings.Manifest.ExpiresAt, time.Now))
	return listeners, store.Close, nil
}

func run(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("mock-agency", flag.ContinueOnError)
	flags.SetOutput(errOut)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(errOut, "Unexpected positional arguments.")
		return 2
	}
	listeners, close, err := build(getenv)
	if err != nil {
		fmt.Fprintln(errOut, "Agency configuration rejected.")
		return 1
	}
	defer close()
	fmt.Fprintln(out, "Simulated agency configured.")
	if err = runtimeapp.Run(ctx, listeners); err != nil {
		fmt.Fprintln(errOut, "Simulated agency listener failed.")
		return 1
	}
	return 0
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
