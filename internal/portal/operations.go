package portal

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
)

func (s *Server) service(w http.ResponseWriter, r *http.Request, mutation bool) (string, session, *route, bool) {
	id, state, ok := s.authenticate(w, r, mutation)
	if !ok {
		return "", session{}, nil, false
	}
	service := r.PathValue("service")
	agency := s.agencies[service]
	if agency == nil {
		http.NotFound(w, r)
		return "", session{}, nil, false
	}
	bound, ok := state.Consents[service]
	if !ok || !s.opts.Now().Before(bound.ExpiresAt) {
		forbidden(w)
		return "", session{}, nil, false
	}
	if !s.opts.Now().Before(s.opts.ValidUntil) {
		unavailable(w)
		return "", session{}, nil, false
	}
	return id, state, agency, true
}

func (s *Server) createRequest(w http.ResponseWriter, r *http.Request) {
	id, state, agency, ok := s.service(w, r, true)
	if !ok {
		return
	}
	var input contracts.TransactionInput
	if !s.input(w, r, "TransactionInput", &input) {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if !input.Confirmed || input.Purpose != contracts.TransactionInputPurposeRequestAccess || !opaque(key, 16, 128) {
		invalid(w)
		return
	}
	intent, generation, valid := operationProtocol(r)
	if !valid {
		invalid(w)
		return
	}
	s.requestOperation(w, r, id, state, agency, operation{intent: intent, generation: generation, action: "request_access", purpose: "request_access", path: "/access-requests", schema: "AccessRequest", idempotencyKey: key, confirmed: true})
}

func (s *Server) readRequest(w http.ResponseWriter, r *http.Request)   { s.ownedRequest(w, r, false) }
func (s *Server) cancelRequest(w http.ResponseWriter, r *http.Request) { s.ownedRequest(w, r, true) }
func (s *Server) ownedRequest(w http.ResponseWriter, r *http.Request, cancel bool) {
	id, state, agency, ok := s.service(w, r, cancel)
	if !ok {
		return
	}
	requestID := r.PathValue("request")
	if !opaque(requestID, 16, 128) {
		invalid(w)
		return
	}
	op := operation{action: "read_request", purpose: "status", path: "/access-requests/" + url.PathEscape(requestID), schema: "AccessRequest", requestID: requestID}
	if cancel {
		var valid bool
		op.intent, op.generation, valid = operationProtocol(r)
		if !valid {
			invalid(w)
			return
		}
		op.action = "cancel_request"
		op.purpose = "cancel_request"
		op.path += "/cancel"
		op.idempotencyKey = r.Header.Get("Idempotency-Key")
		if op.idempotencyKey != "" && !opaque(op.idempotencyKey, 16, 128) {
			invalid(w)
			return
		}
	}
	s.requestOperation(w, r, id, state, agency, op)
}

func (s *Server) requestOperation(w http.ResponseWriter, r *http.Request, id string, state session, agency *route, op operation) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if s.opts.FederationV2 {
		var decision contracts.ServiceStatus
		_, err := s.invoke(r.Context(), id, state, agency.ServiceID, operation{action: op.action, purpose: op.purpose, path: "/authorize", schema: "ServiceStatus", requestID: op.requestID}, &decision)
		if err != nil {
			operationError(w, err)
			return
		}
		if decision.ServiceId != agency.ServiceID || !s.opts.Now().Before(decision.ValidUntil) {
			unavailable(w)
			return
		}
		if decision.Effect == contracts.EffectAssuranceRequired {
			s.offerVerification(w, r, id, state, agency.ServiceID, op, decision)
			return
		}
		if decision.Effect != contracts.EffectAllow {
			forbidden(w)
			return
		}
	}
	var valid bool
	op, valid = s.reserveAttempt(id, state, agency.ServiceID, op)
	if !valid {
		forbidden(w)
		return
	}
	var result contracts.AccessRequest
	if _, err := s.invoke(r.Context(), id, state, agency.ServiceID, op, &result); err != nil {
		s.finishAttempt(id, state, agency.ServiceID, op, err)
		operationError(w, err)
		return
	}
	if result.ServiceId != agency.ServiceID || !opaque(result.Id, 16, 128) || (op.requestID != "" && result.Id != op.requestID) || result.CreatedAt.IsZero() || result.UpdatedAt.Before(result.CreatedAt) || result.UpdatedAt.After(s.opts.Now()) {
		unavailable(w)
		return
	}
	s.finishAttempt(id, state, agency.ServiceID, op, nil)
	if op.action != "read_request" {
		s.sessions.Update(id, func(current session) session {
			if !sameData(current, state, agency.ServiceID) {
				return current
			}
			current = clone(current)
			current.Revisions[agency.ServiceID]++
			delete(current.Cache, agency.ServiceID)
			return current
		})
	}
	transport.JSON(w, 200, result)
}

func (s *Server) startLaunch(w http.ResponseWriter, r *http.Request) {
	id, state, agency, ok := s.service(w, r, true)
	if !ok {
		return
	}
	var input contracts.TransactionInput
	if !s.input(w, r, "TransactionInput", &input) {
		return
	}
	if !input.Confirmed || input.Purpose != contracts.TransactionInputPurposeLaunch {
		invalid(w)
		return
	}
	var decision contracts.ServiceStatus
	if _, err := s.invoke(r.Context(), id, state, agency.ServiceID, operation{action: "launch", purpose: "launch", path: "/authorize", schema: "ServiceStatus"}, &decision); err != nil {
		operationError(w, err)
		return
	}
	if decision.ServiceId == agency.ServiceID && s.opts.Now().Before(decision.ValidUntil) && decision.Effect == contracts.EffectAssuranceRequired {
		s.offerVerification(w, r, id, state, agency.ServiceID, operation{action: "launch", purpose: "launch"}, decision)
		return
	}
	allowed := false
	for _, action := range decision.AllowedActions {
		if action == "launch" {
			allowed = true
		}
	}
	if decision.ServiceId != agency.ServiceID || decision.Effect != contracts.EffectAllow || !allowed || !s.opts.Now().Before(decision.ValidUntil) {
		forbidden(w)
		return
	}
	intent := random()
	expires := earliest(s.opts.Now().Add(30*time.Second), state.ExpiresAt, state.Consents[agency.ServiceID].ExpiresAt, s.opts.ValidUntil)
	if err := s.launches.Put(intent, launch{Session: id, Service: agency.ServiceID, Generation: state.Generation, Binding: state.Bindings[agency.ServiceID], Revision: state.Revisions[agency.ServiceID], ExpiresAt: expires}); err != nil {
		unavailable(w)
		return
	}
	transport.JSON(w, 200, contracts.Launch{Url: s.opts.PortalURL + "/launch/" + agency.ServiceID + "?intent=" + url.QueryEscape(intent)})
}

func canonicalChallenge(value string) bool {
	if len(value) != 43 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(raw) == 32
}
func (s *Server) handoff(w http.ResponseWriter, r *http.Request, token, service string) (string, session, launch, bool) {
	id, state, ok := s.authenticate(w, r, false)
	if !ok {
		return "", session{}, launch{}, false
	}
	if !opaque(token, 32, 128) {
		invalid(w)
		return "", session{}, launch{}, false
	}
	intent, ok := s.launches.Get(token)
	if !ok || intent.Session != id || intent.Service != service || intent.Generation != state.Generation || intent.Binding != state.Bindings[service] || intent.Revision != state.Revisions[service] || !s.opts.Now().Before(intent.ExpiresAt) || !s.current(id, state, service) {
		invalid(w)
		return "", session{}, launch{}, false
	}
	return id, state, intent, true
}

func (s *Server) redirectLaunch(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("intent")
	service := r.PathValue("service")
	_, _, intent, ok := s.handoff(w, r, token, service)
	if !ok {
		return
	}
	if intent.Started {
		invalid(w)
		return
	}
	started := false
	s.launches.Update(token, func(current launch) launch {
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
	http.Redirect(w, r, s.agencies[service].PublicURL+"/launch/start?state="+url.QueryEscape(token), 303)
}

func (s *Server) completeLaunch(w http.ResponseWriter, r *http.Request) {
	token, service, challenge := r.URL.Query().Get("state"), r.URL.Query().Get("service_id"), r.URL.Query().Get("challenge")
	if !canonicalChallenge(challenge) {
		invalid(w)
		return
	}
	id, state, intent, ok := s.handoff(w, r, token, service)
	if !ok {
		return
	}
	if !intent.Started {
		invalid(w)
		return
	}
	if _, ok := s.launches.Take(token); !ok {
		invalid(w)
		return
	}
	var result federation.LaunchResult
	expires, err := s.invoke(r.Context(), id, state, service, operation{action: "launch", purpose: "launch", path: "/launch-intents", schema: "LaunchIntent", confirmed: true, challenge: challenge}, &result)
	if err != nil {
		operationError(w, err)
		return
	}
	now := s.opts.Now()
	if !opaque(result.Intent, 32, 128) || !now.Before(result.ExpiresAt) || result.ExpiresAt.After(now.Add(30*time.Second)) || result.ExpiresAt.After(expires) || !now.Before(intent.ExpiresAt) || !s.currentData(id, state, service) {
		unavailable(w)
		return
	}
	http.Redirect(w, r, s.agencies[service].PublicURL+"/launch/complete?code="+url.QueryEscape(result.Intent), 303)
}

func assuranceRequired(w http.ResponseWriter, decision contracts.ServiceStatus) {
	transport.JSON(w, http.StatusForbidden, contracts.APIError{Code: "assurance_required", Message: "Additional verification is required. Contact the agency for help.", VerificationRequirements: decision.VerificationRequirements, NextSteps: decision.NextSteps})
}
