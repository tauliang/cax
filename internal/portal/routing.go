package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tauliang/cax/api"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

type operation struct {
	subscription                                                        *federation.Subscription
	intent                                                              string
	generation                                                          uint64
	action, purpose, path, schema, requestID, idempotencyKey, challenge string
	confirmed                                                           bool
	expectedVersion                                                     int64
	versioned                                                           bool
}

// composition bounds all sequential agency calls made by one browser request.
func composition(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		handler(w, r.WithContext(ctx))
	}
}

type upstreamError struct{ status int }

func (e upstreamError) Error() string { return "upstream operation failed" }
func errorStatus(err error) int {
	var failure upstreamError
	if errors.As(err, &failure) {
		switch failure.status {
		case 400, 401, 403, 404, 409:
			return failure.status
		}
	}
	return 503
}
func operationError(w http.ResponseWriter, err error) {
	status := errorStatus(err)
	switch status {
	case 400:
		invalid(w)
	case 401:
		transport.Error(w, 401, "session_expired", "Sign in again.")
	case 403:
		forbidden(w)
	case 404:
		transport.Error(w, 404, "not_found", "The requested record is unavailable.")
	case 409:
		transport.Error(w, 409, "conflict", "The agency operation conflicts with the current state.")
	default:
		unavailable(w)
	}
}

func post(ctx context.Context, client *http.Client, address string, value, dst any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 && response.StatusCode != 204 {
		return upstreamError{status: response.StatusCode}
	}
	if dst == nil {
		if response.StatusCode != http.StatusNoContent {
			return errors.New("unexpected upstream completion status")
		}
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil {
		return err
	}
	if len(data) > 65536 {
		return errors.New("upstream response too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return errors.New("invalid upstream response")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("trailing upstream response")
	}
	return nil
}

func (s *Server) current(id string, captured session, service string) bool {
	if !s.ready.Load() || !s.opts.Now().Before(s.opts.ValidUntil) {
		return false
	}
	state, ok := s.load(id)
	if !ok || state.Closing || state.Generation != captured.Generation || state.Bindings[service] != captured.Bindings[service] {
		return false
	}
	consent, ok := state.Consents[service]
	return ok && s.opts.Now().Before(consent.ExpiresAt)
}
func (r *route) available(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !now.Before(r.openUntil)
}

// Three consecutive system/validation failures open this agency's circuit for
// 15 seconds. Policy denials and conflicts are not system failures.
func (r *route) record(now time.Time, success bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if success {
		r.failures = 0
		r.openUntil = time.Time{}
		return
	}
	r.failures++
	if r.failures >= 3 {
		r.openUntil = now.Add(15 * time.Second)
	}
}

func (s *Server) invoke(parent context.Context, id string, state session, service string, op operation, dst any) (time.Time, error) {
	route := s.agencies[service]
	if route == nil {
		return time.Time{}, upstreamError{404}
	}
	if !s.opts.Now().Before(s.opts.ValidUntil) || !route.available(s.opts.Now()) {
		return time.Time{}, upstreamError{503}
	}
	if !s.current(id, state, service) {
		return time.Time{}, upstreamError{403}
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	select {
	case s.semaphore <- struct{}{}:
		defer func() { <-s.semaphore }()
	case <-ctx.Done():
		return time.Time{}, ctx.Err()
	}
	bound := state.Consents[service]
	now := s.opts.Now()
	expiry := earliest(now.Add(time.Minute), bound.ExpiresAt, state.ExpiresAt, s.opts.ValidUntil)
	manifest, err := trust.Sign(federation.ConsentManifest{ContextHandle: state.Context, AgencyID: route.ID, ServiceID: service, Action: op.action, Purpose: op.purpose, ConsentID: bound.ID, Generation: bound.Generation, IssuedAt: now, ExpiresAt: expiry}, s.opts.Keys.Signing, "cax-consent+jws")
	if err != nil {
		return time.Time{}, err
	}
	nonce := random()
	var assertion federation.Envelope
	if err := post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/assertions", federation.AssertionRequest{Action: op.action, AgencyId: route.ID, ConsentManifest: manifest, ContextHandle: state.Context, Nonce: nonce, Purpose: op.purpose, ServiceId: service}, &assertion); err != nil {
		if errorStatus(err) == http.StatusUnauthorized {
			s.expireContext(id, state)
		}
		if errorStatus(err) == 503 {
			route.record(s.opts.Now(), false)
		}
		return time.Time{}, err
	}
	if assertion.Payload == "" || len(assertion.Payload) > 60000 {
		route.record(s.opts.Now(), false)
		return time.Time{}, upstreamError{503}
	}
	if !s.current(id, state, service) {
		return time.Time{}, upstreamError{403}
	}
	input := federation.AgencyRequest{Action: op.action, Assertion: assertion.Payload, Nonce: nonce, ServiceId: service}
	if op.requestID != "" {
		input.RequestId = &op.requestID
	}
	if op.idempotencyKey != "" {
		input.IdempotencyKey = &op.idempotencyKey
	}
	if op.confirmed {
		input.Confirmed = &op.confirmed
	}
	if op.challenge != "" {
		input.BrowserChallenge = &op.challenge
	}
	if op.expectedVersion > 0 {
		input.ExpectedVersion = &op.expectedVersion
	}
	var envelope federation.Envelope
	version := "v1"
	if s.opts.FederationV2 && (op.path == "/access-status:batch" || op.path == "/authorize" || op.path == "/information-intents" || op.versioned || op.subscription != nil) {
		version = "v2"
	}
	var inputValue any = input
	if op.subscription != nil {
		inputValue = federation.SubscribeRequest{AgencyRequest: input, Subscription: *op.subscription}
	}
	if s.opts.PerformanceMetrics && op.action == "status" {
		route.performance.agencyHTTPAttempts.Add(1)
	}
	if err := post(ctx, route.client, route.InternalURL+"/federation/"+version+op.path, inputValue, &envelope); err != nil {
		if errorStatus(err) == 503 {
			route.record(s.opts.Now(), false)
		}
		return time.Time{}, err
	}
	var raw json.RawMessage
	if err := trust.Verify(envelope.Payload, route.Signing, "cax-agency-response+jws", &raw); err != nil {
		route.record(s.opts.Now(), false)
		return time.Time{}, upstreamError{503}
	}
	if s.internalValidator.Check("SignedReply", raw) != nil {
		route.record(s.opts.Now(), false)
		return time.Time{}, upstreamError{503}
	}
	var response federation.Response
	_ = json.Unmarshal(raw, &response)
	now = s.opts.Now()
	if response.Issuer != route.ID || response.Audience != federation.PortalAudience || response.ServiceID != service || !equal(response.Nonce, nonce) || response.IssuedAt.IsZero() || response.IssuedAt.After(now) || !now.Before(response.ExpiresAt) || !response.ExpiresAt.After(response.IssuedAt) || response.ExpiresAt.Sub(response.IssuedAt) > 120*time.Second {
		route.record(now, false)
		return time.Time{}, upstreamError{503}
	}
	validator := s.validator
	if op.schema == "Subscription" {
		validator, err = api.NewEventsValidator()
		if err != nil {
			return time.Time{}, err
		}
	}
	if op.schema == "LaunchIntent" {
		validator = s.internalValidator
	}
	if validator.Check(op.schema, response.Data) != nil || json.Unmarshal(response.Data, dst) != nil {
		route.record(now, false)
		return time.Time{}, upstreamError{503}
	}
	if op.schema == "ServiceStatus" && !s.opts.TimedGrants {
		if status, ok := dst.(*contracts.ServiceStatus); ok && (status.GrantDeadline != nil || status.GrantNextAction != nil) {
			route.record(now, false)
			return time.Time{}, upstreamError{503}
		}
	}
	if version == "v2" && op.schema == "ServiceStatus" {
		status, ok := dst.(*contracts.ServiceStatus)
		if !ok || (status.Effect == contracts.EffectAssuranceRequired && (status.VerificationRequirements == nil || len(*status.VerificationRequirements) == 0 || status.NextSteps == nil || len(*status.NextSteps) == 0)) {
			route.record(now, false)
			return time.Time{}, upstreamError{503}
		}
	}
	if version == "v1" && op.schema == "ServiceStatus" {
		status, ok := dst.(*contracts.ServiceStatus)
		if !ok || status.NextSteps != nil || status.VerificationRequirements != nil || status.GrantDeadline != nil || status.GrantNextAction != nil {
			route.record(now, false)
			return time.Time{}, upstreamError{503}
		}
	}
	if !s.current(id, state, service) {
		return time.Time{}, upstreamError{403}
	}
	route.record(now, true)
	return response.ExpiresAt, nil
}

func (s *Server) status(ctx context.Context, id string, state session, service string, force bool) contracts.ServiceStatus {
	if cached, ok := state.Cache[service]; !force && ok && s.opts.Now().Before(cached.ExpiresAt) {
		if s.opts.PerformanceMetrics {
			s.agencies[service].performance.cacheHits.Add(1)
		}
		return cached.Status
	}
	if s.opts.PerformanceMetrics {
		s.agencies[service].performance.cacheMisses.Add(1)
	}
	key := id + ":" + strconv.FormatUint(state.Generation, 10) + ":" + service + ":" + strconv.FormatUint(state.Bindings[service].Generation, 10) + ":" + strconv.FormatUint(state.Revisions[service], 10)
	// A manual refresh must not join a cache-only late-miss flight.
	if force {
		key += ":fresh"
	}
	done := s.group.DoChan(key, func() (any, error) {
		// A caller can capture a miss before the previous flight finishes, then
		// reach singleflight after it has retired. Recheck without touching idle.
		live, ok := s.load(id)
		bound, consented := live.Consents[service]
		captured, wasConsented := state.Consents[service]
		now := s.opts.Now()
		if !ok || !s.ready.Load() || !now.Before(s.opts.ValidUntil) || !sameData(live, state, service) || !consented || !wasConsented || bound.ConsentBinding != captured.ConsentBinding || bound.ConsentBinding != live.Bindings[service] || !now.Before(bound.ExpiresAt) || live.UnresolvedVerification != (verificationRecovery{}) {
			return nil, upstreamError{403}
		}
		if cached, ok := live.Cache[service]; !force && ok && now.Before(cached.ExpiresAt) {
			value := cached.Status
			value.ValidUntil = earliest(value.ValidUntil, cached.ExpiresAt, bound.ExpiresAt, live.ExpiresAt, s.opts.ValidUntil)
			if now.Before(value.ValidUntil) {
				// This request already counted its captured-cache miss above.
				return value, nil
			}
		}
		// A later-started successful fetch must win even when an older response
		// arrives last. Saturate rather than wrap the process-local order.
		s.statusSequenceMu.Lock()
		if s.statusSequence == ^uint64(0) {
			s.statusSequenceMu.Unlock()
			return nil, upstreamError{503}
		}
		s.statusSequence++
		sequence := s.statusSequence
		s.statusSequenceMu.Unlock()
		if s.opts.PerformanceMetrics {
			s.agencies[service].performance.fetchExecutions.Add(1)
		}
		var status contracts.ServiceStatus
		expiry, err := s.invoke(ctx, id, state, service, operation{action: "status", purpose: "status", path: "/access-status:batch", schema: "ServiceStatus"}, &status)
		if err != nil {
			return nil, err
		}
		if status.ServiceId != service || status.CheckedAt.After(s.opts.Now()) || !s.opts.Now().Before(status.ValidUntil) {
			return nil, upstreamError{503}
		}
		expires := earliest(s.opts.Now().Add(120*time.Second), expiry, status.ValidUntil, state.ExpiresAt, state.Consents[service].ExpiresAt, s.opts.ValidUntil)
		status.ValidUntil = expires
		delivered := false
		result := status
		s.sessions.UpdatePassive(id, func(current session, _ time.Time) session {
			now := s.opts.Now()
			bound, ok := current.Consents[service]
			if !sameData(current, state, service) || !ok || bound.ConsentBinding != captured.ConsentBinding || !s.ready.Load() || !now.Before(bound.ExpiresAt) || !now.Before(current.ExpiresAt) || !now.Before(s.opts.ValidUntil) || current.UnresolvedVerification != (verificationRecovery{}) {
				return current
			}
			if newer, ok := current.Cache[service]; ok && newer.FetchSequence > sequence {
				result = newer.Status
				result.ValidUntil = earliest(result.ValidUntil, newer.ExpiresAt, bound.ExpiresAt, current.ExpiresAt, s.opts.ValidUntil)
				delivered = now.Before(result.ValidUntil)
				return current
			}
			result.ValidUntil = earliest(result.ValidUntil, bound.ExpiresAt, current.ExpiresAt, s.opts.ValidUntil)
			if !now.Before(result.ValidUntil) {
				return current
			}
			current = clone(current)
			current.Cache[service] = cachedStatus{Status: result, ExpiresAt: result.ValidUntil, FetchSequence: sequence}
			delivered = true
			return current
		})
		if !delivered {
			return nil, upstreamError{403}
		}
		return result, nil
	})
	select {
	case result := <-done:
		if result.Err == nil {
			return result.Val.(contracts.ServiceStatus)
		}
	case <-ctx.Done():
	}
	return contracts.ServiceStatus{ServiceId: service, State: contracts.ServiceStateUnavailable, Effect: contracts.EffectIndeterminate, AllowedActions: []string{}, ReasonCode: "agency_unavailable", PolicyVersion: "unavailable", CheckedAt: s.opts.Now(), ValidUntil: s.opts.Now().Add(time.Second)}
}

// A dashboard may have waited for an agency while verification completion
// entered recovery or the server lost readiness. Do not deliver prior tiles.
func (s *Server) dashboardDeliveryAllowed(w http.ResponseWriter, state session) bool {
	if !s.ready.Load() {
		unavailable(w)
		return false
	}
	if state.UnresolvedVerification != (verificationRecovery{}) {
		transport.Error(w, 409, "verification_recovery_required", "Verification return needs recovery. Retry verification recovery before viewing private details.")
		return false
	}
	return true
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	id, state, ok := s.authenticate(w, r, false)
	if !ok {
		return
	}
	// Bound caller-driven refreshes separately from concurrency/coalescing.
	// There is no background polling. Each authenticated session has its own
	// budget, including cached refreshes, so another person's budget is isolated.
	allowed := false
	s.sessions.Update(id, func(current session) session {
		now := s.opts.Now()
		if current.RefreshWindow.IsZero() || !now.Before(current.RefreshWindow.Add(time.Minute)) {
			current.RefreshWindow = now
			current.RefreshCount = 0
		}
		if current.RefreshCount < 60 {
			current.RefreshCount++
			allowed = true
		}
		return current
	})
	if !allowed {
		w.Header().Set("Retry-After", "60")
		transport.Error(w, 429, "rate_limited", "Too many refreshes. Try again shortly.")
		return
	}
	// Browser fetch(cache:"no-store") requests use these directives for manual
	// refresh; coalescing and per-agency limits still apply to the fresh work.
	force := false
	for _, header := range []string{r.Header.Get("Cache-Control"), r.Header.Get("Pragma")} {
		for _, directive := range strings.Split(strings.ToLower(header), ",") {
			switch strings.TrimSpace(directive) {
			case "no-cache", "no-store", "max-age=0":
				force = true
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	services := []string{}
	for _, service := range s.opts.Catalog.Services {
		if bound, ok := state.Consents[service.Id]; ok && s.opts.Now().Before(bound.ExpiresAt) {
			services = append(services, service.Id)
		}
	}
	statuses := make([]contracts.ServiceStatus, len(services))
	var pending sync.WaitGroup
	for i, service := range services {
		pending.Add(1)
		go func(i int, service string) {
			defer pending.Done()
			statuses[i] = s.status(ctx, id, state, service, force)
		}(i, service)
		if s.opts.LifecycleEvents {
			pending.Add(1)
			go func(service string) { defer pending.Done(); s.registerSubscription(ctx, id, service) }(service)
		}
	}
	pending.Wait()
	live, ok := s.load(id)
	if !ok {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	if !s.dashboardDeliveryAllowed(w, live) {
		return
	}
	// Every result carries the session revision under which it was obtained.
	// A sibling refetch can race expiry or withdrawal of an earlier result, so
	// revisit stale results at most once each before a final no-I/O sweep.
	captured := make([]session, len(statuses))
	retried := make([]bool, len(statuses))
	for i := range captured {
		captured[i] = state
	}
	for {
		madeRetry := false
		for i, result := range statuses {
			live, ok := s.load(id)
			if !ok {
				break
			}
			if !s.dashboardDeliveryAllowed(w, live) {
				return
			}
			service := result.ServiceId
			bound, consented := live.Consents[service]
			now := s.opts.Now()
			if !consented || live.Closing || live.Generation != state.Generation || live.Bindings[service] != state.Bindings[service] || !now.Before(bound.ExpiresAt) || !now.Before(s.opts.ValidUntil) {
				continue
			}
			if sameData(live, captured[i], service) && now.Before(result.ValidUntil) {
				continue
			}
			if retried[i] {
				continue
			}
			retried[i] = true
			madeRetry = true
			captured[i] = live
			statuses[i] = s.status(ctx, id, live, service, false)
		}
		if !madeRetry {
			break
		}
	}
	filtered := []contracts.ServiceStatus{}
	live, ok = s.load(id)
	if !ok {
		transport.Error(w, 401, "session_expired", "Sign in again.")
		return
	}
	if !s.dashboardDeliveryAllowed(w, live) {
		return
	}
	now := s.opts.Now()
	for i, result := range statuses {
		bound, consented := live.Consents[result.ServiceId]
		if consented && sameData(live, captured[i], result.ServiceId) && now.Before(bound.ExpiresAt) && now.Before(result.ValidUntil) && now.Before(s.opts.ValidUntil) {
			filtered = append(filtered, result)
		}
	}
	statuses = filtered
	transport.JSON(w, 200, contracts.Dashboard{Statuses: statuses})
}

// sameData is also the extension point for service-scoped event invalidation.
func sameData(current, captured session, service string) bool {
	return !current.Closing && current.Generation == captured.Generation && current.Bindings[service] == captured.Bindings[service] && current.Revisions[service] == captured.Revisions[service]
}

func (s *Server) currentData(id string, captured session, service string) bool {
	if !s.current(id, captured, service) {
		return false
	}
	live, ok := s.load(id)
	return ok && sameData(live, captured, service)
}
