package conformance

import (
	"context"
	"crypto/ecdsa"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/agencyhttp"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

// Host is only linked by the example and kit, never by ordinary deployment.
// Its separate control listener can change business time, never security time.
type Host struct {
	Config         Config
	Store          *agency.Store
	servers        []*httptest.Server
	businessOffset atomic.Int64
	active         atomic.Bool
	fault          atomic.Bool
	handler        atomic.Pointer[agencyhttp.Server]
	keys, gateway  trust.Keys
	options        agencyhttp.Options
}

func serve(identity transport.Identity, handler http.Handler) *httptest.Server {
	s := httptest.NewUnstartedServer(handler)
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.TLS = identity.ServerTLS()
	s.StartTLS()
	return s
}
func StartHost(ctx context.Context, root, dsn, profile string) (_ *Host, err error) {
	if !slices.Contains(Profiles, profile) {
		return nil, errors.New("unknown synthetic profile")
	}
	if err = ownedHostDatabase(ctx, dsn); err != nil {
		return nil, err
	}
	if err = os.Mkdir(root, 0700); err != nil {
		return nil, err
	}
	h := &Host{}
	defer func() {
		if err != nil {
			h.Close()
		}
	}()
	pki := filepath.Join(root, "pki")
	if err = transport.Provision(pki); err != nil {
		return nil, err
	}
	h.keys, err = trust.NewKeys()
	if err != nil {
		return nil, err
	}
	h.gateway, err = trust.NewKeys()
	if err != nil {
		return nil, err
	}
	if err = trust.WriteKeys(filepath.Join(root, "gateway"), h.gateway); err != nil {
		return nil, err
	}
	id, err := transport.LoadIdentity(pki, profileAgency(profile))
	if err != nil {
		return nil, err
	}
	gwID, err := transport.LoadIdentity(pki, "gateway")
	if err != nil {
		return nil, err
	}
	provider := "synthetic"
	if profile == "logingov-fixture" {
		provider = "logingov"
	}
	if profile == "idme-fixture" {
		provider = "idme"
	}
	h.Config = Config{Version: "1.0.0", Profile: profile, Provider: provider, Agency: profileAgency(profile), Service: profile, PKI: pki, GatewayKeys: filepath.Join(root, "gateway"), Signing: jose.JSONWebKey{Key: &h.keys.Signing.PublicKey}, Encryption: jose.JSONWebKey{Key: &h.keys.Encryption.PublicKey}, OperatorToken: token(), RunID: token(), Required: slices.Clone(Required)}
	opts := agency.Options{AgencyID: profileAgency(profile), CSPID: provider, PolicyVersion: "conformance-" + profile + "-v1", AllowSyntheticEvidence: provider == "synthetic", AllowSyntheticBusinessClock: true, BusinessNow: func() time.Time { return time.Now().Add(time.Duration(h.businessOffset.Load())) }}
	for _, action := range []string{"view_status", "request_access", "cancel_request", "launch", "information_handoff"} {
		r := federation.ActionRequirement{Version: "1.0.0", Action: action, AcceptedCSPs: []string{provider}, VerificationCapability: "none"}
		if profile == "retirement" && action == "launch" {
			r.Version = "2.0.0"
			r.AAL = 2
			r.MaxAuthAgeSeconds = 60
			r.VerificationCapability = "provider_continuation"
		}
		opts.ActionRequirements = append(opts.ActionRequirements, r)
	}
	h.Store, err = agency.NewStoreWithOptions(ctx, dsn, h.Config.Service, opts)
	if err != nil {
		return nil, err
	}
	h.active.Store(true)
	gw := serve(gwID, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, e := transport.Caller(r, h.Config.Agency); e != nil {
			http.Error(w, "forbidden", 403)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/internal/v1/context-status" {
			http.NotFound(w, r)
			return
		}
		var in federation.AgencySessionRequest
		if !transport.Decode(w, r, &in) {
			return
		}
		if h.fault.Load() {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
		transport.JSON(w, 200, federation.ContextStatus{Active: h.active.Load()})
	}))
	h.servers = append(h.servers, gw)
	adapter := serve(id, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/cax-adapter" {
			if _, e := transport.Caller(r, "cax"); e != nil {
				http.Error(w, "forbidden", 403)
				return
			}
			m := Metadata{Version: "1.0.0", Agency: h.Config.Agency, Service: h.Config.Service, Endpoint: h.Config.Endpoint, Versions: []string{"v1", "v2", "information_response_v1", "timed_grants_v1", "lifecycle_events_v1"}, Capabilities: Required, ExpiresAt: time.Now().Add(time.Minute)}
			signed, e := trust.Sign(m, h.keys.Signing, "cax-adapter-metadata+jws")
			if e != nil {
				http.Error(w, "unavailable", 503)
				return
			}
			transport.JSON(w, 200, federation.Envelope{Payload: signed})
			return
		}
		if s := h.handler.Load(); s != nil {
			s.Handler().ServeHTTP(w, r)
		} else {
			http.Error(w, "unavailable", 503)
		}
	}))
	h.servers = append(h.servers, adapter)
	h.Config.Endpoint = adapter.URL
	client := id.Client("gateway")
	client.Timeout = 500 * time.Millisecond
	h.options = agencyhttp.Options{Store: h.Store, ID: h.Config.Agency, ServiceID: h.Config.Service, PublicURL: adapter.URL, PortalURL: "https://127.0.0.1:1", GatewayURL: gw.URL, Keys: h.keys, GatewaySigning: &h.gateway.Signing.PublicKey, GatewayClient: client, OperatorToken: h.Config.OperatorToken, CSPID: provider, LifecycleEvents: true, TimedGrants: true, InformationResponse: true}
	server, e := agencyhttp.New(h.options)
	if e != nil {
		return nil, e
	}
	h.handler.Store(server)
	control := serve(id, http.HandlerFunc(h.control))
	h.servers = append(h.servers, control)
	h.Config.ControlURL = control.URL
	b, e := json.MarshalIndent(h.Config, "", "  ")
	if e != nil {
		return nil, e
	}
	err = os.WriteFile(filepath.Join(root, "config.json"), b, 0600)
	return h, err
}
func (h *Host) Close() {
	for i := len(h.servers) - 1; i >= 0; i-- {
		h.servers[i].Close()
	}
	if h.Store != nil {
		h.Store.Close()
	}
}

type Control struct {
	Operation string           `json:"operation"`
	RequestID string           `json:"request_id,omitempty"`
	Version   int64            `json:"version,omitempty"`
	Key       string           `json:"key,omitempty"`
	Seconds   int64            `json:"seconds,omitempty"`
	Signing   *jose.JSONWebKey `json:"signing,omitempty"`
}

func (h *Host) control(w http.ResponseWriter, r *http.Request) {
	if _, e := transport.Caller(r, "operator"); e != nil || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.Config.OperatorToken)) != 1 {
		http.Error(w, "forbidden", 403)
		return
	}
	if r.Method != "POST" || r.URL.Path != "/control" {
		http.NotFound(w, r)
		return
	}
	var in Control
	if !transport.Decode(w, r, &in) {
		return
	}
	switch in.Operation {
	case "business-offset":
		if in.Seconds < 0 || in.Seconds > 86400 {
			http.Error(w, "invalid", 400)
			return
		}
		h.businessOffset.Store(int64(time.Duration(in.Seconds) * time.Second))
	case "withdraw":
		h.active.Store(false)
	case "restore":
		h.active.Store(true)
		h.fault.Store(false)
		h.businessOffset.Store(0)
	case "timeout":
		h.fault.Store(true)
	case "gateway-key":
		if in.Signing == nil || !in.Signing.IsPublic() {
			http.Error(w, "invalid", 400)
			return
		}
		key, ok := in.Signing.Key.(*ecdsa.PublicKey)
		if !ok {
			http.Error(w, "invalid", 400)
			return
		}
		opts := h.options
		opts.GatewaySigning = key
		s, e := agencyhttp.New(opts)
		if e != nil {
			http.Error(w, "invalid", 400)
			return
		}
		h.handler.Store(s)
	case "request-information":
		p, e := h.Store.OperatorServicePrincipal(r.Context())
		if e != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		_, e = h.Store.TransitionRequest(r.Context(), p, in.RequestID, in.Version, in.Key, agency.ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"})
		if e != nil {
			http.Error(w, "invalid", 400)
			return
		}
	case "events":
		events, e := h.Store.PendingEvents(r.Context(), 100)
		if e != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		out := []string{}
		for _, event := range events {
			signed, e := trust.Sign(event, h.keys.Signing, "cax-lifecycle+jws")
			if e != nil {
				http.Error(w, "unavailable", 503)
				return
			}
			out = append(out, signed)
		}
		transport.JSON(w, 200, out)
		return
	default:
		http.Error(w, "invalid", 400)
		return
	}
	transport.JSON(w, 200, map[string]bool{"ok": true})
}

func ownedHostDatabase(ctx context.Context, dsn string) error {
	u, e := url.Parse(dsn)
	pgdata := os.Getenv("CAX_CONFORMANCE_PGDATA")
	if e != nil || u.Scheme != "postgres" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() || !strings.HasPrefix(u.Path, "/cax_kit_") || pgdata == "" {
		return errors.New("owned synthetic profile database required")
	}
	connection, e := pgx.Connect(ctx, dsn)
	if e != nil {
		return errors.New("owned synthetic profile database unavailable")
	}
	defer connection.Close(context.Background())
	var data, owner, mark string
	e = connection.QueryRow(ctx, "SELECT current_setting('data_directory'),current_user,COALESCE(shobj_description(oid,'pg_database'),'') FROM pg_database WHERE datname=current_database()").Scan(&data, &owner, &mark)
	if e != nil || filepath.Clean(data) != filepath.Clean(pgdata) || owner != strings.TrimPrefix(u.Path, "/")+"_owner" || !strings.HasPrefix(mark, "cax-conformance:") {
		return errors.New("synthetic profile ownership rejected")
	}
	return nil
}
