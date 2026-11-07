package agency

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"time"
)

// ReviewerPrincipal is derived from agency-owned credentials, never browser claims.
type ReviewerPrincipal struct {
	ID, AgencyID       string
	Roles              []string
	ApplicantAccountID string
}

func (p ReviewerPrincipal) Can(action string) bool {
	for _, role := range p.Roles {
		switch action {
		case "list":
			if role == "viewer" || role == "reviewer" || role == "agency-admin" {
				return true
			}
		case "review":
			if role == "reviewer" || role == "agency-admin" {
				return true
			}
		case "configure":
			if role == "agency-admin" {
				return true
			}
		}
	}
	return false
}

type ReviewSummary struct {
	ID         string    `json:"id"`
	AccountID  string    `json:"account_id"`
	Status     string    `json:"status"`
	Version    int64     `json:"version"`
	CreatedAt  time.Time `json:"created_at"`
	AgeSeconds int64     `json:"age_seconds"`
	Actions    []string  `json:"actions"`
}
type ReviewPage struct {
	Items      []ReviewSummary `json:"items"`
	NextCursor string          `json:"next_cursor,omitempty"`
}

func (s *Store) ListReviewRequests(ctx context.Context, p ReviewerPrincipal, cursor, status string, limit int) (ReviewPage, error) {
	page := ReviewPage{Items: []ReviewSummary{}}
	if p.AgencyID != s.opts.AgencyID || !p.Can("list") {
		return page, ErrDenied
	}
	if limit < 1 || limit > 100 || len(cursor) > 128 || (status != "" && status != "pending" && status != "information_required" && status != "approved" && status != "denied" && status != "cancelled") {
		return page, ErrConflict
	}
	rows, err := s.pool.Query(ctx, `SELECT id,account_id,state,created_at,version FROM requests WHERE service_id=$1 AND id>$2 AND ($3='' OR state=$3) ORDER BY id LIMIT $4`, s.serviceID, cursor, status, limit+1)
	if err != nil {
		return page, ErrUnavailable
	}
	defer rows.Close()
	for rows.Next() {
		var r ReviewSummary
		if rows.Scan(&r.ID, &r.AccountID, &r.Status, &r.CreatedAt, &r.Version) != nil {
			return page, ErrUnavailable
		}
		if len(page.Items) == limit {
			page.NextCursor = page.Items[len(page.Items)-1].ID
			break
		}
		r.AgeSeconds = max(0, int64(time.Since(r.CreatedAt).Seconds()))
		r.Actions = []string{}
		if r.Status == "pending" && p.Can("review") && (p.ApplicantAccountID == "" || p.ApplicantAccountID != r.AccountID) {
			r.Actions = []string{"approve", "deny", "request_information"}
		}
		page.Items = append(page.Items, r)
	}
	if rows.Err() != nil {
		return page, ErrUnavailable
	}
	return page, nil
}

// reviewerPasswordHash validates an identity before a transaction begins.
func (s *Store) reviewerPasswordHash(p ReviewerPrincipal, password string) ([]byte, error) {
	if p.AgencyID != s.opts.AgencyID || !validText(p.ID, 128) || len(password) < 24 || len(password) > 72 || len(p.Roles) == 0 || len(p.Roles) > 3 || len(p.ApplicantAccountID) > 128 {
		return nil, ErrConflict
	}
	seen := map[string]bool{}
	for _, role := range p.Roles {
		if seen[role] || (role != "viewer" && role != "reviewer" && role != "agency-admin") {
			return nil, ErrConflict
		}
		seen[role] = true
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, ErrUnavailable
	}
	return hash, nil
}

// ProvisionReviewer seeds identities without overwriting existing records.
func (s *Store) ProvisionReviewer(ctx context.Context, p ReviewerPrincipal, password string, seeded bool) error {
	hash, err := s.reviewerPasswordHash(p, password)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO reviewer_identities(id,password_hash,roles,applicant_account_id,seeded_local) VALUES($1,$2,$3,NULLIF($4,''),$5) ON CONFLICT DO NOTHING`, p.ID, string(hash), p.Roles, p.ApplicantAccountID, seeded)
	return dbError(err)
}

// ConfigureReviewer commits identity creation and its administrator attribution together.
func (s *Store) ConfigureReviewer(ctx context.Context, actor, subject ReviewerPrincipal, password string) error {
	if actor.AgencyID != s.opts.AgencyID || !validText(actor.ID, 128) || !actor.Can("configure") {
		return ErrDenied
	}
	hash, err := s.reviewerPasswordHash(subject, password)
	if err != nil {
		return err
	}
	return s.transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO reviewer_identities(id,password_hash,roles,applicant_account_id,seeded_local) VALUES($1,$2,$3,NULLIF($4,''),false) ON CONFLICT DO NOTHING`, subject.ID, string(hash), subject.Roles, subject.ApplicantAccountID); err != nil {
			return dbError(err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO reviewer_security_audit(principal,operation,outcome) VALUES($1,'configure','success')`, actor.ID)
		return dbError(err)
	})
}

// AuthenticateReviewer loads the authoritative agency principal and records failures without secrets.
func (s *Store) AuthenticateReviewer(ctx context.Context, id, password string, staging bool) (ReviewerPrincipal, error) {
	p := ReviewerPrincipal{AgencyID: s.opts.AgencyID}
	var hash string
	var seeded bool
	err := s.pool.QueryRow(ctx, `SELECT id,password_hash,roles,COALESCE(applicant_account_id,''),seeded_local FROM reviewer_identities WHERE id=$1`, id).Scan(&p.ID, &hash, &p.Roles, &p.ApplicantAccountID, &seeded)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ReviewerPrincipal{}, ErrUnavailable
	}
	if err != nil {
		hash = "$2a$10$7EqJtq98hPqEX7fNZaFWoO5r6Q17pbtL0yGeXfHn8YW6ZJ.XjV3mK"
	}
	valid := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil && err == nil && !(staging && seeded)
	outcome := "denied"
	if valid {
		outcome = "success"
	}
	s.SecurityAudit(ctx, id, "authenticate", outcome)
	if !valid {
		return ReviewerPrincipal{}, ErrDenied
	}
	return p, nil
}
func (s *Store) SecurityAudit(ctx context.Context, principal, operation, outcome string) {
	if len(principal) > 128 {
		principal = principal[:128]
	}
	_, _ = s.pool.Exec(ctx, `INSERT INTO reviewer_security_audit(principal,operation,outcome) VALUES($1,$2,$3)`, principal, operation, outcome)
}

// OperatorServicePrincipal derives the service identity from the authenticated
// transport, never from the operator's caller-supplied audit label.
func (s *Store) OperatorServicePrincipal(ctx context.Context) (ReviewerPrincipal, error) {
	p := ReviewerPrincipal{ID: "operator-service", AgencyID: s.opts.AgencyID, Roles: []string{"reviewer"}}
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(applicant_account_id,'') FROM reviewer_identities WHERE id='operator-service'`).Scan(&p.ApplicantAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return ReviewerPrincipal{}, ErrUnavailable
	}
	return p, nil
}

// ReviewDetail contains only the current bounded synthetic prompt and answer.
type ReviewDetail struct {
	ID            string `json:"id"`
	State         string `json:"state"`
	Version       int64  `json:"version"`
	PromptVersion int64  `json:"prompt_version"`
	Prompt        string `json:"prompt"`
	Response      string `json:"response"`
}

func (s *Store) GetReviewDetail(ctx context.Context, p ReviewerPrincipal, id string) (out ReviewDetail, err error) {
	if p.AgencyID != s.opts.AgencyID {
		return out, ErrNotFound
	}
	if !p.Can("review") || !validText(p.ID, 128) {
		return out, ErrDenied
	}
	if !validText(id, 128) {
		return out, ErrNotFound
	}
	err = s.pool.QueryRow(ctx, `SELECT id,state,version,prompt_version,prompt,response FROM requests WHERE id=$1 AND service_id=$2`, id, s.serviceID).Scan(&out.ID, &out.State, &out.Version, &out.PromptVersion, &out.Prompt, &out.Response)
	if err != nil {
		return ReviewDetail{}, dbError(err)
	}
	if out.Version < 1 || out.PromptVersion < 0 || (out.PromptVersion == 0 && (out.Prompt != "" || out.Response != "")) || (out.PromptVersion > 0 && out.Prompt != "confirm_synthetic_eligibility") || (out.Response != "" && out.Response != "yes" && out.Response != "no") {
		return ReviewDetail{}, ErrUnavailable
	}
	return out, nil
}
