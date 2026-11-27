package portal

import (
	"net/http"
	"net/url"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
)

func (s *Server) informationDecision(w http.ResponseWriter, r *http.Request, id string, state session, service, request string) bool {
	var decision contracts.ServiceStatus
	_, err := s.invoke(r.Context(), id, state, service, operation{action: "information_handoff", purpose: "information_handoff", path: "/authorize", schema: "ServiceStatus", requestID: request}, &decision)
	if err != nil {
		operationError(w, err)
		return false
	}
	if !s.currentInformationDecision(decision, service) {
		unavailable(w)
		return false
	}
	if decision.Effect == contracts.EffectAssuranceRequired {
		s.offerVerification(w, r, id, state, service, operation{action: "information_handoff", purpose: "information_handoff", requestID: request}, decision)
		return false
	}
	if decision.Effect != contracts.EffectAllow {
		forbidden(w)
		return false
	}
	return true
}
func (s *Server) currentInformationDecision(decision contracts.ServiceStatus, service string) bool {
	now := s.opts.Now()
	return decision.ServiceId == service && !decision.CheckedAt.IsZero() && !decision.CheckedAt.After(now) && decision.ValidUntil.After(decision.CheckedAt) && now.Before(decision.ValidUntil)
}
func (s *Server) startInformation(w http.ResponseWriter, r *http.Request) {
	if !s.opts.InformationResponse {
		http.NotFound(w, r)
		return
	}
	id, state, route, ok := s.service(w, r, true)
	if !ok {
		return
	}
	request := r.PathValue("request")
	if !opaque(request, 16, 128) {
		invalid(w)
		return
	}
	var input contracts.InformationStartInput
	if !s.input(w, r, "InformationStartInput", &input) {
		return
	}
	if !input.Confirmed || input.ExpectedVersion < 1 {
		invalid(w)
		return
	}
	if !s.informationDecision(w, r, id, state, route.ServiceID, request) {
		return
	}
	token := random()
	expires := earliest(s.opts.Now().Add(30*time.Second), state.ExpiresAt, state.Consents[route.ServiceID].ExpiresAt, s.opts.ValidUntil)
	if err := s.informationHandoffs.Put(token, informationHandoff{Session: id, Service: route.ServiceID, Request: request, Version: input.ExpectedVersion, Generation: state.Generation, Binding: state.Bindings[route.ServiceID], Revision: state.Revisions[route.ServiceID], ExpiresAt: expires}); err != nil {
		unavailable(w)
		return
	}
	transport.JSON(w, 200, contracts.Launch{Url: s.opts.PortalURL + "/information/" + route.ServiceID + "?intent=" + url.QueryEscape(token)})
}
func (s *Server) informationHandoff(w http.ResponseWriter, r *http.Request, token, service string) (string, session, informationHandoff, bool) {
	id, state, ok := s.authenticate(w, r, false)
	if !ok {
		return "", session{}, informationHandoff{}, false
	}
	if !opaque(token, 32, 128) {
		invalid(w)
		return "", session{}, informationHandoff{}, false
	}
	intent, ok := s.informationHandoffs.Get(token)
	if !ok || intent.Session != id || intent.Service != service || intent.Generation != state.Generation || intent.Binding != state.Bindings[service] || intent.Revision != state.Revisions[service] || !s.opts.Now().Before(intent.ExpiresAt) || !s.current(id, state, service) {
		invalid(w)
		return "", session{}, informationHandoff{}, false
	}
	return id, state, intent, true
}
func (s *Server) redirectInformation(w http.ResponseWriter, r *http.Request) {
	if !s.opts.InformationResponse {
		http.NotFound(w, r)
		return
	}
	token, service := r.URL.Query().Get("intent"), r.PathValue("service")
	_, _, intent, ok := s.informationHandoff(w, r, token, service)
	if !ok {
		return
	}
	if intent.Started {
		invalid(w)
		return
	}
	started := false
	s.informationHandoffs.Update(token, func(current informationHandoff) informationHandoff {
		if !current.Started {
			current.Started = true
			started = true
		}
		return current
	})
	if !started {
		invalid(w)
		return
	}
	http.Redirect(w, r, s.agencies[service].PublicURL+"/information/start?state="+url.QueryEscape(token), http.StatusSeeOther)
}
func (s *Server) completeInformation(w http.ResponseWriter, r *http.Request) {
	if !s.opts.InformationResponse {
		http.NotFound(w, r)
		return
	}
	token, service, challenge := r.URL.Query().Get("state"), r.URL.Query().Get("service_id"), r.URL.Query().Get("challenge")
	if !canonicalChallenge(challenge) {
		invalid(w)
		return
	}
	id, state, intent, ok := s.informationHandoff(w, r, token, service)
	if !ok {
		return
	}
	if !intent.Started {
		invalid(w)
		return
	}
	if _, ok = s.informationHandoffs.Take(token); !ok {
		invalid(w)
		return
	}
	if !s.informationDecision(w, r, id, state, service, intent.Request) {
		return
	}
	var result federation.LaunchResult
	expires, err := s.invoke(r.Context(), id, state, service, operation{action: "information_handoff", purpose: "information_handoff", path: "/information-intents", schema: "LaunchIntent", requestID: intent.Request, expectedVersion: intent.Version, confirmed: true, challenge: challenge}, &result)
	if err != nil {
		operationError(w, err)
		return
	}
	now := s.opts.Now()
	if !opaque(result.Intent, 32, 128) || !now.Before(result.ExpiresAt) || result.ExpiresAt.After(now.Add(30*time.Second)) || result.ExpiresAt.After(expires) || !now.Before(intent.ExpiresAt) || !s.currentData(id, state, service) {
		unavailable(w)
		return
	}
	http.Redirect(w, r, s.agencies[service].PublicURL+"/information/complete?code="+url.QueryEscape(result.Intent), http.StatusSeeOther)
}

func (s *Server) readVersionedRequest(w http.ResponseWriter, r *http.Request) {
	if !s.opts.InformationResponse {
		http.NotFound(w, r)
		return
	}
	id, state, route, ok := s.service(w, r, false)
	if !ok {
		return
	}
	request := r.PathValue("request")
	if !opaque(request, 16, 128) {
		invalid(w)
		return
	}
	var decision contracts.ServiceStatus
	if _, err := s.invoke(r.Context(), id, state, route.ServiceID, operation{action: "read_request", purpose: "status", path: "/authorize", schema: "ServiceStatus", requestID: request}, &decision); err != nil {
		operationError(w, err)
		return
	}
	if !s.currentInformationDecision(decision, route.ServiceID) {
		unavailable(w)
		return
	}
	if decision.Effect == contracts.EffectAssuranceRequired {
		s.offerVerification(w, r, id, state, route.ServiceID, operation{action: "read_request", purpose: "status", requestID: request}, decision)
		return
	}
	if decision.Effect != contracts.EffectAllow {
		forbidden(w)
		return
	}
	var result contracts.AccessRequestV2
	_, err := s.invoke(r.Context(), id, state, route.ServiceID, operation{action: "read_request", purpose: "status", path: "/access-requests/" + url.PathEscape(request), schema: "AccessRequestV2", requestID: request, versioned: true}, &result)
	if err != nil {
		operationError(w, err)
		return
	}
	if result.Id != request || result.Version < 1 {
		unavailable(w)
		return
	}
	transport.JSON(w, 200, result)
}

func (s *Server) cancelVersionedRequest(w http.ResponseWriter, r *http.Request) {
	if !s.opts.InformationResponse {
		http.NotFound(w, r)
		return
	}
	id, state, route, ok := s.service(w, r, true)
	if !ok {
		return
	}
	request := r.PathValue("request")
	key := r.Header.Get("Idempotency-Key")
	if !opaque(request, 16, 128) || !opaque(key, 16, 128) {
		invalid(w)
		return
	}
	var input contracts.VersionPrecondition
	if !s.input(w, r, "VersionPrecondition", &input) {
		return
	}
	if input.ExpectedVersion < 1 {
		invalid(w)
		return
	}
	var decision contracts.ServiceStatus
	if _, err := s.invoke(r.Context(), id, state, route.ServiceID, operation{action: "cancel_request", purpose: "cancel_request", path: "/authorize", schema: "ServiceStatus", requestID: request}, &decision); err != nil {
		operationError(w, err)
		return
	}
	if !s.currentInformationDecision(decision, route.ServiceID) {
		unavailable(w)
		return
	}
	if decision.Effect == contracts.EffectAssuranceRequired {
		s.offerVerification(w, r, id, state, route.ServiceID, operation{action: "cancel_request", purpose: "cancel_request", requestID: request, expectedVersion: input.ExpectedVersion, idempotencyKey: key, versioned: true}, decision)
		return
	}
	if decision.Effect != contracts.EffectAllow {
		forbidden(w)
		return
	}
	intent, generation, valid := operationProtocol(r)
	if !valid {
		invalid(w)
		return
	}
	var result contracts.AccessRequestV2
	op, valid := s.reserveAttempt(id, state, route.ServiceID, operation{intent: intent, generation: generation, action: "cancel_request", purpose: "cancel_request", path: "/access-requests/" + url.PathEscape(request) + "/cancel", schema: "AccessRequestV2", requestID: request, idempotencyKey: key, expectedVersion: input.ExpectedVersion, versioned: true})
	if !valid {
		forbidden(w)
		return
	}
	_, err := s.invoke(r.Context(), id, state, route.ServiceID, op, &result)
	if err != nil {
		s.finishAttempt(id, state, route.ServiceID, op, err)
		operationError(w, err)
		return
	}
	if result.Id != request || result.State != "cancelled" || result.Version < 1 {
		unavailable(w)
		return
	}
	s.finishAttempt(id, state, route.ServiceID, op, nil)
	s.sessions.Update(id, func(current session) session {
		if !sameData(current, state, route.ServiceID) {
			return current
		}
		current = clone(current)
		current.Revisions[route.ServiceID]++
		delete(current.Cache, route.ServiceID)
		return current
	})
	transport.JSON(w, 200, result)
}
