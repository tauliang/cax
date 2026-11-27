package portal

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.ready.Load() || !s.opts.Now().Before(s.opts.ValidUntil) {
		unavailable(w)
		return
	}
	state, secret := random(), random()
	bound := hash(secret)
	var started federation.LoginStart
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if old, previous, ok := s.browser(r); ok {
		if !s.markClosing(old) {
			unavailable(w)
			return
		}
		retireErr := post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/logout", federation.ContextRequest{ContextHandle: previous.Context}, nil)
		s.retireSubscriptions(ctx, previous)
		if retireErr != nil {
			unavailable(w)
			return
		}
		s.sessions.Delete(old)
		http.SetCookie(w, s.cookie("cax_session", "", -time.Second))
	}
	if err := post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/login-transactions", federation.LoginRequest{State: state, Binding: bound, ReturnURL: s.opts.PortalURL + "/auth/complete"}, &started); err != nil || !opaque(started.Transaction, 32, 128) {
		unavailable(w)
		return
	}
	if err := s.flows.Put(state, flow{Binding: bound, ExpiresAt: s.opts.Now().Add(5 * time.Minute)}); err != nil {
		unavailable(w)
		return
	}
	http.SetCookie(w, s.cookie("cax_flow", secret, 5*time.Minute))
	http.Redirect(w, r, s.opts.GatewayPublicURL+"/auth/start?transaction="+url.QueryEscape(started.Transaction), http.StatusFound)
}

func (s *Server) complete(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	cookie, err := r.Cookie("cax_flow")
	if err != nil || !opaque(state, 32, 128) || !opaque(cookie.Value, 32, 128) {
		invalid(w)
		return
	}
	transaction, ok := s.flows.Get(state)
	if !ok || !equal(transaction.Binding, hash(cookie.Value)) || !s.opts.Now().Before(transaction.ExpiresAt) {
		invalid(w)
		return
	}
	transaction, ok = s.flows.Take(state)
	if !ok {
		invalid(w)
		return
	}
	http.SetCookie(w, s.cookie("cax_flow", "", -time.Second))
	if reason := r.URL.Query().Get("error"); reason != "" {
		if reason != "cancelled" {
			reason = "authentication_failed"
		}
		http.Redirect(w, r, s.opts.PortalURL+"/?auth_error="+reason, 303)
		return
	}
	code := r.URL.Query().Get("code")
	if !opaque(code, 16, 256) {
		invalid(w)
		return
	}
	if !s.opts.Now().Before(s.opts.ValidUntil) {
		unavailable(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if old, previous, ok := s.browser(r); ok {
		if !s.markClosing(old) {
			unavailable(w)
			return
		}
		retireErr := post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/logout", federation.ContextRequest{ContextHandle: previous.Context}, nil)
		s.retireSubscriptions(ctx, previous)
		if retireErr != nil {
			unavailable(w)
			return
		}
		s.sessions.Delete(old)
		http.SetCookie(w, s.cookie("cax_session", "", -time.Second))
	}
	var contextSession federation.GatewaySession
	if err := post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/redeem", federation.RedeemRequest{Code: code, State: state, Binding: transaction.Binding}, &contextSession); err != nil || !opaque(contextSession.ContextHandle, 32, 128) || !s.opts.Now().Before(contextSession.ExpiresAt) || !s.opts.Now().Before(s.opts.ValidUntil) {
		unavailable(w)
		return
	}
	id := random()
	stateValue := session{Context: contextSession.ContextHandle, CSRF: random(), ExpiresAt: earliest(contextSession.ExpiresAt, s.opts.Now().Add(time.Hour)), Generation: 1, Consents: map[string]consent{}, Cache: map[string]cachedStatus{}}
	if err := s.sessions.Put(id, stateValue); err != nil {
		unavailable(w)
		return
	}
	http.SetCookie(w, s.cookie("cax_session", id, stateValue.ExpiresAt.Sub(s.opts.Now())))
	http.Redirect(w, r, s.opts.PortalURL+"/my-services", 303)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	id, state, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	if !s.markClosing(id) {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	err := post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/logout", federation.ContextRequest{ContextHandle: state.Context}, nil)
	s.retireSubscriptions(ctx, state)
	if err != nil {
		unavailable(w)
		return
	}
	s.sessions.Delete(id)
	http.SetCookie(w, s.cookie("cax_session", "", -time.Second))
	http.SetCookie(w, s.cookie("cax_flow", "", -time.Second))
	w.WriteHeader(204)
}

func (s *Server) markClosing(id string) bool {
	return s.sessions.Update(id, func(current session) session {
		if current.Closing {
			return current
		}
		current = clone(current)
		current.Closing = true
		current.Attempts = map[string]pendingAttempt{}
		current.OperationGenerations = map[string]uint64{}
		current.Bundles = map[string][]string{}
		current.ManualServices = nil
		current.SelectionRevision++
		current.Generation++
		current.Consents = map[string]consent{}
		current.Subscriptions = nil
		current.RetiredSubscriptions = nil
		current.PendingConsents = map[string]bool{}
		current.Cache = map[string]cachedStatus{}
		return current
	})
}

func (s *Server) grantConsent(w http.ResponseWriter, r *http.Request) {
	id, state, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	if !s.opts.Now().Before(s.opts.ValidUntil) {
		unavailable(w)
		return
	}
	var input contracts.ConsentInput
	if !s.input(w, r, "ConsentInput", &input) {
		return
	}
	for _, service := range input.ServiceIds {
		if _, ok := s.agencies[service]; !ok {
			invalid(w)
			return
		}
	}
	consentID := random()
	reserved := false
	var captured session
	if !s.sessions.Update(id, func(current session) session {
		if current.Closing || current.Generation != state.Generation {
			return current
		}
		for _, service := range input.ServiceIds {
			if active, pending := current.PendingConsents[service]; pending && !active {
				return current
			}
		}
		current = clone(current)
		owners := selectionOwners(current)
		for _, service := range input.ServiceIds {
			if !owners[service] {
				current.ManualServices = append(current.ManualServices, service)
				current.SelectionRevision++
			}
		}
		for _, service := range input.ServiceIds {
			if _, exists := current.Consents[service]; exists {
				continue
			}
			if _, pending := current.PendingConsents[service]; !pending {
				current.Bindings[service] = ConsentBinding{ID: random(), Generation: current.Bindings[service].Generation + 1}
				current.Revisions[service]++
				current.PendingConsents[service] = true
				current.SelectionRevision++
				delete(current.Cache, service)
			}
		}
		captured = current
		reserved = true
		return current
	}) {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	if !reserved {
		transport.Error(w, 409, "conflict", "Finish the pending disconnect before reconnecting.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	for _, service := range input.ServiceIds {
		if _, exists := captured.Consents[service]; exists {
			continue
		}
		if err := s.syncConsent(ctx, id, captured, service, true); err != nil {
			operationError(w, err)
			return
		}
		committed := false
		s.sessions.Update(id, func(current session) session {
			if current.Closing || current.Generation != captured.Generation || current.Bindings[service] != captured.Bindings[service] || !current.PendingConsents[service] {
				return current
			}
			current = clone(current)
			current.Consents[service] = consent{ConsentBinding: current.Bindings[service], ExpiresAt: current.ExpiresAt}
			delete(current.PendingConsents, service)
			current.SelectionRevision++
			committed = true
			return current
		})
		if !committed {
			forbidden(w)
			return
		}
		s.registerSubscription(ctx, id, service)
	}
	transport.JSON(w, 200, contracts.Consent{Id: consentID, ServiceIds: input.ServiceIds, Purpose: contracts.ConsentPurposeStatus, ExpiresAt: state.ExpiresAt})
}

func (s *Server) withdrawConsent(w http.ResponseWriter, r *http.Request) {
	id, _, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	service := r.PathValue("service")
	if _, ok := s.agencies[service]; !ok {
		http.NotFound(w, r)
		return
	}
	var captured session
	if !s.sessions.Update(id, func(current session) session {
		current = clone(current)
		retireService(&current, service)
		current.ManualServices = slices.DeleteFunc(current.ManualServices, func(id string) bool { return id == service })
		for owner, ids := range current.Bundles {
			current.Bundles[owner] = slices.DeleteFunc(ids, func(id string) bool { return id == service })
		}
		current.SelectionRevision++
		captured = current
		return current
	}) {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	if _, pending := captured.PendingConsents[service]; pending {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.finishRetirement(ctx, id, captured, service); err != nil {
			operationError(w, err)
			return
		}
	}
	w.WriteHeader(204)
}

func (s *Server) syncConsent(parent context.Context, id string, state session, service string, active bool) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	binding := state.Bindings[service]
	signed, err := trust.Sign(federation.ConsentUpdate{ContextHandle: state.Context, AgencyID: s.agencies[service].ID, ServiceID: service, ConsentID: binding.ID, Generation: binding.Generation, Active: active, IssuedAt: s.opts.Now(), ExpiresAt: state.ExpiresAt}, s.opts.Keys.Signing, "cax-consent-update+jws")
	if err != nil {
		return err
	}
	err = post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/consents", federation.Envelope{Payload: signed}, nil)
	if errorStatus(err) == http.StatusUnauthorized {
		s.expireContext(id, state)
	}
	return err
}

func (s *Server) expireContext(id string, captured session) {
	s.sessions.DeleteIf(id, func(current session) bool {
		return current.Context == captured.Context && current.Generation == captured.Generation
	})
}
