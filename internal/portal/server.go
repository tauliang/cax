// Package portal implements CAX's session-only browser backend. Upstream
// identity and agency account subjects never enter this process's data model.
package portal

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tauliang/cax/api"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transient"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
	"golang.org/x/sync/singleflight"
)

type Agency struct {
	ID, ServiceID, PublicURL, InternalURL string
	Signing                               *ecdsa.PublicKey
}
type Options struct {
	LifecycleEvents                         bool
	PerformanceMetrics                      bool
	CSPID                                   string
	VerificationContinuation                bool
	FederationV2                            bool
	TimedGrants                             bool
	InformationResponse                     bool
	Keys                                    trust.Keys
	Identity                                transport.Identity
	GatewayURL, GatewayPublicURL, PortalURL string
	Agencies                                map[string]Agency
	Catalog                                 contracts.Catalog
	WebDir                                  string
	ValidUntil                              time.Time
	Now                                     func() time.Time
}

// ConsentBinding identifies one explicit service authorization within a session epoch.
// Retired generations are retained until the session expires.
type ConsentBinding struct {
	ID         string
	Generation uint64
}
type consent struct {
	ConsentBinding
	ExpiresAt time.Time
}
type cachedStatus struct {
	Status        contracts.ServiceStatus
	ExpiresAt     time.Time
	FetchSequence uint64
}
type session struct {
	EventStreams map[string]eventStream
	// RetiredSubscriptions are cleanup receipts, never active event routes.
	// At most one receipt per configured service, bounded by parent session expiry.
	RetiredSubscriptions   map[string]federation.Subscription
	Subscriptions          map[string]federation.Subscription
	Verification           string
	UnresolvedVerification verificationRecovery
	OperationGenerations   map[string]uint64
	Attempts               map[string]pendingAttempt
	SelectionRevision      uint64
	Bundles                map[string][]string
	ManualServices         []string
	Context, CSRF          string
	ExpiresAt              time.Time
	Generation             uint64
	RefreshWindow          time.Time
	RefreshCount           int
	Closing                bool
	Consents               map[string]consent
	Bindings               map[string]ConsentBinding
	PendingConsents        map[string]bool
	Revisions              map[string]uint64
	Cache                  map[string]cachedStatus
}
type flow struct {
	Binding   string
	ExpiresAt time.Time
}
type launch struct {
	Session, Service string
	Generation       uint64
	Binding          ConsentBinding
	Revision         uint64
	ExpiresAt        time.Time
	Started          bool
}
type informationHandoff struct {
	Session, Service, Request string
	Version                   int64
	Generation                uint64
	Binding                   ConsentBinding
	Revision                  uint64
	ExpiresAt                 time.Time
	Started                   bool
}
type route struct {
	Agency
	client      *http.Client
	mu          sync.Mutex
	failures    int
	openUntil   time.Time
	performance performanceCounters
}
type Server struct {
	statusSequenceMu             sync.Mutex
	statusSequence               uint64
	eventMu                      sync.Mutex
	eventReceipts                map[string]eventReceipt
	opts                         Options
	validator, internalValidator *api.Validator
	gateway                      *http.Client
	agencies                     map[string]*route
	sessions                     *transient.Store[session]
	flows                        *transient.Store[flow]
	launches                     *transient.Store[launch]
	informationHandoffs          *transient.Store[informationHandoff]
	verifications                *transient.Store[verification]
	group                        singleflight.Group
	semaphore                    chan struct{}
	handler                      http.Handler
	bootstrapMu                  sync.Mutex
	ready                        atomic.Bool
	instanceID                   string
}

var servicePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

func New(opts Options) (*Server, error) {
	if (opts.InformationResponse || opts.VerificationContinuation) && !opts.FederationV2 {
		return nil, errors.New("portal: information response requires federation v2")
	}
	if opts.CSPID == "" {
		opts.CSPID = "idme"
	}
	if opts.CSPID != "idme" && opts.CSPID != "logingov" && opts.CSPID != "synthetic" {
		return nil, errors.New("portal: invalid provider")
	}
	opts.Catalog.AuthenticationProvider = nil
	if opts.CSPID == "logingov" || opts.CSPID == "synthetic" {
		value := contracts.CatalogAuthenticationProvider(opts.CSPID)
		opts.Catalog.AuthenticationProvider = &value
	}

	if opts.Now == nil {
		opts.Now = time.Now
	}
	if !validOrigin(opts.PortalURL, false) || !validOrigin(opts.GatewayPublicURL, false) || !validOrigin(opts.GatewayURL, true) || opts.ValidUntil.IsZero() {
		return nil, errors.New("portal: invalid origins or configuration validity")
	}
	opts.PortalURL = strings.TrimRight(opts.PortalURL, "/")
	opts.GatewayPublicURL = strings.TrimRight(opts.GatewayPublicURL, "/")
	opts.GatewayURL = strings.TrimRight(opts.GatewayURL, "/")
	if opts.Identity.Role != "cax" || opts.Identity.Roots == nil || len(opts.Identity.Certificate.Certificate) == 0 {
		return nil, errors.New("portal: CAX service identity required")
	}
	if _, err := trust.Sign(struct{}{}, opts.Keys.Signing, "cax-config+jws"); err != nil {
		return nil, errors.New("portal: invalid signing key")
	}
	validator, err := api.NewValidator()
	if err != nil {
		return nil, err
	}
	internal, err := api.NewInternalValidator()
	if err != nil {
		return nil, err
	}
	catalog, err := json.Marshal(opts.Catalog)
	if err != nil {
		return nil, err
	}
	if err := validator.Check("Catalog", catalog); err != nil {
		return nil, errors.New("portal: invalid catalog")
	}
	_ = json.Unmarshal(catalog, &opts.Catalog)
	if len(opts.Agencies) < 1 || len(opts.Agencies) > 4 || len(opts.Catalog.Services) != len(opts.Agencies) {
		return nil, errors.New("portal: catalog and routing mismatch")
	}
	agencies := make(map[string]*route, len(opts.Agencies))
	approved := make(map[string]Agency, len(opts.Agencies))
	seen := map[string]bool{}
	for id, a := range opts.Agencies {
		if !servicePattern.MatchString(id) || a.ServiceID != id || transport.AgencySuffix(a.ID) == "" || !validOrigin(a.PublicURL, false) || !validOrigin(a.InternalURL, true) || !validPublicKey(a.Signing) {
			return nil, errors.New("portal: invalid agency routing")
		}
		a.PublicURL = strings.TrimRight(a.PublicURL, "/")
		a.InternalURL = strings.TrimRight(a.InternalURL, "/")
		approved[id] = a
		agencies[id] = &route{Agency: a, client: opts.Identity.Client(a.ID)}
	}
	for _, service := range opts.Catalog.Services {
		if seen[service.Id] || !service.Simulation {
			return nil, errors.New("portal: catalog must contain unique simulated services")
		}
		if _, ok := approved[service.Id]; !ok {
			return nil, errors.New("portal: unknown catalog service")
		}
		seen[service.Id] = true
	}
	for _, bundle := range opts.Catalog.Bundles {
		for _, id := range bundle.ServiceIds {
			if !seen[id] {
				return nil, errors.New("portal: unknown bundle service")
			}
		}
	}
	if opts.WebDir != "" {
		info, err := os.Stat(opts.WebDir)
		if err != nil || !info.IsDir() {
			return nil, errors.New("portal: invalid web directory")
		}
	}
	opts.Agencies = approved
	s := &Server{opts: opts, validator: validator, internalValidator: internal, gateway: opts.Identity.Client("gateway"), agencies: agencies, sessions: transient.New[session](transient.Options{Capacity: 10000, Idle: 15 * time.Minute, Lifetime: time.Hour, Now: opts.Now}), flows: transient.New[flow](transient.Options{Capacity: 10000, Lifetime: 5 * time.Minute, Now: opts.Now}), launches: transient.New[launch](transient.Options{Capacity: 10000, Lifetime: 30 * time.Second, Now: opts.Now}), semaphore: make(chan struct{}, 4)}
	s.informationHandoffs = transient.New[informationHandoff](transient.Options{Capacity: 10000, Lifetime: 30 * time.Second, Now: opts.Now})
	s.verifications = transient.New[verification](transient.Options{Capacity: 10000, Lifetime: 5 * time.Minute, Now: opts.Now})
	s.instanceID = random()
	s.handler = s.routes()
	return s, nil
}

func validOrigin(raw string, tlsOnly bool) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/") && u.Opaque == "" && (u.Scheme == "https" || (!tlsOnly && u.Scheme == "http"))
}
func validPublicKey(key *ecdsa.PublicKey) bool {
	return key != nil && key.Curve == elliptic.P256() && key.X != nil && key.Y != nil && key.Curve.IsOnCurve(key.X, key.Y)
}
func random() string { return rand.Text() + rand.Text() }
func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func opaque(value string, min, max int) bool {
	if len(value) < min || len(value) > max {
		return false
	}
	for _, ch := range value {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_' || ch == '.' || ch == '~') {
			return false
		}
	}
	return true
}
func earliest(values ...time.Time) time.Time {
	result := values[0]
	for _, value := range values[1:] {
		if value.Before(result) {
			result = value
		}
	}
	return result
}
func unavailable(w http.ResponseWriter) {
	transport.Error(w, 503, "unavailable", "The service is temporarily unavailable.")
}
func invalid(w http.ResponseWriter)   { transport.Error(w, 400, "invalid_request", "Invalid request.") }
func forbidden(w http.ResponseWriter) { transport.Error(w, 403, "forbidden", "Not authorized.") }

func (s *Server) Handler() http.Handler { return s.handler }
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/v1/events", s.receiveEvent)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		transport.JSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !s.ready.Load() || !s.opts.Now().Before(s.opts.ValidUntil) {
			unavailable(w)
			return
		}
		transport.JSON(w, 200, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("GET /api/catalog", func(w http.ResponseWriter, r *http.Request) { transport.JSON(w, 200, s.opts.Catalog) })
	mux.HandleFunc("GET /api/session", s.sessionInfo)
	mux.HandleFunc("GET /api/selections", s.selections)
	mux.HandleFunc("PUT /api/selections", s.selections)
	mux.HandleFunc("POST /api/v2/verifications/{handle}/begin", composition(s.beginVerification))
	mux.HandleFunc("POST /api/v2/verifications/recover", composition(s.recoverVerification))
	mux.HandleFunc("GET /api/v2/verifications", s.verificationState)
	mux.HandleFunc("POST /api/v2/services/{service}/verification", composition(s.verifyStatus))
	mux.HandleFunc("GET /verification/start", s.redirectVerification)
	mux.HandleFunc("POST /api/v2/verifications/cancel", s.cancelVerification)
	mux.HandleFunc("GET /verification/complete", composition(s.completeVerification))
	mux.HandleFunc("GET /auth/login", s.login)
	mux.HandleFunc("GET /auth/complete", s.complete)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("POST /api/consents", s.grantConsent)
	mux.HandleFunc("DELETE /api/consents/{service}", s.withdrawConsent)
	mux.HandleFunc("GET /api/my-services", s.dashboard)
	mux.HandleFunc("POST /api/services/{service}/requests", s.createRequest)
	mux.HandleFunc("GET /api/services/{service}/requests/{request}", s.readRequest)
	mux.HandleFunc("DELETE /api/services/{service}/requests/{request}", s.cancelRequest)
	mux.HandleFunc("POST /api/v2/services/{service}/requests/{request}/information", composition(s.startInformation))
	mux.HandleFunc("GET /api/v2/services/{service}/requests/{request}", composition(s.readVersionedRequest))
	mux.HandleFunc("DELETE /api/v2/services/{service}/requests/{request}", composition(s.cancelVersionedRequest))
	mux.HandleFunc("GET /information/complete", composition(s.completeInformation))
	mux.HandleFunc("GET /information/{service}", s.redirectInformation)
	mux.HandleFunc("POST /api/services/{service}/launch", s.startLaunch)
	mux.HandleFunc("GET /launch/complete", s.completeLaunch)
	mux.HandleFunc("GET /launch/{service}", s.redirectLaunch)
	mux.HandleFunc("GET /", s.static)
	return transport.Secure(mux)
}

func (s *Server) cookie(name, value string, lifetime time.Duration) *http.Cookie {
	cookie := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(s.opts.PortalURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: int(lifetime / time.Second), Expires: s.opts.Now().Add(lifetime)}
	if lifetime < 0 {
		cookie.MaxAge = -1
	}
	return cookie
}
func (s *Server) load(id string) (session, bool) {
	state, ok := s.sessions.Peek(id)
	if !ok {
		return session{}, false
	}
	if !s.opts.Now().Before(state.ExpiresAt) {
		s.sessions.Delete(id)
		return session{}, false
	}
	return state, true
}
func (s *Server) browser(r *http.Request) (string, session, bool) {
	cookie, err := r.Cookie("cax_session")
	if err != nil || !opaque(cookie.Value, 32, 128) {
		return "", session{}, false
	}
	state, ok := s.sessions.Get(cookie.Value)
	if ok && !s.opts.Now().Before(state.ExpiresAt) {
		s.sessions.Delete(cookie.Value)
		return cookie.Value, session{}, false
	}
	return cookie.Value, state, ok
}
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, mutation bool) (string, session, bool) {
	if !s.ready.Load() {
		unavailable(w)
		return "", session{}, false
	}
	id, state, ok := s.browser(r)
	if !ok {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return "", session{}, false
	}
	if state.Closing && r.URL.Path != "/api/logout" {
		transport.Error(w, 403, "logout_pending", "Sign-out is pending. Retry sign out.")
		return "", session{}, false
	}
	if mutation && (!equal(r.Header.Get("X-CSRF-Token"), state.CSRF) || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != s.opts.PortalURL)) {
		forbidden(w)
		return "", session{}, false
	}
	if state.UnresolvedVerification != (verificationRecovery{}) && r.URL.Path != "/api/v2/verifications" && r.URL.Path != "/api/v2/verifications/recover" && r.URL.Path != "/api/logout" && !(r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/consents/")) {
		transport.Error(w, 409, "verification_recovery_required", "Verification return needs recovery. Retry verification recovery before viewing private details.")
		return "", session{}, false
	}
	return id, state, true
}
func (s *Server) sessionInfo(w http.ResponseWriter, r *http.Request) {
	_, state, ok := s.browser(r)
	if !ok {
		transport.JSON(w, 200, contracts.Session{})
		return
	}
	result := contracts.Session{Authenticated: true, CsrfToken: state.CSRF, ExpiresAt: state.ExpiresAt}
	if s.opts.VerificationContinuation {
		available := true
		result.VerificationAvailable = &available
	}
	if s.opts.VerificationContinuation && state.Verification != "" {
		pending := true
		result.VerificationPending = &pending
	}
	transport.JSON(w, 200, result)
}
func clone(state session) session {
	streams := make(map[string]eventStream, len(state.EventStreams))
	for k, v := range state.EventStreams {
		streams[k] = v
	}
	state.EventStreams = streams
	subscriptions := make(map[string]federation.Subscription, len(state.Subscriptions))
	for service, sub := range state.Subscriptions {
		subscriptions[service] = sub
	}
	state.Subscriptions = subscriptions
	retired := make(map[string]federation.Subscription, len(state.RetiredSubscriptions))
	for service, sub := range state.RetiredSubscriptions {
		retired[service] = sub
	}
	state.RetiredSubscriptions = retired

	generations := make(map[string]uint64, len(state.OperationGenerations))
	for key, value := range state.OperationGenerations {
		generations[key] = value
	}
	state.OperationGenerations = generations
	attempts := make(map[string]pendingAttempt, len(state.Attempts))
	for key, value := range state.Attempts {
		attempts[key] = value
	}
	state.Attempts = attempts
	bundles := make(map[string][]string, len(state.Bundles))
	for id, services := range state.Bundles {
		bundles[id] = append([]string{}, services...)
	}
	state.Bundles = bundles
	state.ManualServices = append([]string{}, state.ManualServices...)
	consents := make(map[string]consent, len(state.Consents))
	for k, v := range state.Consents {
		consents[k] = v
	}
	cache := make(map[string]cachedStatus, len(state.Cache))
	for k, v := range state.Cache {
		cache[k] = v
	}
	bindings := make(map[string]ConsentBinding, len(state.Bindings))
	for k, v := range state.Bindings {
		bindings[k] = v
	}
	revisions := make(map[string]uint64, len(state.Revisions))
	for k, v := range state.Revisions {
		revisions[k] = v
	}
	pending := make(map[string]bool, len(state.PendingConsents))
	for k, v := range state.PendingConsents {
		pending[k] = v
	}
	state.PendingConsents = pending
	state.Bindings, state.Revisions = bindings, revisions
	state.Consents, state.Cache = consents, cache
	return state
}
func (s *Server) input(w http.ResponseWriter, r *http.Request, schema string, dst any) bool {
	var raw json.RawMessage
	if !transport.Decode(w, r, &raw) {
		return false
	}
	if s.validator.Check(schema, raw) != nil || json.Unmarshal(raw, dst) != nil {
		invalid(w)
		return false
	}
	return true
}
