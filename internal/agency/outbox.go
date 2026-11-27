package agency

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/federation"
)

// PendingEvents returns a bounded diagnostic batch; reading never acknowledges delivery.
func (s *Store) PendingEvents(ctx context.Context, limit int) ([]federation.LifecycleInvalidation, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrConflict
	}
	rows, err := s.pool.Query(ctx, `SELECT payload FROM event_outbox WHERE state='pending' AND expires_at>$1 ORDER BY occurred_at,id LIMIT $2`, s.securityNow(), limit)
	if err != nil {
		return nil, dbError(err)
	}
	defer rows.Close()
	result := []federation.LifecycleInvalidation{}
	for rows.Next() {
		var raw []byte
		var event federation.LifecycleInvalidation
		if err = rows.Scan(&raw); err != nil {
			return nil, dbError(err)
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			return nil, ErrUnavailable
		}
		result = append(result, event)
	}
	return result, dbError(rows.Err())
}

// CleanupEvents is agency-scoped and security-clock based. Expiry is enforced in
// every read/admission even if a process is stopped; cleanup needs no idle loop.
func (s *Store) CleanupEvents(ctx context.Context) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT expire_lifecycle_events($1)`, s.securityNow())
		return dbError(err)
	})
}
