package gateway

import (
	"net/http"
	"slices"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/identity"
	"github.com/tauliang/cax/internal/transport"
)

// VerificationClient is an explicit, registered-profile capability. Implementations
// must validate returned evidence; AuthURL alone never advertises reauthentication.
// The basic real Login.gov and ID.me adapters deliberately do not implement it.
type VerificationClient interface {
	Client
	SupportsVerification(federation.ActionRequirement) bool
	VerifiedEvidence(identity.Identity, federation.ActionRequirement, time.Time) bool
}

type verification struct {
	Handle      string
	Request     federation.VerificationBinding
	Caller      string
	Epoch       uint64
	Requirement federation.ActionRequirement
	Result      federation.GatewaySession
	Code        string
}

func (g *Gateway) verificationParent(v verification) (privateContext, bool) {
	c, ok := g.contexts.Peek(v.Request.ContextHandle)
	consent := c.Consents[v.Request.ServiceID]
	return c, ok && (v.Handle == "" || c.Verification == v.Handle) && c.Replacement == "" && v.Epoch == g.epoch.Load() && g.opts.Now().Before(v.Request.ExpiresAt) && g.opts.Now().Before(c.ExpiresAt) && consent.Active && consent.ConsentID == v.Request.ConsentID && consent.Generation == v.Request.Generation && g.opts.Now().Before(consent.ExpiresAt)
}
func (g *Gateway) liveVerification(handle string) bool {
	v, ok := g.verifications.Peek(handle)
	if !ok {
		return false
	}
	_, ok = g.verificationParent(v)
	return ok
}
func (g *Gateway) beginVerification(w http.ResponseWriter, r *http.Request) {
	caller, ok := caxCaller(w, r)
	if !ok {
		return
	}
	if !g.opts.VerificationContinuation {
		transport.Error(w, 403, "verification_unsupported", "This provider profile cannot meet the requirement. Contact the agency.")
		return
	}
	var input federation.VerificationBinding
	if !transport.Decode(w, r, &input) {
		return
	}
	agency, ok := g.opts.Agencies[input.AgencyID]
	if !ok || agency.ServiceID != input.ServiceID || !bounded(input.State) || !bounded(input.Binding) || !bounded(input.Intent) || !bounded(input.ContextHandle) || !bounded(input.ConsentID) || input.Generation == 0 || !g.opts.Now().Before(input.ExpiresAt) {
		invalidLogin(w)
		return
	}
	var requirement federation.ActionRequirement
	for _, rule := range agency.ActionRequirements {
		if rule.Action == input.Action {
			requirement = rule
		}
	}
	requirement.IAL = max(requirement.IAL, agency.MinIAL)
	requirement.AAL = max(requirement.AAL, agency.MinAAL)
	requirement.FAL = max(requirement.FAL, agency.MinFAL)
	client, supported := g.opts.Client.(VerificationClient)
	if !supported || !requirement.Valid() || requirement.Version != "2.0.0" || requirement.VerificationCapability != "provider_continuation" || !slices.Contains(requirement.AcceptedCSPs, g.opts.CSPID) || !client.SupportsVerification(requirement) {
		transport.Error(w, 403, "verification_unsupported", "This provider profile cannot meet the requirement. Contact the agency.")
		return
	}
	g.resetMu.Lock()
	defer g.resetMu.Unlock()
	v := verification{Request: input, Caller: caller, Epoch: g.epoch.Load(), Requirement: requirement}
	parent, ok := g.verificationParent(v)
	if !ok {
		invalidLogin(w)
		return
	}
	for _, bound := range []time.Time{g.opts.Now().Add(loginLifetime), parent.ExpiresAt, parent.Consents[input.ServiceID].ExpiresAt} {
		if bound.Before(v.Request.ExpiresAt) {
			v.Request.ExpiresAt = bound
		}
	}
	handle, transaction := opaque(), opaque()
	v.Handle = handle
	if g.verifications.Put(handle, v) != nil {
		unavailable(w)
		return
	}
	original := loginTransaction{Verification: handle, State: input.State, Binding: binding(input.Binding), Caller: caller, ExpiresAt: v.Request.ExpiresAt, Epoch: v.Epoch}
	if g.transactions.Put(transaction, original) != nil {
		g.verifications.Delete(handle)
		unavailable(w)
		return
	}
	g.contexts.Update(input.ContextHandle, func(c privateContext) privateContext { c.Verification = handle; return c })
	transport.JSON(w, 200, federation.VerificationStart{Handle: handle, Transaction: transaction, ExpiresAt: v.Request.ExpiresAt})
}
func (g *Gateway) completeVerification(w http.ResponseWriter, r *http.Request) {
	g.redeemVerification(w, r, false)
}
func (g *Gateway) recoverVerification(w http.ResponseWriter, r *http.Request) {
	g.redeemVerification(w, r, true)
}
func (g *Gateway) redeemVerification(w http.ResponseWriter, r *http.Request, recover bool) {
	caller, ok := caxCaller(w, r)
	if !ok {
		return
	}
	var in federation.VerificationComplete
	if !transport.Decode(w, r, &in) {
		return
	}
	g.resetMu.Lock()
	defer g.resetMu.Unlock()
	v, ok := g.verifications.Peek(in.Handle)
	if !ok || v.Epoch != g.epoch.Load() || !g.opts.Now().Before(v.Request.ExpiresAt) || !equal(caller, v.Caller) || !equal(in.State, v.Request.State) || !equal(in.Binding, v.Request.Binding) || !bounded(in.Code) {
		invalidLogin(w)
		return
	}
	if v.Result.ContextHandle != "" {
		result, live := g.contexts.Peek(v.Result.ContextHandle)
		consent := result.Consents[v.Request.ServiceID]
		if !recover || !live || result.Replacement != "" || !consent.Active || consent.Generation != v.Request.Generation || consent.ConsentID != v.Request.ConsentID || !equal(v.Code, in.Code) {
			invalidLogin(w)
			return
		}
		transport.JSON(w, 200, v.Result)
		return
	}
	parent, ok := g.verificationParent(v)
	if !ok {
		invalidLogin(w)
		return
	}
	completed, ok := g.completions.Peek(in.Code)
	if !ok || completed.Original.Verification != in.Handle || !equal(completed.Original.Binding, binding(in.Binding)) || !equal(completed.Original.State, in.State) || !equal(completed.Original.Caller, caller) {
		invalidLogin(w)
		return
	}
	completed, ok = g.completions.Take(in.Code)
	if !ok {
		invalidLogin(w)
		return
	}
	client, supported := g.opts.Client.(VerificationClient)
	if !supported || !equal(parent.Identity.Issuer, completed.Identity.Issuer) || !equal(parent.Identity.Subject, completed.Identity.Subject) || !client.VerifiedEvidence(completed.Identity, v.Requirement, g.opts.Now()) {
		g.verifications.Delete(in.Handle)
		invalidLogin(w)
		return
	}
	handle := opaque()
	next := privateContext{Identity: completed.Identity, ExpiresAt: parent.ExpiresAt, Consents: map[string]federation.ConsentUpdate{}}
	for service, consent := range parent.Consents {
		if consent.Active && g.opts.Now().Before(consent.ExpiresAt) {
			consent.ContextHandle = handle
			next.Consents[service] = consent
		}
	}
	if g.contexts.Put(handle, next) != nil {
		unavailable(w)
		return
	}
	// Retain a bounded revocation-only link so a lost response cannot disable
	// logout/withdrawal. It cannot issue assertions or authorize another login.
	for _, consent := range parent.Consents {
		if sid, err := g.consentSessionID(consent); err == nil {
			g.agencySessions.Delete(sid)
		}
	}
	g.contexts.Update(v.Request.ContextHandle, func(c privateContext) privateContext {
		c.Replacement = handle
		c.ReplacementUntil = v.Request.ExpiresAt
		c.ReplacementCaller = v.Caller
		c.Consents = nil
		c.Identity = identity.Identity{}
		return c
	})
	v.Result = sessionResponse(handle, next)
	v.Code = in.Code
	g.verifications.Update(in.Handle, func(verification) verification { return v })
	transport.JSON(w, 200, v.Result)
}
