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
	var sub federation.Subscription
	reserved := false
	s.sessions.Update(id, func(current session) session {
		bound, ok := current.Consents[service]
		if !ok || current.Closing || !s.opts.Now().Before(bound.ExpiresAt) {
			return current
		}
		if old, ok := current.Subscriptions[service]; ok && s.opts.Now().Before(old.ExpiresAt) {
			return current
		}
		current = clone(current)
		sub = federation.Subscription{Handle: random(), Generation: int64(bound.Generation), ExpiresAt: earliest(s.opts.Now().Add(15*time.Minute).Truncate(time.Second), bound.ExpiresAt, current.ExpiresAt, s.opts.ValidUntil)}
		current.Subscriptions[service] = sub
		captured = current
		reserved = true
		return current
	})
	if !reserved {
		return
	}
	var result federation.Subscription
	_, err := s.invoke(ctx, id, captured, service, operation{action: "subscribe", purpose: "subscribe", path: "/subscriptions", schema: "Subscription", subscription: &sub}, &result)
	if err == nil && sameSubscription(result, sub) {
		return
	}
	// The outcome may be unknown. Remove local routing first and retire this exact
	// preallocated handle; a delayed reply must not install a withdrawn generation.
	s.sessions.Update(id, func(current session) session {
		if sameSubscription(current.Subscriptions[service], sub) {
			current = clone(current)
			delete(current.Subscriptions, service)
		}
		return current
	})
	_ = s.unregisterSubscription(ctx, service, sub)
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

// receiveEvent is the authenticated delivery boundary for T11. Valid messages
// receive retryable unavailability until transactional processing is installed;
// there is deliberately no success response or acknowledgement/drop semantics.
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
	if _, err := trust.VerifyLifecycle(envelope.Payload, route.Signing, route.ID, route.ServiceID, s.opts.Now()); err != nil {
		forbidden(w)
		return
	}
	w.Header().Set("Retry-After", "1")
	unavailable(w)
}

// EventHandler exposes only the private delivery route on the signed CAX mTLS origin.
func (s *Server) EventHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/v1/events", s.receiveEvent)
	return transport.Secure(mux)
}

// Compare protocol values, not time.Time's location/monotonic representation.
func sameSubscription(a, b federation.Subscription) bool {
	return a.Handle == b.Handle && a.Generation == b.Generation && a.ExpiresAt.Equal(b.ExpiresAt)
}
