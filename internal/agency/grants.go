package agency

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

// GrantSchedule uses UTC microseconds, matching PostgreSQL precision. ReviewDueAt
// may be zero to omit review. Only a new approved request creates a schedule.
type GrantSchedule struct {
	StartsAt    time.Time `json:"starts_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	ReviewDueAt time.Time `json:"review_due_at,omitzero"`
	Version     int64     `json:"-"`
}

// UnmarshalJSON requires canonical Z UTC values and rejects negative-zero
// offsets and precision that PostgreSQL would silently round or truncate.
func (g *GrantSchedule) UnmarshalJSON(data []byte) error {
	*g = GrantSchedule{}
	var raw struct {
		StartsAt    string `json:"starts_at"`
		ExpiresAt   string `json:"expires_at"`
		ReviewDueAt string `json:"review_due_at"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&raw); err != nil {
		return ErrConflict
	}
	parse := func(v string) (time.Time, error) {
		if !strings.HasSuffix(v, "Z") {
			return time.Time{}, ErrConflict
		}
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil || !utcInstant(t) {
			return time.Time{}, ErrConflict
		}
		return t, nil
	}
	var err error
	if g.StartsAt, err = parse(raw.StartsAt); err != nil {
		return err
	}
	if g.ExpiresAt, err = parse(raw.ExpiresAt); err != nil {
		return err
	}
	if raw.ReviewDueAt != "" {
		if g.ReviewDueAt, err = parse(raw.ReviewDueAt); err != nil {
			return err
		}
	}
	if !g.Valid() {
		return ErrConflict
	}
	return nil
}
func utcInstant(t time.Time) bool {
	_, offset := t.Zone()
	return !t.IsZero() && offset == 0 && t.Year() >= 1 && t.Year() <= 9999 && t.Nanosecond()%1000 == 0
}
func (g GrantSchedule) Valid() bool {
	return utcInstant(g.StartsAt) && utcInstant(g.ExpiresAt) && g.StartsAt.Before(g.ExpiresAt) && (g.ReviewDueAt.IsZero() || utcInstant(g.ReviewDueAt) && !g.ReviewDueAt.Before(g.StartsAt) && g.ReviewDueAt.Before(g.ExpiresAt))
}

type GrantDecision struct {
	Action string `json:"action"`
}
type ReviewedGrant struct {
	ActivationObserved bool      `json:"-"`
	ApprovalVersion    int64     `json:"-"`
	AccountID          string    `json:"account_id"`
	State              string    `json:"state"`
	StartsAt           time.Time `json:"starts_at"`
	ExpiresAt          time.Time `json:"expires_at"`
	ReviewDueAt        time.Time `json:"review_due_at"`
	Version            int64     `json:"version"`
	ReviewID           string    `json:"review_id,omitempty"`
	ReviewState        string    `json:"review_state,omitempty"`
	Actions            []string  `json:"actions"`
}

func readGrant(ctx context.Context, tx pgx.Tx, account string) (g ReviewedGrant, err error) {
	var starts, expires, due *time.Time
	g.AccountID = account
	g.Actions = []string{}
	err = tx.QueryRow(ctx, `SELECT state,starts_at,expires_at,review_due_at,version,approval_version,activation_observed FROM grants WHERE account_id=$1 FOR UPDATE`, account).Scan(&g.State, &starts, &expires, &due, &g.Version, &g.ApprovalVersion, &g.ActivationObserved)
	if starts != nil {
		g.StartsAt = starts.UTC()
	}
	if expires != nil {
		g.ExpiresAt = expires.UTC()
	}
	if due != nil {
		g.ReviewDueAt = due.UTC()
	}
	return g, dbError(err)
}

// materializeGrant runs under the owning account lock. Expiry and due review are
// persisted lazily with audit, so neither authorization nor restart needs a timer.
func (s *Store) materializeGrant(ctx context.Context, tx pgx.Tx, account string, now time.Time) (ReviewedGrant, error) {
	g, err := readGrant(ctx, tx, account)
	if err != nil {
		return g, err
	}
	if (g.State == "active" || g.State == "suspended") && !g.ActivationObserved && !now.Before(g.StartsAt) && now.Before(g.ExpiresAt) {
		if _, err = tx.Exec(ctx, `UPDATE grants SET activation_observed=true,version=version+1 WHERE account_id=$1`, account); err != nil {
			return g, dbError(err)
		}
		g.ActivationObserved = true
		g.Version++
		if err = s.audit(ctx, tx, account, "agency-clock", "activate_grant", "scheduled", g.State, opaque("dec_")); err != nil {
			return g, err
		}
	}
	if (g.State == "active" || g.State == "suspended") && !now.Before(g.ExpiresAt) {
		prior := g.State
		g.State = "expired"
		g.Version++
		if _, err = tx.Exec(ctx, `UPDATE grants SET state='expired',version=version+1,updated_at=clock_timestamp() WHERE account_id=$1`, account); err != nil {
			return g, dbError(err)
		}
		if err = s.audit(ctx, tx, account, "agency-clock", "expire_grant", prior, g.State, opaque("dec_")); err != nil {
			return g, err
		}
	}
	if !g.ReviewDueAt.IsZero() && !now.Before(g.ReviewDueAt) && (g.State == "active" || g.State == "suspended" || g.State == "expired") {
		state := "due"
		if g.State == "expired" {
			state = "expired"
		}
		inserted, e := tx.Exec(ctx, `INSERT INTO grant_reviews(id,account_id,due_at,state,approval_version) VALUES($1,$2,$3,$4,$5) ON CONFLICT(account_id,approval_version) DO NOTHING`, opaque("grev_"), account, g.ReviewDueAt, state, g.ApprovalVersion)
		if e != nil {
			return g, dbError(e)
		}
		if inserted.RowsAffected() > 0 && state == "due" {
			if _, err = tx.Exec(ctx, `UPDATE grants SET version=version+1 WHERE account_id=$1`, account); err != nil {
				return g, dbError(err)
			}
			g.Version++
			if err = s.audit(ctx, tx, account, "agency-clock", "review_due", g.State, g.State, opaque("dec_")); err != nil {
				return g, err
			}
		}
	}
	if g.State == "expired" || g.State == "revoked" {
		state := "expired"
		if g.State == "revoked" {
			state = "revoke"
		}
		if _, err = tx.Exec(ctx, `UPDATE grant_reviews SET state=$2,decided_at=clock_timestamp() WHERE account_id=$1 AND state='due'`, account, state); err != nil {
			return g, dbError(err)
		}
	}
	err = tx.QueryRow(ctx, `SELECT id,state FROM grant_reviews WHERE account_id=$1 AND approval_version=$2`, account, g.ApprovalVersion).Scan(&g.ReviewID, &g.ReviewState)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return g, dbError(err)
	}
	return g, nil
}
func grantActions(g ReviewedGrant, p ReviewerPrincipal) []string {
	actions := []string{}
	if !p.Can("review") || p.ApplicantAccountID == g.AccountID {
		return actions
	}
	if g.State == "active" {
		actions = append(actions, "suspend", "revoke")
	}
	if g.State == "suspended" {
		actions = append(actions, "resume", "revoke")
	}
	if g.ReviewState == "due" && (g.State == "active" || g.State == "suspended") {
		actions = append(actions, "keep")
	}
	return actions
}
func (s *Store) ReviewGrant(ctx context.Context, p ReviewerPrincipal, account string, expected int64, key string, decision GrantDecision) (out ReviewedGrant, err error) {
	if p.AgencyID != s.opts.AgencyID {
		return out, ErrNotFound
	}
	if !p.Can("review") || !validText(p.ID, 128) || p.ApplicantAccountID == account {
		return out, ErrDenied
	}
	if expected < 1 || !validText(key, 128) || !validText(account, 128) {
		return out, ErrConflict
	}
	fingerprint := workflowFingerprint(account, expected, decision)
	var conflict bool
	err = s.transaction(ctx, func(tx pgx.Tx) error {
		// Serialize actor/key admission before account locks. Different-account
		// callers can share a key, so an account lock alone cannot protect the
		// idempotency lookup/insert or its authoritative conflict result.
		// The two-integer advisory namespace is separate from account/subject
		// bigint locks; hash collisions only serialize unrelated review keys.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1790634827,hashtext($1))`, workflowFingerprint(p.ID, key)); err != nil {
			return dbError(err)
		}
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id=$1 FOR UPDATE`, account).Scan(&account); err != nil {
			return dbError(err)
		}
		var err error
		out, err = s.materializeGrant(ctx, tx, account, s.businessNow(s.securityNow()))
		if err != nil {
			return err
		}
		var stored string
		var result []byte
		err = tx.QueryRow(ctx, `SELECT fingerprint,result FROM grant_idempotency WHERE actor=$1 AND key=$2`, p.ID, key).Scan(&stored, &result)
		if err == nil {
			if stored != fingerprint {
				conflict = true
				return nil
			}
			return json.Unmarshal(result, &out)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return dbError(err)
		}
		allowed := false
		for _, a := range grantActions(out, p) {
			if a == decision.Action {
				allowed = true
			}
		}
		if out.Version != expected || !allowed {
			conflict = true
			return nil
		}
		prior := out.State
		ref := opaque("dec_")
		switch decision.Action {
		case "suspend":
			out.State = "suspended"
		case "resume":
			out.State = "active"
		case "revoke":
			out.State = "revoked"
		case "keep":
		}
		if _, err = tx.Exec(ctx, `UPDATE grants SET state=$2,version=version+1,updated_at=clock_timestamp() WHERE account_id=$1`, account, out.State); err != nil {
			return dbError(err)
		}
		out.Version++
		if decision.Action == "keep" || decision.Action == "revoke" {
			if _, err = tx.Exec(ctx, `UPDATE grant_reviews SET state=$2,decision_ref=$3,decided_at=clock_timestamp() WHERE account_id=$1 AND state='due'`, account, decision.Action, ref); err != nil {
				return dbError(err)
			}
			if out.ReviewState == "due" {
				out.ReviewState = decision.Action
			}
		}
		if err = s.audit(ctx, tx, account, p.ID, "grant_"+decision.Action, prior, out.State, ref); err != nil {
			return err
		}
		out.Actions = grantActions(out, p)
		b, err := json.Marshal(out)
		if err != nil {
			return ErrUnavailable
		}
		_, err = tx.Exec(ctx, `INSERT INTO grant_idempotency(actor,key,fingerprint,account_id,result) VALUES($1,$2,$3,$4,$5)`, p.ID, key, fingerprint, account, b)
		return dbError(err)
	})
	if err == nil && conflict {
		err = ErrConflict
	}
	return out, err
}

// ListReviewGrants bounds work to one page; account locks match all writers.
func (s *Store) ListReviewGrants(ctx context.Context, p ReviewerPrincipal, cursor string, limit int) ([]ReviewedGrant, error) {
	if p.AgencyID != s.opts.AgencyID {
		return nil, ErrNotFound
	}
	if !p.Can("list") {
		return nil, ErrDenied
	}
	if limit < 1 || limit > 100 || len(cursor) > 128 {
		return nil, ErrConflict
	}
	out := []ReviewedGrant{}
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT account_id FROM grants WHERE account_id>$1 AND starts_at IS NOT NULL ORDER BY account_id LIMIT $2`, cursor, limit)
		if err != nil {
			return dbError(err)
		}
		ids := []string{}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return dbError(err)
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return dbError(err)
		}
		for _, id := range ids {
			if err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id=$1 FOR UPDATE`, id).Scan(&id); err != nil {
				return dbError(err)
			}
			g, e := s.materializeGrant(ctx, tx, id, s.businessNow(s.securityNow()))
			if e != nil {
				return e
			}
			g.Actions = grantActions(g, p)
			out = append(out, g)
		}
		return nil
	})
	return out, err
}
