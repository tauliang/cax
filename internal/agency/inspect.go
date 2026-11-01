package agency

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/contracts"
)

const InspectionLimit = 100
const InspectionMaxBytes = 65535 // HTTP/CLI JSON encoders add one final newline.

type InspectedGrant struct {
	Version     int64      `json:"version"`
	StartsAt    *time.Time `json:"starts_at,omitempty"`
	ReviewDueAt *time.Time `json:"review_due_at,omitempty"`
	State       string     `json:"state"`
	UpdatedAt   time.Time  `json:"updated_at"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}
type AuditEntry struct {
	ID            int64     `json:"id"`
	Actor         string    `json:"actor"`
	Operation     string    `json:"operation"`
	Reason        string    `json:"reason"`
	PriorState    string    `json:"prior_state"`
	NextState     string    `json:"next_state"`
	PolicyVersion string    `json:"policy_version"`
	DecisionRef   string    `json:"decision_ref"`
	RecordedAt    time.Time `json:"recorded_at"`
}

// Inspection is an operator-only agency-local view. It deliberately excludes
// identity subjects, retired aliases, assertion claims, and assurance evidence.
type Inspection struct {
	ServiceID         string                    `json:"service_id"`
	AccountID         string                    `json:"account_id"`
	AccountCreatedAt  time.Time                 `json:"account_created_at"`
	Grant             InspectedGrant            `json:"grant"`
	Requests          []contracts.AccessRequest `json:"requests"`
	RequestsTruncated bool                      `json:"requests_truncated"`
	Audit             []AuditEntry              `json:"audit"`
	AuditTruncated    bool                      `json:"audit_truncated"`
}

// Inspect reads a consistent account snapshot without enrolling unknown or
// retired subjects. Both history lists are newest first and at most 100 rows;
// oldest rows may be omitted further to preserve the 64 KiB transport bound.
func (s *Store) Inspect(ctx context.Context, subject string) (Inspection, error) {
	if !validText(subject, 512) {
		return Inspection{}, ErrNotFound
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Inspection{}, ErrUnavailable
	}
	defer tx.Rollback(ctx)
	out := Inspection{ServiceID: s.serviceID, Requests: []contracts.AccessRequest{}, Audit: []AuditEntry{}}
	err = tx.QueryRow(ctx, `SELECT a.account_id,c.created_at,g.state,g.updated_at,g.expires_at,g.version,g.starts_at,g.review_due_at
	 FROM subject_aliases a JOIN accounts c ON c.id=a.account_id JOIN grants g ON g.account_id=a.account_id
	 WHERE a.subject=$1 AND a.current`, subject).Scan(&out.AccountID, &out.AccountCreatedAt, &out.Grant.State, &out.Grant.UpdatedAt, &out.Grant.ExpiresAt, &out.Grant.Version, &out.Grant.StartsAt, &out.Grant.ReviewDueAt)
	if err != nil {
		return Inspection{}, dbError(err)
	}
	rows, err := tx.Query(ctx, `SELECT id,service_id,state,created_at,updated_at FROM requests
	 WHERE account_id=$1 AND service_id=$2 ORDER BY updated_at DESC,id DESC LIMIT 101`, out.AccountID, s.serviceID)
	if err != nil {
		return Inspection{}, ErrUnavailable
	}
	for rows.Next() {
		var request contracts.AccessRequest
		if err = rows.Scan(&request.Id, &request.ServiceId, &request.State, &request.CreatedAt, &request.UpdatedAt); err != nil {
			rows.Close()
			return Inspection{}, ErrUnavailable
		}
		if len(out.Requests) < InspectionLimit {
			out.Requests = append(out.Requests, request)
		} else {
			out.RequestsTruncated = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return Inspection{}, ErrUnavailable
	}
	rows, err = tx.Query(ctx, `SELECT id,actor,operation,reason,prior_state,next_state,policy_version,decision_ref,recorded_at
	 FROM audit WHERE account_id=$1 ORDER BY id DESC LIMIT 101`, out.AccountID)
	if err != nil {
		return Inspection{}, ErrUnavailable
	}
	for rows.Next() {
		var entry AuditEntry
		if err = rows.Scan(&entry.ID, &entry.Actor, &entry.Operation, &entry.Reason, &entry.PriorState, &entry.NextState, &entry.PolicyVersion, &entry.DecisionRef, &entry.RecordedAt); err != nil {
			rows.Close()
			return Inspection{}, ErrUnavailable
		}
		if len(out.Audit) < InspectionLimit {
			out.Audit = append(out.Audit, entry)
		} else {
			out.AuditTruncated = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return Inspection{}, ErrUnavailable
	}
	if err = tx.Commit(ctx); err != nil {
		return Inspection{}, ErrUnavailable
	}
	for _, stamp := range []*time.Time{out.Grant.StartsAt, out.Grant.ExpiresAt, out.Grant.ReviewDueAt} {
		if stamp != nil {
			*stamp = stamp.UTC()
		}
	}
	return boundInspection(out)
}

func boundInspection(out Inspection) (Inspection, error) {
	for {
		encoded, err := json.Marshal(out)
		if err != nil {
			return Inspection{}, ErrUnavailable
		}
		if len(encoded) <= InspectionMaxBytes {
			return out, nil
		}
		if len(out.Audit) == 0 && len(out.Requests) == 0 {
			return Inspection{}, ErrUnavailable
		}
		if len(out.Audit) > 0 && (len(out.Requests) == 0 || !out.Audit[len(out.Audit)-1].RecordedAt.After(out.Requests[len(out.Requests)-1].UpdatedAt)) {
			out.Audit = out.Audit[:len(out.Audit)-1]
			out.AuditTruncated = true
		} else {
			out.Requests = out.Requests[:len(out.Requests)-1]
			out.RequestsTruncated = true
		}
	}
}
