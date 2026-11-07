package agency

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
	"time"
)

// Subscribe accepts only decrypted gateway authority after transport verifies the
// assertion and actively introspects its agency session. Requested expiry is never
// an authority. Retired handles cannot be reused, even by a late in-flight call.
func (s *Store) Subscribe(ctx context.Context, subject, sid string, lease trust.SubscriptionLease, sub federation.Subscription) error {
	if s.eventIssuer == "" {
		return ErrUnavailable
	}
	now := s.securityNow()
	if !validText(subject, 512) || !validText(sid, 128) || !validText(lease.ConsentID, 128) || len(sub.Handle) < 32 || !validText(sub.Handle, 128) || sub.Generation < 1 || sub.Generation != lease.Generation || !now.Before(sub.ExpiresAt) || sub.ExpiresAt.After(lease.ExpiresAt) || lease.ExpiresAt.After(now.Add(15*time.Minute)) {
		return ErrDenied
	}
	return s.transaction(ctx, func(tx pgx.Tx) error {
		account, err := s.account(ctx, tx, subject, true)
		if err != nil {
			return err
		}
		var oldAccount, oldSession, oldConsent string
		var oldGeneration int64
		var oldExpiry time.Time
		var retired bool
		err = tx.QueryRow(ctx, `SELECT COALESCE(account_id,''),session_id,consent_id,generation,expires_at,retired FROM subscriptions WHERE handle=$1`, sub.Handle).Scan(&oldAccount, &oldSession, &oldConsent, &oldGeneration, &oldExpiry, &retired)
		if err == nil {
			if retired || oldAccount != account || oldSession != sid || oldConsent != lease.ConsentID || oldGeneration != sub.Generation || !oldExpiry.Equal(sub.ExpiresAt) {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return dbError(err)
		}
		// Four services * 10,000 active CAX sessions; refuse unbounded caller storage.
		var count int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM subscriptions WHERE expires_at>$1`, now).Scan(&count); err != nil {
			return dbError(err)
		}
		if count >= 40000 {
			return ErrUnavailable
		}
		_, err = tx.Exec(ctx, `INSERT INTO subscriptions(handle,account_id,service_id,session_id,consent_id,generation,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, sub.Handle, account, s.serviceID, sid, lease.ConsentID, sub.Generation, sub.ExpiresAt)
		return dbError(err)
	})
}

// Unsubscribe is authorized by the CAX service role, never by a browser handle.
// Tombstones last one hour, exceeding every possible in-flight signed credential
// and lease; no delayed registration can restore a withdrawn generation.
func (s *Store) Unsubscribe(ctx context.Context, handle string, generation int64) error {
	if len(handle) < 32 || !validText(handle, 128) || generation < 1 {
		return ErrConflict
	}
	return s.transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO subscriptions(handle,service_id,session_id,consent_id,generation,expires_at,retired) VALUES($1,$2,'','',$3,$4,true) ON CONFLICT(handle) DO UPDATE SET retired=true WHERE subscriptions.generation=$3`, handle, s.serviceID, generation, s.securityNow().Add(time.Hour))
		if err != nil {
			return dbError(err)
		}
		_, err = tx.Exec(ctx, `DELETE FROM event_outbox WHERE subscription_handle=$1`, handle)
		return dbError(err)
	})
}
