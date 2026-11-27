package agency

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// VersionedRequest is an agency-owned workflow view; prompt and response never enter CAX.
type VersionedRequest struct {
	ID            string `json:"id"`
	State         string `json:"state"`
	Version       int64  `json:"version"`
	PromptVersion int64  `json:"prompt_version"`
}
type ReviewDecision struct {
	Action, Prompt, AuditLabel string
	Schedule                   *GrantSchedule `json:"schedule,omitempty"`
}

func workflowFingerprint(values ...any) string {
	b, _ := json.Marshal(values)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (s *Store) workflowRequest(ctx context.Context, tx pgx.Tx, account, id string) (out VersionedRequest, err error) {
	err = tx.QueryRow(ctx, `SELECT id,state,version,prompt_version FROM requests WHERE id=$1 AND account_id=$2 AND service_id=$3 FOR UPDATE`, id, account, s.serviceID).Scan(&out.ID, &out.State, &out.Version, &out.PromptVersion)
	return out, dbError(err)
}
func workflowRetry(ctx context.Context, tx pgx.Tx, actor, operation, key, fingerprint, id string, out *VersionedRequest) (bool, error) {
	var stored, request string
	var result VersionedRequest
	err := tx.QueryRow(ctx, `SELECT fingerprint,request_id,result_state,result_version,result_prompt_version FROM workflow_idempotency WHERE actor=$1 AND operation=$2 AND key=$3`, actor, operation, key).Scan(&stored, &request, &result.State, &result.Version, &result.PromptVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, ErrUnavailable
	}
	if stored != fingerprint || request != id {
		return false, ErrConflict
	}
	result.ID = request
	*out = result
	return true, nil
}
func workflowRecord(ctx context.Context, tx pgx.Tx, actor, operation, key, fingerprint, id string, result VersionedRequest) error {
	_, err := tx.Exec(ctx, `INSERT INTO workflow_idempotency(actor,operation,key,fingerprint,request_id,result_state,result_version,result_prompt_version) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, actor, operation, key, fingerprint, id, result.State, result.Version, result.PromptVersion)
	return dbError(err)
}

// TransitionRequest locks the account and request and commits decision, grant and audit together.
func (s *Store) TransitionRequest(ctx context.Context, p ReviewerPrincipal, id string, expected int64, key string, decision ReviewDecision) (out VersionedRequest, err error) {
	if p.AgencyID != s.opts.AgencyID {
		return out, ErrNotFound
	}
	if !p.Can("review") || !validText(p.ID, 128) {
		return out, ErrDenied
	}
	if !validText(key, 128) || expected < 1 {
		return out, ErrConflict
	}
	if decision.AuditLabel != "" && (p.ID != "operator-service" || !validText(decision.AuditLabel, 128)) {
		return out, ErrConflict
	}
	target := ""
	switch decision.Action {
	case "approve":
		target = "approved"
	case "deny":
		target = "denied"
	case "request_information":
		target = "information_required"
	default:
		return out, ErrConflict
	}
	if (target == "information_required" && decision.Prompt != "confirm_synthetic_eligibility") || (target != "information_required" && decision.Prompt != "") {
		return out, ErrConflict
	}
	if decision.Schedule != nil && (target != "approved" || !decision.Schedule.Valid()) {
		return out, ErrConflict
	}
	fingerprint := workflowFingerprint(id, expected, decision)
	err = s.transaction(ctx, func(tx pgx.Tx) error {
		var account string
		if err := tx.QueryRow(ctx, `SELECT account_id FROM requests WHERE id=$1 AND service_id=$2`, id, s.serviceID).Scan(&account); err != nil {
			return dbError(err)
		}
		if p.ApplicantAccountID != "" && p.ApplicantAccountID == account {
			return ErrDenied
		}
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id=$1 FOR UPDATE`, account).Scan(&account); err != nil {
			return dbError(err)
		}
		var err error
		out, err = s.workflowRequest(ctx, tx, account, id)
		if err != nil {
			return err
		}
		retry, err := workflowRetry(ctx, tx, "reviewer:"+p.ID, "review", key, fingerprint, id, &out)
		if err != nil || retry {
			return err
		}
		if out.State != "pending" || out.Version != expected {
			return ErrConflict
		}
		ref := opaque("dec_")
		_, err = tx.Exec(ctx, `UPDATE requests SET state=$2,version=version+1,prompt_version=prompt_version+CASE WHEN $2='information_required' THEN 1 ELSE 0 END,prompt=CASE WHEN $2='information_required' THEN $3 ELSE prompt END,response=CASE WHEN $2='information_required' THEN '' ELSE response END,updated_at=clock_timestamp(),policy_version=$4,decision_ref=$5 WHERE id=$1`, id, target, decision.Prompt, s.opts.PolicyVersion, ref)
		if err != nil {
			return dbError(err)
		}
		if target != "information_required" {
			grant := "denied"
			if target == "approved" {
				grant = "active"
			}
			var prior string
			if err = tx.QueryRow(ctx, `SELECT state FROM grants WHERE account_id=$1`, account).Scan(&prior); err != nil {
				return dbError(err)
			}
			if target == "approved" && (prior == "active" || prior == "suspended") {
				return ErrConflict
			}
			// Denying a request does not authorize a change to an existing grant.
			// Preserve its state, schedule and both versions; only an unconnected
			// account receives the initial denied-grant projection.
			if target == "approved" || prior == "unconnected" {
				schedule := s.defaultSchedule()
				if decision.Schedule != nil {
					schedule = *decision.Schedule
				}
				if target == "approved" && !schedule.ExpiresAt.After(s.businessNow(s.securityNow())) {
					return ErrConflict
				}
				var starts, expires, due *time.Time
				if target == "approved" {
					starts = &schedule.StartsAt
					expires = &schedule.ExpiresAt
					if !schedule.ReviewDueAt.IsZero() {
						due = &schedule.ReviewDueAt
					}
				}
				if _, err = tx.Exec(ctx, `UPDATE grants SET state=$2,starts_at=$3,expires_at=$4,review_due_at=$5,approval_version=version+1,version=version+1,updated_at=clock_timestamp() WHERE account_id=$1`, account, grant, starts, expires, due); err != nil {
					return dbError(err)
				}
				if err = s.audit(ctx, tx, account, p.ID, "grant_"+decision.Action, prior, grant, ref); err != nil {
					return err
				}
			}
		}
		if err = s.audit(ctx, tx, account, p.ID, "review_"+decision.Action, "pending", target, ref); err != nil {
			return err
		}
		if decision.AuditLabel != "" {
			if _, err = tx.Exec(ctx, `UPDATE audit SET reason=$1 WHERE account_id=$2 AND decision_ref=$3 AND operation=$4`, "synthetic_demo_review_"+decision.Action+" operator_label="+decision.AuditLabel, account, ref, "review_"+decision.Action); err != nil {
				return dbError(err)
			}
		}
		out.State = target
		out.Version++
		if target == "information_required" {
			out.PromptVersion++
		}
		if err = workflowRecord(ctx, tx, "reviewer:"+p.ID, "review", key, fingerprint, id, out); err != nil {
			return err
		}
		return nil
	})
	return out, err
}

// RespondToInformation accepts only a finite synthetic answer; all fields remain agency-owned.
func (s *Store) RespondToInformation(ctx context.Context, owner, id string, promptVersion, expected int64, key, response string) (out VersionedRequest, err error) {
	if !validText(key, 128) || expected < 1 || promptVersion < 1 || (response != "yes" && response != "no") {
		return out, ErrConflict
	}
	fingerprint := workflowFingerprint(id, promptVersion, expected, response)
	err = s.transaction(ctx, func(tx pgx.Tx) error {
		account, err := s.account(ctx, tx, owner, false)
		if errors.Is(err, ErrDenied) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		out, err = s.workflowRequest(ctx, tx, account, id)
		if err != nil {
			return err
		}
		actor := "owner:" + account
		retry, err := workflowRetry(ctx, tx, actor, "respond", key, fingerprint, id, &out)
		if err != nil || retry {
			return err
		}
		if out.State != "information_required" || out.Version != expected || out.PromptVersion != promptVersion {
			return ErrConflict
		}
		if _, err = tx.Exec(ctx, `INSERT INTO information_responses(request_id,prompt_version,prompt,response) SELECT id,prompt_version,prompt,$2 FROM requests WHERE id=$1`, id, response); err != nil {
			return dbError(err)
		}
		if _, err = tx.Exec(ctx, `UPDATE requests SET state='pending',version=version+1,response=$2,updated_at=clock_timestamp() WHERE id=$1`, id, response); err != nil {
			return dbError(err)
		}
		if err = s.audit(ctx, tx, account, "verified-citizen", "respond_information", "information_required", "pending", opaque("dec_")); err != nil {
			return err
		}
		out.State = "pending"
		out.Version++
		if err = workflowRecord(ctx, tx, actor, "respond", key, fingerprint, id, out); err != nil {
			return err
		}
		return nil
	})
	return out, err
}

// CancelRequestVersioned serializes with review and returns current state on conflict.
func (s *Store) CancelRequestVersioned(ctx context.Context, owner, id string, expected int64, key string) (out VersionedRequest, err error) {
	if !validText(key, 128) || expected < 1 {
		return out, ErrConflict
	}
	fingerprint := workflowFingerprint(id, expected)
	err = s.transaction(ctx, func(tx pgx.Tx) error {
		account, err := s.account(ctx, tx, owner, false)
		if errors.Is(err, ErrDenied) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		out, err = s.workflowRequest(ctx, tx, account, id)
		if err != nil {
			return err
		}
		actor := "owner:" + account
		retry, err := workflowRetry(ctx, tx, actor, "cancel", key, fingerprint, id, &out)
		if err != nil || retry {
			return err
		}
		if (out.State != "pending" && out.State != "information_required") || out.Version != expected {
			return ErrConflict
		}
		prior := out.State
		if _, err = tx.Exec(ctx, `UPDATE requests SET state='cancelled',version=version+1,updated_at=clock_timestamp() WHERE id=$1`, id); err != nil {
			return dbError(err)
		}
		if err = s.audit(ctx, tx, account, "verified-citizen", "cancel_request", prior, "cancelled", opaque("dec_")); err != nil {
			return err
		}
		out.State = "cancelled"
		out.Version++
		return workflowRecord(ctx, tx, actor, "cancel", key, fingerprint, id, out)
	})
	return out, err
}

// GetVersionedRequest exposes a bounded state/version only, never prompt or answer.
func (s *Store) GetVersionedRequest(ctx context.Context, owner, id string) (out VersionedRequest, err error) {
	if !validText(owner, 512) {
		return out, ErrNotFound
	}
	err = s.pool.QueryRow(ctx, `SELECT r.id,r.state,r.version,r.prompt_version FROM requests r JOIN subject_aliases a ON a.account_id=r.account_id WHERE a.subject=$1 AND a.current AND r.id=$2 AND r.service_id=$3`, owner, id, s.serviceID).Scan(&out.ID, &out.State, &out.Version, &out.PromptVersion)
	return out, dbError(err)
}

// LatestRequestRef rediscovers one agency-owned request without exposing its body.
func (s *Store) LatestRequestRef(ctx context.Context, owner string) (*string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT r.id FROM requests r JOIN subject_aliases a ON a.account_id=r.account_id WHERE a.subject=$1 AND a.current AND r.service_id=$2 ORDER BY r.created_at DESC,r.id DESC LIMIT 1`, owner, s.serviceID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, dbError(err)
	}
	return &id, nil
}
