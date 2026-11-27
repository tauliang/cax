package portal

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"time"

	"github.com/tauliang/cax/internal/federation"
)

type eventReceipt struct {
	fingerprint [32]byte
	expires     time.Time
}
type eventStream struct {
	handle  string
	version int64
}

// applyEvent holds eventMu before the session store mutex. No session callback
// acquires eventMu. Validation, deduplication and mutation are one critical
// section: a concurrent retry can never ACK an event still awaiting application.
// No external work or user-activity touch occurs under either lock.
func (s *Server) applyEvent(event federation.LifecycleInvalidation) int {
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	now := s.opts.Now()
	if !s.opts.LifecycleEvents || !now.Before(s.opts.ValidUntil) {
		return http.StatusServiceUnavailable
	}
	if !now.Before(event.ExpiresAt) {
		return http.StatusNoContent
	}
	for k, v := range s.eventReceipts {
		if !now.Before(v.expires) {
			delete(s.eventReceipts, k)
		}
	}
	raw, _ := json.Marshal(event)
	fingerprint := sha256.Sum256(raw)
	key := event.Issuer + ":" + event.ServiceId + ":" + event.Id
	if prior, ok := s.eventReceipts[key]; ok {
		if prior.fingerprint != fingerprint {
			return http.StatusForbidden
		}
		return http.StatusNoContent
	}
	code := http.StatusNoContent
	s.sessions.UpdateMatchingPassive(func(current session) bool {
		return current.Subscriptions[event.ServiceId].Handle == event.SubscriptionHandle
	}, func(current session, storeExpiry time.Time) session {
		// Session-lock contention may cross an event/config deadline. Recheck at
		// the actual mutation boundary, not only before acquiring the store.
		now = s.opts.Now()
		if !now.Before(event.ExpiresAt) {
			return current
		}
		if !now.Before(s.opts.ValidUntil) {
			code = http.StatusServiceUnavailable
			return current
		}
		sub := current.Subscriptions[event.ServiceId]
		bound, ok := current.Consents[event.ServiceId]
		if !ok || !now.Before(storeExpiry) || current.Closing || current.UnresolvedVerification != (verificationRecovery{}) || !now.Before(current.ExpiresAt) || !now.Before(bound.ExpiresAt) || !now.Before(sub.ExpiresAt) || sub.Generation != event.ConsentGeneration || bound.Generation != uint64(event.ConsentGeneration) || current.Bindings[event.ServiceId] != bound.ConsentBinding || event.ExpiresAt.After(sub.ExpiresAt) {
			return current
		}
		// Capacity also uses the application instant: entries may have expired
		// while this event waited for the session lock.
		for key, receipt := range s.eventReceipts {
			if !now.Before(receipt.expires) {
				delete(s.eventReceipts, key)
			}
		}
		streamKey := event.ServiceId + ":" + string(event.Type)
		old := current.EventStreams[streamKey]
		if old.handle == sub.Handle && old.version >= event.AggregateVersion {
			return current
		}
		if len(s.eventReceipts) >= 10000 {
			code = http.StatusServiceUnavailable
			return current
		}
		current = clone(current)
		current.EventStreams[streamKey] = eventStream{handle: sub.Handle, version: event.AggregateVersion}
		current.Revisions[event.ServiceId]++
		delete(current.Cache, event.ServiceId)
		if s.eventReceipts == nil {
			s.eventReceipts = make(map[string]eventReceipt)
		}
		s.eventReceipts[key] = eventReceipt{fingerprint, earliest(event.ExpiresAt, sub.ExpiresAt, bound.ExpiresAt, current.ExpiresAt, storeExpiry, s.opts.ValidUntil)}
		return current
	})
	return code
}
