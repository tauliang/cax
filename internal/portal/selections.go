package portal

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/transport"
)

func selectionOwners(state session) map[string]bool {
	owners := map[string]bool{}
	for _, id := range state.ManualServices {
		owners[id] = true
	}
	for _, ids := range state.Bundles {
		for _, id := range ids {
			owners[id] = true
		}
	}
	return owners
}
func (s *Server) selectionState(state session) contracts.SelectionState {
	value := contracts.SelectionState{Revision: state.SelectionRevision, Bundles: map[string][]string{}, ManualServiceIds: append([]string{}, state.ManualServices...), ConnectedServiceIds: []string{}, PendingWithdrawals: []string{}, PendingActivations: []string{}, PendingRequestServices: []string{}}
	requests, cancellations := map[string]uint64{}, map[string]uint64{}
	cancellationRequests := map[string]string{}
	value.RequestGenerations = &requests
	value.CancellationGenerations = &cancellations
	value.CancellationRequests = &cancellationRequests
	for id, services := range state.Bundles {
		value.Bundles[id] = append([]string{}, services...)
	}
	for _, service := range s.opts.Catalog.Services {
		requests[service.Id] = state.OperationGenerations[attemptKey(service.Id, "request_access")]
		cancellations[service.Id] = state.OperationGenerations[attemptKey(service.Id, "cancel_request")]
		if attempt, ok := state.Attempts[attemptKey(service.Id, "cancel_request")]; ok {
			cancellationRequests[service.Id] = attempt.Request
		}
		if _, pending := state.Attempts[attemptKey(service.Id, "request_access")]; pending {
			value.PendingRequestServices = append(value.PendingRequestServices, service.Id)
		}
		if consent, ok := state.Consents[service.Id]; ok && s.opts.Now().Before(consent.ExpiresAt) {
			value.ConnectedServiceIds = append(value.ConnectedServiceIds, service.Id)
		}
		if active, pending := state.PendingConsents[service.Id]; pending {
			if active {
				value.PendingActivations = append(value.PendingActivations, service.Id)
			} else {
				value.PendingWithdrawals = append(value.PendingWithdrawals, service.Id)
			}
		}
	}
	return value
}
func (s *Server) selections(w http.ResponseWriter, r *http.Request) {
	id, state, ok := s.authenticate(w, r, r.Method == http.MethodPut)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		transport.JSON(w, 200, s.selectionState(state))
		return
	}
	var input contracts.SelectionInput
	if !s.input(w, r, "SelectionInput", &input) {
		return
	}
	for _, service := range input.ManualServiceIds {
		if s.agencies[service] == nil {
			invalid(w)
			return
		}
	}
	for name, ids := range input.Bundles {
		index := slices.IndexFunc(s.opts.Catalog.Bundles, func(b contracts.Bundle) bool { return b.Id == name })
		if index < 0 {
			invalid(w)
			return
		}
		for _, service := range ids {
			if !slices.Contains(s.opts.Catalog.Bundles[index].ServiceIds, service) {
				invalid(w)
				return
			}
		}
	}
	retired := []string{}
	updated := false
	var captured session
	if !s.sessions.Update(id, func(current session) session {
		if current.Closing || current.Generation != state.Generation || current.SelectionRevision != input.ExpectedRevision {
			return current
		}
		current = clone(current)
		old := selectionOwners(current)
		current.Bundles = input.Bundles
		current.ManualServices = input.ManualServiceIds
		current.SelectionRevision++
		owners := selectionOwners(current)
		for service := range old {
			if !owners[service] {
				retireService(&current, service)
				if _, pending := current.PendingConsents[service]; pending {
					retired = append(retired, service)
				}
			}
		}
		captured = current
		updated = true
		return current
	}) {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	if !updated {
		transport.Error(w, 409, "conflict", "Service choices changed. Reload before editing.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	for _, service := range retired {
		if err := s.finishRetirement(ctx, id, captured, service); err != nil {
			operationError(w, err)
			return
		}
	}

	live, ok := s.load(id)
	if !ok {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	transport.JSON(w, 200, s.selectionState(live))
}

// retireService invalidates local authority before the network retirement starts.
func retireService(current *session, service string) {
	if sub, active := current.Subscriptions[service]; active {
		current.RetiredSubscriptions[service] = sub
		delete(current.Subscriptions, service)
	}

	_, connected := current.Consents[service]
	if connected || current.PendingConsents[service] {
		binding := current.Bindings[service]
		binding.Generation++
		current.Bindings[service] = binding
		current.Revisions[service]++
		current.OperationGenerations[attemptKey(service, "request_access")]++
		current.OperationGenerations[attemptKey(service, "cancel_request")]++
		current.PendingConsents[service] = false
	}
	delete(current.Attempts, attemptKey(service, "request_access"))
	delete(current.Attempts, attemptKey(service, "cancel_request"))
	delete(current.Consents, service)
	delete(current.Cache, service)
}
func (s *Server) finishRetirement(ctx context.Context, id string, captured session, service string) error {
	// Gateway authority retirement has priority over best-effort agency cleanup:
	// an agency outage must not consume its deadline and keep old contexts active.
	consentErr := s.syncConsent(ctx, id, captured, service, false)
	_ = s.unregisterSubscription(ctx, service, captured.RetiredSubscriptions[service])
	if consentErr != nil {
		return consentErr
	}
	s.sessions.Update(id, func(current session) session {
		if current.Generation == captured.Generation && current.Bindings[service] == captured.Bindings[service] {
			current = clone(current)
			delete(current.PendingConsents, service)
			if sameSubscription(current.RetiredSubscriptions[service], captured.RetiredSubscriptions[service]) {
				delete(current.RetiredSubscriptions, service)
			}
			current.SelectionRevision++
		}
		return current
	})
	return nil
}
