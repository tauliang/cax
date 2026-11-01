package gateway

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

// Consent authority is bounded by the configured service set and stored inside
// the expiring private context. A tombstone can never be evicted independently
// of its parent context; delayed signed manifests cannot recreate authority.
func (g *Gateway) consentUpdate(w http.ResponseWriter, r *http.Request) {
	caller, ok := caxCaller(w, r)
	if !ok {
		return
	}
	var envelope federation.Envelope
	if !transport.Decode(w, r, &envelope) {
		return
	}
	var raw json.RawMessage
	if trust.Verify(envelope.Payload, g.opts.CAXSigning, "cax-consent-update+jws", &raw) != nil || g.validator.Check("ConsentUpdate", raw) != nil {
		invalidConsent(w)
		return
	}
	var update federation.ConsentUpdate
	if json.Unmarshal(raw, &update) != nil {
		invalidConsent(w)
		return
	}
	agency, ok := g.opts.Agencies[update.AgencyID]
	now := g.opts.Now()
	if !ok || agency.ServiceID != update.ServiceID || !bounded(update.ContextHandle) || !bounded(update.ConsentID) || update.Generation == 0 || update.IssuedAt.IsZero() || update.IssuedAt.After(now) || !now.Before(update.IssuedAt.Add(time.Minute)) || !now.Before(update.ExpiresAt) || update.ExpiresAt.After(now.Add(contextLifetime)) {
		invalidConsent(w)
		return
	}
	g.resetMu.Lock()
	defer g.resetMu.Unlock()
	ctx, ok := g.contexts.Get(update.ContextHandle)
	for ok && ctx.Replacement != "" && !update.Active && g.opts.Now().Before(ctx.ReplacementUntil) && equal(ctx.ReplacementCaller, caller) {
		update.ContextHandle = ctx.Replacement
		ctx, ok = g.contexts.Get(update.ContextHandle)
	}
	if !ok || ctx.Replacement != "" {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	if update.ExpiresAt.After(ctx.ExpiresAt) {
		invalidConsent(w)
		return
	}
	old, exists := ctx.Consents[update.ServiceID]
	if exists && (update.Generation < old.Generation || (update.Generation == old.Generation && (update.ConsentID != old.ConsentID || update.Active != old.Active || !update.ExpiresAt.Equal(old.ExpiresAt)))) {
		transport.Error(w, 409, "conflict", "Consent generation is retired or conflicts.")
		return
	}
	if exists && update.Generation == old.Generation {
		w.WriteHeader(204)
		return
	}
	if exists {
		if sid, err := g.consentSessionID(old); err == nil {
			g.agencySessions.Delete(sid)
		}
	}
	updated := make(map[string]federation.ConsentUpdate, len(ctx.Consents)+1)
	for service, consent := range ctx.Consents {
		updated[service] = consent
	}
	updated[update.ServiceID] = update
	if !g.contexts.Update(update.ContextHandle, func(current privateContext) privateContext { current.Consents = updated; return current }) {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) consentSessionID(consent federation.ConsentUpdate) (string, error) {
	return trust.DeriveSession(g.opts.Agencies[consent.AgencyID].Derivation, consent.ContextHandle+":"+consent.ServiceID+":"+strconv.FormatUint(consent.Generation, 10)+":"+consent.ConsentID, consent.AgencyID)
}
