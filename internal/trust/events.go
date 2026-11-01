package trust

import (
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"github.com/tauliang/cax/api"
	"github.com/tauliang/cax/internal/federation"
	"time"
)

// VerifyLifecycle authenticates only the pinned key. Transport must authenticate
// the matching agency role before invoking this function. No identity is allowed.
func VerifyLifecycle(token string, key *ecdsa.PublicKey, issuer, service string, now time.Time) (federation.LifecycleInvalidation, error) {
	var event federation.LifecycleInvalidation
	var raw json.RawMessage
	if err := Verify(token, key, "cax-lifecycle+jws", &raw); err != nil {
		return event, err
	}
	validator, err := api.NewEventsValidator()
	if err != nil {
		return event, err
	}
	if err = validator.Check("LifecycleInvalidation", raw); err != nil {
		return event, err
	}
	if err = json.Unmarshal(raw, &event); err != nil {
		return event, err
	}
	if now.IsZero() || event.Issuer != issuer || event.ServiceId != service || event.Audience != "cax" || event.OccurredAt.After(now) || !now.Before(event.ExpiresAt) || !event.ExpiresAt.After(event.OccurredAt) || event.ExpiresAt.Sub(event.OccurredAt) > 5*time.Minute {
		return federation.LifecycleInvalidation{}, errors.New("invalid lifecycle scope or validity")
	}
	return event, nil
}

// SubscriptionLease is private gateway authority inside the encrypted assertion.
// It is not the credential's 60 second redemption interval.
type SubscriptionLease struct {
	ConsentID  string    `json:"consent_id"`
	Generation int64     `json:"generation"`
	ExpiresAt  time.Time `json:"expires_at"`
}
