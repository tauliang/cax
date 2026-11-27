package agencyhttp

import (
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"net/http"
	"strings"
)

func (s *Server) subscribe(w http.ResponseWriter, r *http.Request) {
	thumb, err := transport.Caller(r, "cax")
	if err != nil {
		denied(w)
		return
	}
	var in federation.SubscribeRequest
	if !transport.Decode(w, r, &in) {
		return
	}
	if in.Action != "subscribe" || in.ServiceId != s.opts.ServiceID || !opaqueText(in.Nonce, 32, 128) || !opaqueText(in.Subscription.Handle, 32, 128) || strings.Contains(in.Subscription.Handle, ".") || in.Subscription.Generation < 1 || in.RequestId != nil || in.IdempotencyKey != nil || in.ExpectedVersion != nil || in.Confirmed != nil || in.BrowserChallenge != nil {
		invalid(w)
		return
	}
	claims, ok := s.authenticated(w, r, "subscribe", in.AgencyRequest, thumb)
	if !ok {
		return
	}
	if claims.SubscriptionLease == nil {
		denied(w)
		return
	}
	if err = s.opts.Store.Subscribe(r.Context(), claims.Subject, claims.SessionID, *claims.SubscriptionLease, in.Subscription); err != nil {
		operationError(w, err)
		return
	}
	s.signed(w, in.Nonce, in.Subscription, claims.SubscriptionLease.ExpiresAt)
}
func (s *Server) unsubscribe(w http.ResponseWriter, r *http.Request) {
	if _, err := transport.Caller(r, "cax"); err != nil {
		denied(w)
		return
	}
	var in federation.Subscription
	if !transport.Decode(w, r, &in) {
		return
	}
	if !opaqueText(in.Handle, 32, 128) || strings.Contains(in.Handle, ".") || in.Generation < 1 {
		invalid(w)
		return
	}
	if err := s.opts.Store.Unsubscribe(r.Context(), in.Handle, in.Generation); err != nil {
		operationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
