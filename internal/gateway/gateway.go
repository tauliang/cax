// Package gateway owns private upstream identity and process-local federation
// contexts. Its public responses never contain upstream subjects or tokens.
package gateway

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tauliang/cax/api"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/identity"
	"github.com/tauliang/cax/internal/transient"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

const loginLifetime = 5 * time.Minute
const contextLifetime = 60 * time.Minute
const contextIdle = 15 * time.Minute

type Client interface {
	AuthURL(state, nonce, verifier string) string
	Complete(context.Context, string, string, string) (identity.Identity, error)
}

type Agency struct {
	MinIAL, MinAAL, MinFAL int
	ActionRequirements     []federation.ActionRequirement
	ServiceID              string
	InformationResponse    bool
	LifecycleEvents        bool
	Encryption             *rsa.PublicKey
	Derivation             []byte
}
type Options struct {
	MetadataExpiresAt        time.Time
	VerificationContinuation bool
	CSPID                    string
	Client                   Client
	Keys                     trust.Keys
	CAXSigning               *ecdsa.PublicKey
	Agencies                 map[string]Agency
	PortalURL, PublicURL     string
	Now                      func() time.Time
}

type loginTransaction struct {
	Verification           string
	State, Binding, Caller string
	ExpiresAt              time.Time
	Epoch                  uint64
}
type providerTransaction struct {
	Original                       loginTransaction
	CookieBinding, Nonce, Verifier string
}
type completion struct {
	Original loginTransaction
	Identity identity.Identity
}
type privateContext struct {
	Verification      string
	Replacement       string
	ReplacementUntil  time.Time
	ReplacementCaller string
	Consents          map[string]federation.ConsentUpdate
	Identity          identity.Identity
	ExpiresAt         time.Time
}
type agencyContext struct {
	ContextHandle, AgencyID, ServiceID, ConsentID string
	Generation                                    uint64
}

type Gateway struct {
	validator            *api.Validator
	opts                 Options
	transactions         *transient.Store[loginTransaction]
	providerTransactions *transient.Store[providerTransaction]
	completions          *transient.Store[completion]
	contexts             *transient.Store[privateContext]
	verifications        *transient.Store[verification]
	agencySessions       *transient.Store[agencyContext]
	resetMu              sync.Mutex
	epoch                atomic.Uint64
	instanceID           string
	retiredInstances     map[string]struct{}
}

// New validates the fixed deployment boundaries. A nil provider client permits
// startup diagnostics but leaves readiness and authentication unavailable.
func New(opts Options) (*Gateway, error) {
	if opts.CSPID == "" {
		opts.CSPID = "idme"
	}
	if opts.CSPID != "idme" && opts.CSPID != "logingov" && opts.CSPID != "synthetic" {
		return nil, errors.New("gateway: invalid provider")
	}

	if opts.Client != nil {
		value := reflect.ValueOf(opts.Client)
		if value.Kind() == reflect.Pointer && value.IsNil() {
			opts.Client = nil
		}
	}
	portal, err := origin(opts.PortalURL)
	if err != nil {
		return nil, err
	}
	public, err := origin(opts.PublicURL)
	if err != nil {
		return nil, err
	}
	opts.PortalURL, opts.PublicURL = portal, public
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if _, err := trust.Sign(struct{}{}, opts.Keys.Signing, "cax-config+jws"); err != nil {
		return nil, errors.New("gateway: invalid signing key")
	}
	pub := opts.CAXSigning
	if pub == nil || pub.Curve != elliptic.P256() || pub.X == nil || pub.Y == nil || !pub.Curve.IsOnCurve(pub.X, pub.Y) {
		return nil, errors.New("gateway: invalid CAX signing key")
	}
	if len(opts.Agencies) == 0 {
		return nil, errors.New("gateway: no configured agencies")
	}
	agencies := make(map[string]Agency, len(opts.Agencies))
	for id, agency := range opts.Agencies {
		if transport.AgencySuffix(id) == "" || agency.ServiceID == "" || len(agency.Derivation) < 32 || agency.Encryption == nil || agency.Encryption.N == nil || agency.Encryption.N.BitLen() < 2048 || agency.Encryption.N.BitLen() > 8192 || agency.Encryption.E < 65537 || agency.Encryption.E%2 == 0 {
			return nil, errors.New("gateway: invalid agency configuration")
		}
		agency.ActionRequirements = slices.Clone(agency.ActionRequirements)
		for i, rule := range agency.ActionRequirements {
			if !rule.Valid() || (rule.Version == "2.0.0" && !opts.VerificationContinuation) {
				return nil, errors.New("gateway: unnegotiated verification policy")
			}
			agency.ActionRequirements[i].AcceptedCSPs = slices.Clone(rule.AcceptedCSPs)
		}
		agency.Derivation = bytes.Clone(agency.Derivation)
		agencies[id] = agency
	}
	opts.Agencies = agencies
	loginOpts := transient.Options{Capacity: 10000, Lifetime: loginLifetime, Now: opts.Now}
	validator, err := api.NewInternalValidator()
	if err != nil {
		return nil, err
	}
	return &Gateway{validator: validator, opts: opts, transactions: transient.New[loginTransaction](loginOpts), providerTransactions: transient.New[providerTransaction](loginOpts), completions: transient.New[completion](loginOpts), verifications: transient.New[verification](loginOpts), contexts: transient.New[privateContext](transient.Options{Capacity: 10000, Idle: contextIdle, Lifetime: contextLifetime, Now: opts.Now}), agencySessions: transient.New[agencyContext](transient.Options{Capacity: 20000, Lifetime: contextLifetime, Now: opts.Now}), retiredInstances: make(map[string]struct{})}, nil
}

func origin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return "", errors.New("gateway: invalid public origin")
	}
	return strings.TrimRight(raw, "/"), nil
}

func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		transport.JSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if g.opts.Client == nil {
			transport.Error(w, 503, "unavailable", "Authentication is unavailable.")
			return
		}
		transport.JSON(w, 200, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("POST /internal/v2/verifications", g.beginVerification)
	mux.HandleFunc("POST /internal/v2/verifications/complete", g.completeVerification)
	mux.HandleFunc("POST /internal/v2/verifications/recover", g.recoverVerification)
	mux.HandleFunc("POST /internal/v1/login-transactions", g.startTransaction)
	mux.HandleFunc("GET /auth/start", g.startAuthentication)
	mux.HandleFunc("GET /auth/"+g.opts.CSPID+"/callback", g.callback)
	mux.HandleFunc("POST /internal/v1/redeem", g.redeem)
	mux.HandleFunc("POST /internal/v1/assertions", g.assertion)
	mux.HandleFunc("POST /internal/v1/logout", g.logout)
	mux.HandleFunc("POST /internal/v1/reset-contexts", g.resetContexts)
	mux.HandleFunc("POST /internal/v1/context-status", g.contextStatus)
	mux.HandleFunc("POST /internal/v1/consents", g.consentUpdate)
	return transport.Secure(mux)
}

func opaque() string {
	var value [32]byte
	_, _ = rand.Read(value[:])
	return base64.RawURLEncoding.EncodeToString(value[:])
}
func binding(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func equal(a, b string) bool    { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func bounded(value string) bool { return value != "" && len(value) <= 512 }

func caxCaller(w http.ResponseWriter, r *http.Request) (string, bool) {
	thumb, err := transport.Caller(r, "cax")
	if err != nil {
		transport.Error(w, 403, "forbidden", "Not authorized.")
		return "", false
	}
	return thumb, true
}

func invalidLogin(w http.ResponseWriter) {
	transport.Error(w, 400, "invalid_login", "The sign-in transaction is invalid or expired.")
}
func unavailable(w http.ResponseWriter) {
	transport.Error(w, 503, "unavailable", "The service is temporarily unavailable.")
}

// GatewaySession carries only an opaque context and expiry. Its
// expiry is absolute; the gateway independently enforces sliding idle expiry.
func sessionResponse(handle string, ctx privateContext) federation.GatewaySession {
	return federation.GatewaySession{ContextHandle: handle, ExpiresAt: ctx.ExpiresAt}
}
