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

type verification struct {
	Session, Context, Service, FlowBinding, GatewayHandle, Code, State string
	GatewayTransaction                                                 string
	Redirected                                                         bool
	Epoch                                                              uint64
	Binding                                                            ConsentBinding
	ExpiresAt                                                          time.Time
	Operation                                                          operation
	Started, Returned, Completing                                      bool
}

// This session-lifetime marker contains no completion receipt or provider data.
// Receipt expiry must not resurrect predecessor authority after an unknown commit.
type verificationRecovery struct {
	Handle, Context string
	Epoch           uint64
}

func (s *Server) verificationCurrent(id string, state session, v verification) bool {
	return v.Session == id && v.Context == state.Context && v.Epoch == state.Generation && v.Binding == state.Bindings[v.Service] && s.opts.Now().Before(v.ExpiresAt) && s.current(id, state, v.Service)
}

// offerVerification records only the original server-validated intent. It neither
// reserves a new agency operation nor changes an existing canonical attempt.
func (s *Server) offerVerification(w http.ResponseWriter, r *http.Request, id string, state session, service string, op operation, decision contracts.ServiceStatus) {
	if !s.opts.VerificationContinuation {
		assuranceRequired(w, decision)
		return
	}
	handle := random()
	v := verification{Session: id, Context: state.Context, Service: service, Epoch: state.Generation, Binding: state.Bindings[service], ExpiresAt: earliest(s.opts.Now().Add(5*time.Minute), state.ExpiresAt, state.Consents[service].ExpiresAt, s.opts.ValidUntil), Operation: op, State: "offered"}
	if !s.current(id, state, service) {
		forbidden(w)
		return
	}
	if s.verifications.Put(handle, v) != nil {
		unavailable(w)
		return
	}
	installed := false
	s.sessions.Update(id, func(current session) session {
		if current.Closing || current.UnresolvedVerification != (verificationRecovery{}) || current.Generation != state.Generation || current.Bindings[service] != v.Binding {
			return current
		}
		if previous, ok := s.verifications.Peek(current.Verification); ok && previous.Code != "" && previous.State == "recovery_required" {
			return current
		}
		s.verifications.Delete(current.Verification)
		current.Verification = handle
		installed = true
		return current
	})
	if !installed {
		s.verifications.Delete(handle)
		forbidden(w)
		return
	}
	transport.JSON(w, 403, contracts.APIError{Code: "assurance_required", Message: "Additional verification is required. Review the next step before continuing.", VerificationRequirements: decision.VerificationRequirements, NextSteps: decision.NextSteps, VerificationHandle: &handle})
}
func (s *Server) beginVerification(w http.ResponseWriter, r *http.Request) {
	if !s.opts.VerificationContinuation {
		http.NotFound(w, r)
		return
	}
	id, state, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	handle := r.PathValue("handle")
	v, ok := s.verifications.Peek(handle)
	if !ok || state.Verification != handle || !s.verificationCurrent(id, state, v) || v.Started {
		invalid(w)
		return
	}
	started := false
	s.verifications.Update(handle, func(current verification) verification {
		if !current.Started {
			current.Started = true
			current.FlowBinding = random()
			v = current
			started = true
		}
		return current
	})
	if !started {
		invalid(w)
		return
	}
	var result federation.VerificationStart
	input := federation.VerificationBinding{ContextHandle: state.Context, AgencyID: s.agencies[v.Service].ID, ServiceID: v.Service, Action: v.Operation.action, ConsentID: v.Binding.ID, Generation: v.Binding.Generation, Intent: handle, State: handle, Binding: v.FlowBinding, ExpiresAt: v.ExpiresAt}
	if input.Action == "status" {
		input.Action = "view_status"
	}
	if input.Action == "read_request" {
		input.Action = "request_access"
	}
	call, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	err := post(call, s.gateway, s.opts.GatewayURL+"/internal/v2/verifications", input, &result)
	if err != nil {
		v.State = "failed"
		if errorStatus(err) == 403 {
			v.State = "blocked"
		}
		s.verifications.Update(handle, func(verification) verification { return v })
		if v.State == "blocked" {
			transport.Error(w, 403, "verification_unsupported", "This provider profile cannot meet the requirement. Contact the agency.")
		} else {
			unavailable(w)
		}
		return
	}
	if !opaque(result.Handle, 32, 128) || !opaque(result.Transaction, 32, 128) || !s.opts.Now().Before(result.ExpiresAt) || result.ExpiresAt.After(v.ExpiresAt) || !s.verificationCurrent(id, state, v) {
		invalid(w)
		return
	}
	v.GatewayHandle = result.Handle
	v.GatewayTransaction = result.Transaction
	v.State = "started"
	v.ExpiresAt = result.ExpiresAt
	s.verifications.Update(handle, func(verification) verification { return v })
	transport.JSON(w, 200, contracts.Launch{Url: s.opts.PortalURL + "/verification/start?handle=" + url.QueryEscape(handle)})
}
func (s *Server) completeVerification(w http.ResponseWriter, r *http.Request) {
	if !s.opts.VerificationContinuation {
		http.NotFound(w, r)
		return
	}
	id, state, ok := s.authenticate(w, r, false)
	if !ok {
		return
	}
	handle := r.URL.Query().Get("state")
	v, ok := s.verifications.Peek(handle)
	if !ok || state.Verification != handle || !v.Started || v.Returned || !s.verificationCurrent(id, state, v) {
		invalid(w)
		return
	}
	code, reason := r.URL.Query().Get("code"), r.URL.Query().Get("error")
	if reason == "" && !opaque(code, 16, 256) {
		invalid(w)
		return
	}
	taken := false
	s.verifications.Update(handle, func(current verification) verification {
		if !current.Returned {
			current.Returned = true
			current.State = "failed"
			if reason == "cancelled" {
				current.State = "cancelled"
			} else if reason == "" {
				current.Code = code
				current.State = "recovery_required"
			}
			v = current
			taken = true
		}
		return current
	})
	if !taken {
		invalid(w)
		return
	}
	if reason == "" {
		s.finishVerification(r, id, state, handle, v, false)
	}
	http.Redirect(w, r, s.opts.PortalURL+"/my-services?verification=return", 303)
}
func (s *Server) recoverVerification(w http.ResponseWriter, r *http.Request) {
	if !s.opts.VerificationContinuation {
		http.NotFound(w, r)
		return
	}
	id, state, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	v, ok := s.verifications.Peek(state.Verification)
	if !ok || v.State != "recovery_required" || v.Code == "" || !s.verificationCurrent(id, state, v) {
		invalid(w)
		return
	}
	s.finishVerification(r, id, state, state.Verification, v, true)
	s.verificationState(w, r)
}
func (s *Server) finishVerification(r *http.Request, id string, state session, handle string, v verification, recover bool) {
	// One in-flight exchange/retrieval per bounded continuation. A concurrent
	// retry observes pending state and cannot revoke an identical installed result.
	claimed := false
	s.verifications.Update(handle, func(current verification) verification {
		if !current.Completing && current.State == "recovery_required" && current.Code == v.Code {
			current.Completing = true
			claimed = true
		}
		return current
	})
	if !claimed {
		return
	}
	defer s.verifications.Update(handle, func(current verification) verification {
		current.Completing = false
		return current
	})
	marker := verificationRecovery{Handle: handle, Context: v.Context, Epoch: v.Epoch}
	admitted := false
	s.sessions.Update(id, func(current session) session {
		if current.Closing || current.Context != v.Context || current.Generation != v.Epoch || current.Verification != handle || current.Bindings[v.Service] != v.Binding || !s.opts.Now().Before(v.ExpiresAt) || !s.opts.Now().Before(current.Consents[v.Service].ExpiresAt) || (current.UnresolvedVerification != (verificationRecovery{}) && current.UnresolvedVerification != marker) {
			return current
		}
		current.UnresolvedVerification = marker
		admitted = true
		return current
	})
	if !admitted {
		return
	}
	path := "/internal/v2/verifications/complete"
	if recover {
		path = "/internal/v2/verifications/recover"
	}
	var result federation.GatewaySession
	call, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	err := post(call, s.gateway, s.opts.GatewayURL+path, federation.VerificationComplete{Handle: v.GatewayHandle, Code: v.Code, State: handle, Binding: v.FlowBinding}, &result)
	if err != nil {
		return
	}
	if !opaque(result.ContextHandle, 32, 128) || !s.opts.Now().Before(result.ExpiresAt) || result.ExpiresAt.After(state.ExpiresAt) {
		return
	}
	var next session
	installed := false
	s.sessions.Update(id, func(current session) session {
		if current.Closing || current.Context != v.Context || current.Generation != v.Epoch || current.Verification != handle || current.UnresolvedVerification != marker || current.Bindings[v.Service] != v.Binding || !s.opts.Now().Before(v.ExpiresAt) {
			return current
		}
		consent, ok := current.Consents[v.Service]
		if !ok || !s.opts.Now().Before(consent.ExpiresAt) {
			return current
		}
		current = clone(current)
		current.Subscriptions = nil
		current.RetiredSubscriptions = nil
		current.Context = result.ContextHandle
		current.UnresolvedVerification = verificationRecovery{}
		current.Generation++
		current.ExpiresAt = earliest(current.ExpiresAt, result.ExpiresAt)
		current.Cache = map[string]cachedStatus{}
		current.SelectionRevision++
		for service, bound := range current.Consents {
			if !s.opts.Now().Before(bound.ExpiresAt) {
				delete(current.Consents, service)
				delete(current.Cache, service)
			}
		}
		// Bindings and attempts retain their exact original key/version/generation.
		// Epoch replacement invalidates every prior launch and asynchronous response.
		next = current
		installed = true
		return current
	})
	if !installed {
		_ = post(r.Context(), s.gateway, s.opts.GatewayURL+"/internal/v1/logout", federation.ContextRequest{ContextHandle: result.ContextHandle}, nil)
		return
	}
	s.retireSubscriptions(r.Context(), state)
	for service := range next.Consents {
		s.registerSubscription(r.Context(), id, service)
	}
	v.Completing = true
	v.Context = next.Context
	v.Epoch = next.Generation
	v.State = "failed"
	s.verifications.Update(handle, func(verification) verification { return v })
	var decision contracts.ServiceStatus
	_, err = s.invoke(r.Context(), id, next, v.Service, operation{action: v.Operation.action, purpose: v.Operation.purpose, path: "/authorize", schema: "ServiceStatus", requestID: v.Operation.requestID}, &decision)
	if err == nil && s.currentInformationDecision(decision, v.Service) {
		v.State = "blocked"
		if decision.Effect == contracts.EffectAllow || (v.Operation.action == "status" && decision.Effect != contracts.EffectAssuranceRequired && decision.Effect != contracts.EffectIndeterminate) {
			v.State = "reconfirm"
		}
	}
	s.verifications.Update(handle, func(verification) verification { return v })
}
func (s *Server) verificationState(w http.ResponseWriter, r *http.Request) {
	if !s.opts.VerificationContinuation {
		http.NotFound(w, r)
		return
	}
	id, state, ok := s.authenticate(w, r, false)
	if !ok {
		return
	}
	result := contracts.VerificationState{State: "none"}
	if state.Verification != "" {
		result.State = "expired"
	}
	v, ok := s.verifications.Peek(state.Verification)
	if ok && s.verificationCurrent(id, state, v) {
		result = contracts.VerificationState{State: v.State, Handle: &state.Verification, ServiceId: &v.Service, Action: &v.Operation.action, ExpiresAt: &v.ExpiresAt}
	}
	transport.JSON(w, 200, result)
}

func (s *Server) redirectVerification(w http.ResponseWriter, r *http.Request) {
	id, state, ok := s.authenticate(w, r, false)
	if !ok {
		return
	}
	handle := r.URL.Query().Get("handle")
	v, ok := s.verifications.Peek(handle)
	if !ok || state.Verification != handle || v.State != "started" || !s.verificationCurrent(id, state, v) {
		invalid(w)
		return
	}
	claimed := false
	s.verifications.Update(handle, func(current verification) verification {
		if !current.Redirected {
			current.Redirected = true
			claimed = true
		}
		return current
	})
	if !claimed {
		invalid(w)
		return
	}
	http.Redirect(w, r, s.opts.GatewayPublicURL+"/auth/start?transaction="+url.QueryEscape(v.GatewayTransaction), 303)
}
func (s *Server) cancelVerification(w http.ResponseWriter, r *http.Request) {
	if !s.opts.VerificationContinuation {
		http.NotFound(w, r)
		return
	}
	id, state, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	v, ok := s.verifications.Peek(state.Verification)
	if !ok || !s.verificationCurrent(id, state, v) || v.Code != "" {
		invalid(w)
		return
	}
	cancelled := false
	s.verifications.Update(state.Verification, func(current verification) verification {
		if !current.Returned && current.Code == "" {
			current.State = "cancelled"
			current.Returned = true
			cancelled = true
		}
		return current
	})
	if !cancelled {
		invalid(w)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) verifyStatus(w http.ResponseWriter, r *http.Request) {
	if !s.opts.VerificationContinuation {
		http.NotFound(w, r)
		return
	}
	id, state, route, ok := s.service(w, r, true)
	if !ok {
		return
	}
	var decision contracts.ServiceStatus
	op := operation{action: "status", purpose: "status", path: "/authorize", schema: "ServiceStatus"}
	_, err := s.invoke(r.Context(), id, state, route.ServiceID, op, &decision)
	if err != nil {
		operationError(w, err)
		return
	}
	if !s.currentInformationDecision(decision, route.ServiceID) {
		unavailable(w)
		return
	}
	if decision.Effect == contracts.EffectAssuranceRequired {
		s.offerVerification(w, r, id, state, route.ServiceID, op, decision)
		return
	}
	transport.JSON(w, 200, decision)
}
