// Package agencyhttp exposes an agency's authenticated federation boundary and
// browser-bound simulated resource. Identity assertions never enter responses.
package agencyhttp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transient"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

type Options struct {
	RejectFixtureEnrollment                         bool
	LifecycleEvents                                 bool
	CSPID                                           string
	TimedGrants                                     bool
	InformationResponse                             bool
	Store                                           *agency.Store
	ID, ServiceID, PublicURL, PortalURL, GatewayURL string
	Keys                                            trust.Keys
	GatewaySigning                                  *ecdsa.PublicKey
	GatewayClient                                   *http.Client
	OperatorToken                                   string
	Now                                             func() time.Time
}

type launchIntent struct {
	Subject, SessionID, Challenge string
	Proof                         federation.Assurance
	ExpiresAt                     time.Time
}
type browserSession struct {
	Subject, SessionID string
	Proof              federation.Assurance
}
type informationIntent struct {
	Subject, SessionID, RequestID, Challenge string
	Version, PromptVersion                   int64
	ExpiresAt                                time.Time
	Proof                                    federation.Assurance
}
type informationSession struct {
	Subject, SessionID, RequestID, CSRF string
	Version, PromptVersion              int64
	Proof                               federation.Assurance
}
type Server struct {
	opts                           Options
	handler                        http.Handler
	secure                         bool
	challengeCookie, sessionCookie string
	replays                        *transient.Store[bool]
	challenges                     *transient.Store[string]
	intents                        *transient.Store[launchIntent]
	sessions                       *transient.Store[browserSession]
	informationChallenges          *transient.Store[string]
	informationIntents             *transient.Store[informationIntent]
	informationSessions            *transient.Store[informationSession]
}

var errConfig = errors.New("agencyhttp: invalid configuration")

func New(opts Options) (*Server, error) {
	if opts.CSPID == "" {
		opts.CSPID = "idme"
	}
	if opts.CSPID != "idme" && opts.CSPID != "logingov" && opts.CSPID != "synthetic" {
		return nil, errConfig
	}
	if opts.Store == nil || !opaqueText(opts.ID, 1, 64) || !opaqueText(opts.ServiceID, 1, 64) || len(opts.OperatorToken) < 32 || len(opts.OperatorToken) > 256 || strings.TrimSpace(opts.OperatorToken) != opts.OperatorToken || opts.GatewayClient == nil {
		return nil, errConfig
	}
	for _, origin := range []string{opts.PublicURL, opts.PortalURL, opts.GatewayURL} {
		if !validOrigin(origin) {
			return nil, errConfig
		}
	}
	if opts.Keys.Encryption == nil || opts.Keys.Encryption.N == nil || opts.Keys.Encryption.N.BitLen() < 2048 || opts.Keys.Encryption.N.BitLen() > 8192 || opts.Keys.Encryption.Validate() != nil {
		return nil, errConfig
	}
	if _, err := trust.Sign(struct{}{}, opts.Keys.Signing, "cax-agency-response+jws"); err != nil {
		return nil, errConfig
	}
	k := opts.GatewaySigning
	if k == nil || k.Curve != elliptic.P256() || k.X == nil || k.Y == nil || !k.Curve.IsOnCurve(k.X, k.Y) {
		return nil, errConfig
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	opts.PublicURL = strings.TrimSuffix(opts.PublicURL, "/")
	opts.PortalURL = strings.TrimSuffix(opts.PortalURL, "/")
	opts.GatewayURL = strings.TrimSuffix(opts.GatewayURL, "/")
	client := *opts.GatewayClient
	if client.Timeout <= 0 || client.Timeout > 5*time.Second {
		client.Timeout = 5 * time.Second
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	opts.GatewayClient = &client
	s := &Server{opts: opts, secure: strings.HasPrefix(opts.PublicURL, "https://"), challengeCookie: "cax_" + opts.ID + "_challenge", sessionCookie: "cax_" + opts.ID + "_session"}
	s.replays = transient.New[bool](transient.Options{Capacity: 10000, Lifetime: time.Minute, Now: opts.Now})
	s.challenges = transient.New[string](transient.Options{Capacity: 10000, Lifetime: 30 * time.Second, Now: opts.Now})
	s.intents = transient.New[launchIntent](transient.Options{Capacity: 10000, Lifetime: 30 * time.Second, Now: opts.Now})
	s.sessions = transient.New[browserSession](transient.Options{Capacity: 10000, Idle: 15 * time.Minute, Lifetime: time.Hour, Now: opts.Now})
	s.informationChallenges = transient.New[string](transient.Options{Capacity: 10000, Lifetime: 30 * time.Second, Now: opts.Now})
	s.informationIntents = transient.New[informationIntent](transient.Options{Capacity: 10000, Lifetime: 30 * time.Second, Now: opts.Now})
	s.informationSessions = transient.New[informationSession](transient.Options{Capacity: 10000, Lifetime: 5 * time.Minute, Now: opts.Now})
	mux := http.NewServeMux()
	if opts.LifecycleEvents {
		mux.HandleFunc("POST /federation/v2/subscriptions", s.subscribe)
		mux.HandleFunc("POST /federation/v2/subscriptions/unsubscribe", s.unsubscribe)
	}
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.health)
	mux.HandleFunc("POST /federation/v1/access-status:batch", s.federation("status"))
	mux.HandleFunc("POST /federation/v1/authorize", s.federation("authorize"))
	mux.HandleFunc("POST /federation/v2/access-status:batch", s.federation("status"))
	mux.HandleFunc("POST /federation/v2/authorize", s.federation("authorize"))
	mux.HandleFunc("POST /federation/v1/access-requests", s.federation("request_access"))
	mux.HandleFunc("POST /federation/v1/access-requests/{requestID}", s.federation("read_request"))
	mux.HandleFunc("POST /federation/v1/access-requests/{requestID}/cancel", s.federation("cancel_request"))
	mux.HandleFunc("POST /federation/v1/launch-intents", s.federation("launch"))
	mux.HandleFunc("GET /launch/start", s.launchStart)
	mux.HandleFunc("GET /launch/complete", s.launchComplete)
	mux.HandleFunc("GET /resource", s.resource)
	if opts.InformationResponse {
		mux.HandleFunc("GET /information/start", s.informationStart)
		mux.HandleFunc("GET /information/complete", s.informationComplete)
		mux.HandleFunc("GET /information/lifecycle.js", s.informationLifecycle)
		mux.HandleFunc("GET /information", s.informationPage)
		mux.HandleFunc("POST /information", s.informationPage)
		mux.HandleFunc("POST /federation/v2/information-intents", s.federation("information_handoff"))
		mux.HandleFunc("POST /federation/v2/access-requests/{requestID}", s.federation("read_request"))
		mux.HandleFunc("POST /federation/v2/access-requests/{requestID}/cancel", s.federation("cancel_request"))
	}
	for _, operation := range []string{"enroll", "review", "grant", "migrate", "inspect"} {
		mux.HandleFunc("POST /operator/"+operation, s.operator(operation))
	}
	s.handler = transport.Secure(mux)
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.handler }
func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func opaqueText(v string, min, max int) bool {
	if len(v) < min || len(v) > max {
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
func validOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || (ip != nil && ip.IsLoopback())
}
func challengeHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func canonicalHash(v string) bool {
	if len(v) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(v)
	return err == nil && len(b) == 32 && base64.RawURLEncoding.EncodeToString(b) == v
}
func purpose(action string) string {
	if action == "status" || action == "view_status" || action == "read_request" {
		return "status"
	}
	return action
}
func actionAllowed(action string) bool {
	switch action {
	case "status", "view_status", "request_access", "read_request", "cancel_request", "information_handoff", "launch", "view_resource", "logout":
		return true
	}
	return false
}
func denied(w http.ResponseWriter)  { transport.Error(w, 403, "forbidden", "Not authorized.") }
func invalid(w http.ResponseWriter) { transport.Error(w, 400, "invalid_request", "Invalid request.") }
func unavailable(w http.ResponseWriter) {
	transport.Error(w, 503, "agency_unavailable", "The simulated agency is unavailable.")
}
func operationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, agency.ErrNotFound):
		transport.Error(w, 404, "not_found", "Request not found.")
	case errors.Is(err, agency.ErrConflict):
		transport.Error(w, 409, "conflict", "The operation conflicts with the current state.")
	case errors.Is(err, agency.ErrDenied):
		denied(w)
	default:
		unavailable(w)
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Store.Ready(r.Context()); err != nil {
		unavailable(w)
		return
	}
	transport.JSON(w, 200, map[string]bool{"ready": true})
}

func (s *Server) contextActive(ctx context.Context, sessionID string) (bool, error) {
	data, _ := json.Marshal(federation.AgencySessionRequest{SessionID: sessionID})
	r, err := http.NewRequestWithContext(ctx, "POST", s.opts.GatewayURL+"/internal/v1/context-status", bytes.NewReader(data))
	if err != nil {
		return false, agency.ErrUnavailable
	}
	r.Header.Set("Content-Type", "application/json")
	response, err := s.opts.GatewayClient.Do(r)
	if err != nil {
		return false, agency.ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return false, agency.ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(body) > 65536 {
		return false, agency.ErrUnavailable
	}
	var status federation.ContextStatus
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err = d.Decode(&status); err != nil {
		return false, agency.ErrUnavailable
	}
	var extra any
	if err = d.Decode(&extra); err != io.EOF {
		return false, agency.ErrUnavailable
	}
	return status.Active, nil
}

func (s *Server) authenticated(w http.ResponseWriter, r *http.Request, action string, input federation.AgencyRequest, thumbprint string) (trust.Assertion, bool) {
	claims, err := trust.Open(input.Assertion, s.opts.Keys.Encryption, s.opts.GatewaySigning, trust.Expect{CSPID: s.opts.CSPID, Issuer: federation.GatewayIssuer, Audience: s.opts.ID, ServiceID: s.opts.ServiceID, Action: action, Purpose: purpose(action), Nonce: input.Nonce, CallerThumbprint: thumbprint, Now: s.opts.Now()})
	if err != nil {
		denied(w)
		return trust.Assertion{}, false
	}
	if err = s.replays.Put(claims.Issuer+"/"+claims.ID, true); err != nil {
		if errors.Is(err, transient.ErrFull) {
			unavailable(w)
		} else {
			denied(w)
		}
		return trust.Assertion{}, false
	}
	active, err := s.contextActive(r.Context(), claims.SessionID)
	if err != nil {
		unavailable(w)
		return trust.Assertion{}, false
	}
	if !active {
		denied(w)
		return trust.Assertion{}, false
	}
	return claims, true
}

func (s *Server) signed(w http.ResponseWriter, nonce string, value any, expires time.Time) {
	now := s.opts.Now().UTC()
	limit := now.Add(120 * time.Second)
	if expires.IsZero() || expires.After(limit) {
		expires = limit
	}
	data, err := json.Marshal(value)
	if err != nil {
		unavailable(w)
		return
	}
	payload, err := trust.Sign(federation.Response{Issuer: s.opts.ID, Audience: federation.PortalAudience, Nonce: nonce, ServiceID: s.opts.ServiceID, IssuedAt: now, ExpiresAt: expires, Data: data}, s.opts.Keys.Signing, "cax-agency-response+jws")
	if err != nil {
		unavailable(w)
		return
	}
	transport.JSON(w, 200, federation.Envelope{Payload: payload})
}

func (s *Server) federation(endpoint string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		thumb, err := transport.Caller(r, "cax")
		if err != nil {
			denied(w)
			return
		}
		var in federation.AgencyRequest
		if !transport.Decode(w, r, &in) {
			return
		}
		action := endpoint
		if endpoint == "authorize" {
			action = in.Action
		}
		if !actionAllowed(action) || in.Action != action || in.ServiceId != s.opts.ServiceID || !opaqueText(in.Nonce, 32, 128) || len(in.Assertion) == 0 || len(in.Assertion) > 60000 {
			invalid(w)
			return
		}
		requestID := r.PathValue("requestID")
		if endpoint == "read_request" || endpoint == "cancel_request" {
			if !opaqueText(requestID, 16, 128) || in.RequestId == nil || *in.RequestId != requestID {
				invalid(w)
				return
			}
		}
		if endpoint == "authorize" && (action == "read_request" || action == "cancel_request" || action == "information_handoff") {
			if in.RequestId == nil || !opaqueText(*in.RequestId, 16, 128) {
				invalid(w)
				return
			}
			requestID = *in.RequestId
		}
		if endpoint == "request_access" && (in.Confirmed == nil || !*in.Confirmed || in.IdempotencyKey == nil || !opaqueText(*in.IdempotencyKey, 16, 128) || in.RequestId != nil) {
			invalid(w)
			return
		}
		if endpoint == "cancel_request" && in.IdempotencyKey != nil && !opaqueText(*in.IdempotencyKey, 16, 128) {
			invalid(w)
			return
		}
		if endpoint == "cancel_request" && strings.HasPrefix(r.URL.Path, "/federation/v2/") && (in.IdempotencyKey == nil || in.ExpectedVersion == nil || *in.ExpectedVersion < 1) {
			invalid(w)
			return
		}
		if endpoint == "launch" && (in.Confirmed == nil || !*in.Confirmed || in.BrowserChallenge == nil || !canonicalHash(*in.BrowserChallenge)) {
			invalid(w)
			return
		}
		if endpoint == "information_handoff" {
			if in.Confirmed == nil || !*in.Confirmed || in.BrowserChallenge == nil || !canonicalHash(*in.BrowserChallenge) || in.RequestId == nil || !opaqueText(*in.RequestId, 16, 128) || in.ExpectedVersion == nil || *in.ExpectedVersion < 1 {
				invalid(w)
				return
			}
			requestID = *in.RequestId
		}
		claims, ok := s.authenticated(w, r, action, in, thumb)
		if !ok {
			return
		}
		if endpoint == "status" || endpoint == "authorize" {
			if requestID != "" {
				if _, err = s.opts.Store.GetRequest(r.Context(), claims.Subject, requestID); err != nil {
					operationError(w, err)
					return
				}
			}
			status, err := s.opts.Store.Authorize(r.Context(), claims.Subject, action, claims.Assurance)
			if err != nil && !errors.Is(err, agency.ErrUnavailable) {
				operationError(w, err)
				return
			}
			if !s.opts.TimedGrants || strings.HasPrefix(r.URL.Path, "/federation/v1/") {
				status.GrantDeadline = nil
				status.GrantNextAction = nil
			}
			if strings.HasPrefix(r.URL.Path, "/federation/v1/") {
				status.VerificationRequirements = nil
				status.NextSteps = nil
			} else if err == nil && s.opts.InformationResponse && endpoint == "status" && status.Effect != contracts.EffectAssuranceRequired && status.State != contracts.ServiceStateUnavailable && len(status.AllowedActions) > 0 && s.opts.Now().Before(status.ValidUntil) && status.RequestRef == nil {
				status.RequestRef, err = s.opts.Store.LatestRequestRef(r.Context(), claims.Subject)
				if err != nil {
					unavailable(w)
					return
				}
			}
			s.signed(w, in.Nonce, status, status.ValidUntil)
			return
		}
		decision, err := s.opts.Store.Authorize(r.Context(), claims.Subject, action, claims.Assurance)
		if err != nil {
			unavailable(w)
			return
		}
		if decision.Effect != contracts.EffectAllow {
			denied(w)
			return
		}
		switch endpoint {
		case "request_access":
			result, err := s.opts.Store.CreateRequest(r.Context(), claims.Subject, *in.IdempotencyKey)
			if err != nil {
				operationError(w, err)
				return
			}
			s.signed(w, in.Nonce, result, time.Time{})
		case "read_request":
			if strings.HasPrefix(r.URL.Path, "/federation/v2/") {
				result, err := s.opts.Store.GetVersionedRequest(r.Context(), claims.Subject, requestID)
				if err != nil {
					operationError(w, err)
					return
				}
				s.signed(w, in.Nonce, result, time.Time{})
				return
			}
			result, err := s.opts.Store.GetRequest(r.Context(), claims.Subject, requestID)
			if err != nil {
				operationError(w, err)
				return
			}
			s.signed(w, in.Nonce, result, time.Time{})
		case "cancel_request":
			if strings.HasPrefix(r.URL.Path, "/federation/v2/") {
				result, err := s.opts.Store.CancelRequestVersioned(r.Context(), claims.Subject, requestID, *in.ExpectedVersion, *in.IdempotencyKey)
				if err != nil {
					operationError(w, err)
					return
				}
				s.signed(w, in.Nonce, result, time.Time{})
				return
			}
			var result contracts.AccessRequest
			if in.IdempotencyKey != nil {
				result, err = s.opts.Store.CancelRequestWithKey(r.Context(), claims.Subject, requestID, *in.IdempotencyKey)
			} else {
				result, err = s.opts.Store.CancelRequest(r.Context(), claims.Subject, requestID)
			}
			if err != nil {
				operationError(w, err)
				return
			}
			s.signed(w, in.Nonce, result, time.Time{})
		case "launch":
			intent := randomToken()
			expires := s.opts.Now().Add(30 * time.Second)
			if claims.Expiry.Time().Before(expires) {
				expires = claims.Expiry.Time()
			}
			if err = s.intents.Put(intent, launchIntent{Subject: claims.Subject, SessionID: claims.SessionID, Proof: claims.Assurance, Challenge: *in.BrowserChallenge, ExpiresAt: expires}); err != nil {
				unavailable(w)
				return
			}
			s.signed(w, in.Nonce, federation.LaunchResult{Intent: intent, ExpiresAt: expires}, expires)
		case "information_handoff":
			request, err := s.opts.Store.GetVersionedRequest(r.Context(), claims.Subject, requestID)
			if err != nil {
				operationError(w, err)
				return
			}
			if request.State != "information_required" || request.Version != *in.ExpectedVersion {
				operationError(w, agency.ErrConflict)
				return
			}
			intent := randomToken()
			expires := s.opts.Now().Add(30 * time.Second)
			if claims.Expiry.Time().Before(expires) {
				expires = claims.Expiry.Time()
			}
			if decision.ValidUntil.Before(expires) {
				expires = decision.ValidUntil
			}
			if err = s.informationIntents.Put(intent, informationIntent{Subject: claims.Subject, SessionID: claims.SessionID, RequestID: requestID, Challenge: *in.BrowserChallenge, Version: request.Version, PromptVersion: request.PromptVersion, ExpiresAt: expires, Proof: claims.Assurance}); err != nil {
				unavailable(w)
				return
			}
			s.signed(w, in.Nonce, federation.LaunchResult{Intent: intent, ExpiresAt: expires}, expires)
		}
	}
}

func (s *Server) cookie(name, value string, lifetime time.Duration) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, MaxAge: int(lifetime.Seconds()), Expires: s.opts.Now().Add(lifetime)}
}
func (s *Server) launchStart(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	if !opaqueText(state, 32, 128) {
		invalid(w)
		return
	}
	secret := randomToken()
	challenge := challengeHash(secret)
	if err := s.challenges.Put(secret, challenge); err != nil {
		unavailable(w)
		return
	}
	http.SetCookie(w, s.cookie(s.challengeCookie, secret, 30*time.Second))
	target := s.opts.PortalURL + "/launch/complete?" + url.Values{"service_id": {s.opts.ServiceID}, "state": {state}, "challenge": {challenge}}.Encode()
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) launchComplete(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	if !opaqueText(code, 32, 128) {
		denied(w)
		return
	}
	cookie, err := r.Cookie(s.challengeCookie)
	if err != nil || !opaqueText(cookie.Value, 43, 43) {
		denied(w)
		return
	}
	intent, ok := s.intents.Get(code)
	if !ok || !s.opts.Now().Before(intent.ExpiresAt) {
		denied(w)
		return
	}
	challenge, ok := s.challenges.Get(cookie.Value)
	if !ok || subtle.ConstantTimeCompare([]byte(challenge), []byte(intent.Challenge)) != 1 || subtle.ConstantTimeCompare([]byte(challengeHash(cookie.Value)), []byte(intent.Challenge)) != 1 {
		denied(w)
		return
	}
	intent, ok = s.intents.Take(code)
	if !ok {
		denied(w)
		return
	}
	if _, ok = s.challenges.Take(cookie.Value); !ok {
		denied(w)
		return
	}
	active, err := s.contextActive(r.Context(), intent.SessionID)
	if err != nil {
		unavailable(w)
		return
	}
	if !active {
		denied(w)
		return
	}
	session := randomToken()
	if err = s.sessions.Put(session, browserSession{Subject: intent.Subject, SessionID: intent.SessionID, Proof: intent.Proof}); err != nil {
		unavailable(w)
		return
	}
	http.SetCookie(w, s.cookie(s.sessionCookie, session, time.Hour))
	http.SetCookie(w, s.cookie(s.challengeCookie, "", -time.Second))
	http.Redirect(w, r, "/resource", http.StatusFound)
}

func (s *Server) resource(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(s.sessionCookie)
	if err != nil {
		denied(w)
		return
	}
	session, ok := s.sessions.Get(cookie.Value)
	if !ok {
		denied(w)
		return
	}
	active, err := s.contextActive(r.Context(), session.SessionID)
	if err != nil {
		unavailable(w)
		return
	}
	if !active {
		denied(w)
		return
	}
	decision, err := s.opts.Store.Authorize(r.Context(), session.Subject, "view_resource", session.Proof)
	if err != nil {
		unavailable(w)
		return
	}
	if decision.Effect != contracts.EffectAllow {
		denied(w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, "<!doctype html><html lang=\"en\"><meta charset=\"utf-8\"><title>Simulated agency resource</title><main><h1>Demonstration resource</h1><p>This is a simulated agency service containing synthetic data only.</p>")
	if s.opts.CSPID == "synthetic" && session.Proof.Provenance == "synthetic:fixture" && session.Proof.MappingVersion == "synthetic-validated-v1" && session.Proof.VerifiedAt != nil {
		io.WriteString(w, "<p>Agency policy decision: allow. Local simulation only. Evidence provenance: synthetic:fixture. Mapping: synthetic-validated-v1. This is not real identity proofing; the agency grant remains required.</p>")
	}
	io.WriteString(w, "</main></html>")
}

type operatorInput struct {
	Schedule        *agency.GrantSchedule `json:"schedule,omitempty"`
	Subject         string                `json:"subject"`
	State           string                `json:"state"`
	RequestID       string                `json:"request_id"`
	Decision        string                `json:"decision"`
	Operator        string                `json:"operator"`
	OldSubject      string                `json:"old_subject"`
	NewSubject      string                `json:"new_subject"`
	ExpectedVersion int64                 `json:"expected_version"`
	IdempotencyKey  string                `json:"idempotency_key"`
}

func (s *Server) operator(operation string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := transport.Caller(r, "operator"); err != nil {
			denied(w)
			return
		}
		supplied, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !bearer || subtle.ConstantTimeCompare([]byte(supplied), []byte(s.opts.OperatorToken)) != 1 {
			denied(w)
			return
		}
		if s.opts.RejectFixtureEnrollment && operation == "enroll" {
			denied(w)
			return
		}
		if operation == "inspect" {
			var input struct {
				Subject string `json:"subject"`
			}
			if !transport.Decode(w, r, &input) {
				return
			}
			inspection, err := s.opts.Store.Inspect(r.Context(), input.Subject)
			if err != nil {
				operationError(w, err)
				return
			}
			transport.JSON(w, http.StatusOK, inspection)
			return
		}
		var input operatorInput
		if !transport.Decode(w, r, &input) {
			return
		}
		var err error
		switch operation {
		case "enroll":
			err = s.opts.Store.Enroll(r.Context(), input.Subject, input.State)
		case "review":
			var principal agency.ReviewerPrincipal
			principal, err = s.opts.Store.OperatorServicePrincipal(r.Context())
			if err == nil {
				var result agency.VersionedRequest
				result, err = s.opts.Store.TransitionRequest(r.Context(), principal, input.RequestID, input.ExpectedVersion, input.IdempotencyKey, agency.ReviewDecision{Action: input.Decision, AuditLabel: input.Operator, Schedule: input.Schedule})
				if errors.Is(err, agency.ErrConflict) && result.ID != "" {
					transport.JSON(w, http.StatusConflict, result)
					return
				}
			}
		case "grant":
			if input.ExpectedVersion < 1 || input.IdempotencyKey == "" {
				http.Error(w, "Use expected_version and idempotency_key.", http.StatusPreconditionRequired)
				return
			}
			var principal agency.ReviewerPrincipal
			principal, err = s.opts.Store.OperatorServicePrincipal(r.Context())
			if err == nil {
				var inspection agency.Inspection
				inspection, err = s.opts.Store.Inspect(r.Context(), input.Subject)
				if err == nil {
					action := input.Decision
					if action == "" {
						action = map[string]string{"active": "resume", "suspended": "suspend", "revoked": "revoke"}[input.State]
					}
					var result agency.ReviewedGrant
					result, err = s.opts.Store.ReviewGrant(r.Context(), principal, inspection.AccountID, input.ExpectedVersion, input.IdempotencyKey, agency.GrantDecision{Action: action})
					if errors.Is(err, agency.ErrConflict) && result.AccountID != "" {
						transport.JSON(w, 409, result)
						return
					}
				}
			}
		case "migrate":
			err = s.opts.Store.MigrateSubject(r.Context(), input.Operator, input.OldSubject, input.NewSubject)
		}
		if err != nil {
			operationError(w, err)
			return
		}
		transport.JSON(w, 200, map[string]bool{"ok": true})
	}
}
