package portal

import (
	"context"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
	"net/http"
	"time"
)

// Registration is foreground best effort. It cannot change consent, retry a
// business action, or prevent authoritative status fallback when unavailable.
func (s *Server) registerSubscription(ctx context.Context, id, service string) {
	if !s.opts.LifecycleEvents {
		return
	}
	var captured session
	var sub, old federation.Subscription
	reserved := false
	s.sessions.UpdatePassive(id, func(current session, storeExpiry time.Time) session {
		now := s.opts.Now()
		bound, ok := current.Consents[service]
		if !ok || current.Closing || current.UnresolvedVerification != (verificationRecovery{}) || !s.ready.Load() || !now.Before(bound.ExpiresAt) || !now.Before(current.ExpiresAt) || !now.Before(s.opts.ValidUntil) || current.Bindings[service] != bound.ConsentBinding {
			return current
		}
		old = current.Subscriptions[service]
		if old.Handle != "" && now.Add(time.Minute).Before(old.ExpiresAt) {
			return current
		}
		expiry := earliest(now.Add(15*time.Minute).Truncate(time.Second), bound.ExpiresAt, current.ExpiresAt, storeExpiry, s.opts.ValidUntil)
		if !now.Before(expiry) || (old.Handle != "" && !expiry.After(old.ExpiresAt)) {
			return current
		}
		current = clone(current)
		sub = federation.Subscription{Handle: random(), Generation: int64(bound.Generation), ExpiresAt: expiry}
		current.Subscriptions[service] = sub
		current.Revisions[service]++
		delete(current.Cache, service)
		captured = current
		reserved = true
		return current
	})
	if !reserved {
		return
	}
	var result federation.Subscription
	_, err := s.invoke(ctx, id, captured, service, operation{action: "subscribe", purpose: "subscribe", path: "/subscriptions", schema: "Subscription", subscription: &sub}, &result)
	accepted, restored := false, false
	s.sessions.UpdatePassive(id, func(current session, storeExpiry time.Time) session {
		now := s.opts.Now()
		bound, ok := current.Consents[service]
		if !sameSubscription(current.Subscriptions[service], sub) {
			return current
		}
		current = clone(current)
		valid := ok && !current.Closing && current.UnresolvedVerification == (verificationRecovery{}) && current.Generation == captured.Generation && current.Bindings[service] == captured.Bindings[service] && bound.ConsentBinding == captured.Consents[service].ConsentBinding && now.Before(bound.ExpiresAt) && now.Before(current.ExpiresAt) && now.Before(storeExpiry) && now.Before(s.opts.ValidUntil) && s.ready.Load()
		if valid && err == nil && sameSubscription(result, sub) && now.Before(sub.ExpiresAt) {
			accepted = true
		} else if valid && old.Handle != "" && now.Before(old.ExpiresAt) {
			current.Subscriptions[service] = old
			restored = true
		} else {
			delete(current.Subscriptions, service)
		}
		// Any invalidation sent during the registration transition cannot leave a stale cache.
		current.Revisions[service]++
		delete(current.Cache, service)
		return current
	})
	if !accepted {
		_ = s.unregisterSubscription(ctx, service, sub)
	}
	if old.Handle != "" && !restored {
		_ = s.unregisterSubscription(ctx, service, old)
	}
}
func (s *Server) unregisterSubscription(parent context.Context, service string, sub federation.Subscription) error {
	if !s.opts.LifecycleEvents || sub.Handle == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	select {
	case s.semaphore <- struct{}{}:
		defer func() { <-s.semaphore }()
	case <-ctx.Done():
		return ctx.Err()
	}
	route := s.agencies[service]
	return post(ctx, route.client, route.InternalURL+"/federation/v2/subscriptions/unsubscribe", sub, nil)
}
func (s *Server) retireSubscriptions(ctx context.Context, state session) {
	for service, sub := range state.RetiredSubscriptions {
		_ = s.unregisterSubscription(ctx, service, sub)
	}
	for service, sub := range state.Subscriptions {
		_ = s.unregisterSubscription(ctx, service, sub)
	}
}

// receiveEvent verifies the authenticated boundary before atomic invalidation.
func (s *Server) receiveEvent(w http.ResponseWriter, r *http.Request) {
	var route *route
	for _, candidate := range s.agencies {
		if _, err := transport.Caller(r, candidate.ID); err == nil {
			route = candidate
			break
		}
	}
	if route == nil {
		forbidden(w)
		return
	}
	var envelope federation.Envelope
	if !transport.Decode(w, r, &envelope) {
		return
	}
	event, err := trust.VerifyLifecycle(envelope.Payload, route.Signing, route.ID, route.ServiceID, s.opts.Now())
	if err != nil {
		forbidden(w)
		return
	}
	code := s.applyEvent(event)
	if code == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "1")
	}
	w.WriteHeader(code)
}

// EventHandler exposes only the private delivery route on the signed CAX mTLS origin.
func (s *Server) EventHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/v1/events", s.receiveEvent)
	if s.opts.PerformanceMetrics {
		mux.HandleFunc("GET /internal/v1/performance-metrics", s.performanceMetrics)
	}
	return transport.Secure(mux)
}

// Compare protocol values, not time.Time's location/monotonic representation.
func sameSubscription(a, b federation.Subscription) bool {
	return a.Handle == b.Handle && a.Generation == b.Generation && a.ExpiresAt.Equal(b.ExpiresAt)
}
