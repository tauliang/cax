package gateway

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transient"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

func allowedAction(action string) bool {
	switch action {
	case "status", "request_access", "read_request", "cancel_request", "information_handoff", "launch", "view_resource", "logout":
		return true
	default:
		return false
	}
}
func agencyAllowsAction(agency Agency, action string) bool {
	return (allowedAction(action) || action == "subscribe" && agency.LifecycleEvents) && (action != "information_handoff" || agency.InformationResponse)
}

func (g *Gateway) assertion(w http.ResponseWriter, r *http.Request) {
	caller, ok := caxCaller(w, r)
	if !ok {
		return
	}
	var request federation.AssertionRequest
	if !transport.Decode(w, r, &request) {
		return
	}
	agency, ok := g.opts.Agencies[request.AgencyId]
	if !ok || request.ServiceId != agency.ServiceID || !agencyAllowsAction(agency, request.Action) || !bounded(request.Purpose) || !bounded(request.Nonce) || !bounded(request.ContextHandle) {
		invalidConsent(w)
		return
	}
	var consent federation.ConsentManifest
	if err := trust.Verify(request.ConsentManifest, g.opts.CAXSigning, "cax-consent+jws", &consent); err != nil {
		invalidConsent(w)
		return
	}
	now := g.opts.Now()
	if consent.ContextHandle != request.ContextHandle || consent.AgencyID != request.AgencyId || consent.ServiceID != request.ServiceId || consent.Action != request.Action || consent.Purpose != request.Purpose || !bounded(consent.ConsentID) || consent.IssuedAt.IsZero() || consent.IssuedAt.After(now) || !now.Before(consent.ExpiresAt) || !consent.ExpiresAt.After(consent.IssuedAt) || consent.ExpiresAt.Sub(consent.IssuedAt) > time.Minute {
		invalidConsent(w)
		return
	}
	g.resetMu.Lock()
	defer g.resetMu.Unlock()
	ctx, ok := g.contexts.Get(request.ContextHandle)
	if !ok || ctx.Replacement != "" || !g.opts.Now().Before(ctx.ExpiresAt) {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	current, ok := ctx.Consents[request.ServiceId]
	if !ok || !current.Active || !now.Before(current.ExpiresAt) || current.Generation != consent.Generation || current.ConsentID != consent.ConsentID {
		invalidConsent(w)
		return
	}
	subject, err := trust.DeriveSubject(agency.Derivation, ctx.Identity.Issuer, ctx.Identity.Subject, g.opts.CSPID, request.AgencyId)
	if err != nil {
		unavailable(w)
		return
	}
	sid, err := g.consentSessionID(current)
	if err != nil {
		unavailable(w)
		return
	}
	expiry := now.Add(time.Minute)
	if ctx.ExpiresAt.Before(expiry) {
		expiry = ctx.ExpiresAt
	}
	if consent.ExpiresAt.Before(expiry) {
		expiry = consent.ExpiresAt
	}
	assertion := trust.Assertion{Claims: jwt.Claims{Issuer: federation.GatewayIssuer, Subject: subject, Audience: jwt.Audience{request.AgencyId}, IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(expiry), ID: opaque()}, CSPID: g.opts.CSPID, AgencyID: request.AgencyId, ServiceID: request.ServiceId, Action: request.Action, Purpose: request.Purpose, Nonce: request.Nonce, SessionID: sid, Assurance: ctx.Identity.Assurance, Confirmation: trust.Confirmation{Thumbprint: caller}}
	if request.Action == "subscribe" {
		leaseExpiry := now.Add(contextIdle).Truncate(time.Second)
		for _, bound := range []time.Time{ctx.ExpiresAt, current.ExpiresAt, g.opts.MetadataExpiresAt} {
			if bound.IsZero() {
				invalidConsent(w)
				return
			}
			if bound.Before(leaseExpiry) {
				leaseExpiry = bound
			}
		}
		if !now.Before(leaseExpiry) {
			invalidConsent(w)
			return
		}
		assertion.SubscriptionLease = &trust.SubscriptionLease{ConsentID: current.ConsentID, Generation: int64(current.Generation), ExpiresAt: leaseExpiry}
	}
	envelope, err := trust.Seal(assertion, g.opts.Keys.Signing, agency.Encryption)
	if err != nil {
		unavailable(w)
		return
	}
	if err := g.agencySessions.Put(sid, agencyContext{ContextHandle: request.ContextHandle, AgencyID: request.AgencyId, ServiceID: request.ServiceId, ConsentID: consent.ConsentID, Generation: consent.Generation}); err != nil && !errors.Is(err, transient.ErrExists) {
		unavailable(w)
		return
	}
	transport.JSON(w, 200, federation.Envelope{Payload: envelope})
}

func invalidConsent(w http.ResponseWriter) {
	transport.Error(w, 400, "invalid_consent", "The signed consent does not authorize this request.")
}

func (g *Gateway) logout(w http.ResponseWriter, r *http.Request) {
	caller, ok := caxCaller(w, r)
	if !ok {
		return
	}
	var request federation.ContextRequest
	if !transport.Decode(w, r, &request) {
		return
	}
	if !bounded(request.ContextHandle) {
		transport.Error(w, 400, "invalid_context", "The context is invalid.")
		return
	}
	g.resetMu.Lock()
	defer g.resetMu.Unlock()
	for handle := request.ContextHandle; handle != ""; {
		ctx, ok := g.contexts.Peek(handle)
		if !ok {
			break
		}
		if ctx.Replacement != "" && !equal(ctx.ReplacementCaller, caller) {
			transport.Error(w, 403, "forbidden", "Not authorized.")
			return
		}
		g.contexts.Delete(handle)
		handle = ctx.Replacement
		if handle != "" && !g.opts.Now().Before(ctx.ReplacementUntil) {
			handle = ""
		}
		for _, consent := range ctx.Consents {
			if sid, err := g.consentSessionID(consent); err == nil {
				g.agencySessions.Delete(sid)
			}
		}
	}
	g.contexts.Delete(request.ContextHandle)
	w.WriteHeader(http.StatusNoContent)
}

func (g *Gateway) contextStatus(w http.ResponseWriter, r *http.Request) {
	agency := ""
	for id := range g.opts.Agencies {
		if _, err := transport.Caller(r, id); err == nil {
			agency = id
			break
		}
	}
	if agency == "" {
		transport.Error(w, 403, "forbidden", "Not authorized.")
		return
	}
	var request federation.AgencySessionRequest
	if !transport.Decode(w, r, &request) {
		return
	}
	g.resetMu.Lock()
	defer g.resetMu.Unlock()
	active := false
	if bounded(request.SessionID) {
		if linked, ok := g.agencySessions.Get(request.SessionID); ok && linked.AgencyID == agency {
			ctx, exists := g.contexts.Peek(linked.ContextHandle)
			consent := ctx.Consents[linked.ServiceID]
			active = exists && consent.Active && consent.Generation == linked.Generation && consent.ConsentID == linked.ConsentID && g.opts.Now().Before(consent.ExpiresAt)
		}
	}
	transport.JSON(w, 200, federation.ContextStatus{Active: active})
}
