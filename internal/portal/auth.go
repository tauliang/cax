package portal

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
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
		if err := post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/logout", federation.ContextRequest{ContextHandle: previous.Context}, nil); err != nil {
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
		current.Generation++
		current.Consents = map[string]consent{}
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
	expires := state.ExpiresAt
	if !s.sessions.Update(id, func(current session) session {
		current = clone(current)
		current.Generation++
		for _, service := range input.ServiceIds {
			current.Consents[service] = consent{ID: consentID, ExpiresAt: expires}
			delete(current.Cache, service)
		}
		return current
	}) {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	transport.JSON(w, 200, contracts.Consent{Id: consentID, ServiceIds: input.ServiceIds, Purpose: contracts.ConsentPurposeStatus, ExpiresAt: expires})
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
	if !s.sessions.Update(id, func(current session) session {
		current = clone(current)
		current.Generation++
		delete(current.Consents, service)
		delete(current.Cache, service)
		return current
	}) {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	w.WriteHeader(204)
}
