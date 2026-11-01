// Package agency owns synthetic accounts, grants, workflow, policy, and audit.
// Store accepts verified pairwise subjects only. Authentication and encrypted
// assertion validation belong at the agency transport boundary.
package agency

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
)

//go:embed schema.sql
var schema string

//go:embed migrations/001_reviewers.sql
var reviewerMigration string

type Store struct {
	pool      *pgxpool.Pool
	serviceID string
	policy    *policy
	opts      Options
}

func NewStore(ctx context.Context, dsn, serviceID string) (*Store, error) {
	return NewStoreWithOptions(ctx, dsn, serviceID, Options{})
}

// NewStoreWithOptions migrates an agency-owned database and refuses a database
// already bound to another service. Supply a distinct database role per agency.
func NewStoreWithOptions(ctx context.Context, dsn, serviceID string, opts Options) (*Store, error) {
	if !validText(serviceID, 64) {
		return nil, ErrConflict
	}
	if opts.AgencyID == "" {
		opts.AgencyID = serviceID
	}
	if opts.PolicyVersion == "" {
		opts.PolicyVersion = "demo-policy-v1"
	}
	if !validText(opts.PolicyVersion, 64) || opts.DecisionTTL < 0 || opts.DecisionTTL > 120*time.Second {
		return nil, ErrConflict
	}
	if opts.DecisionTTL == 0 {
		opts.DecisionTTL = 30 * time.Second
	}
	p, err := newPolicy(ctx, opts)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, ErrUnavailable
	}
	s := &Store{pool: pool, serviceID: serviceID, policy: p, opts: opts}
	if err = s.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback(ctx)
	// PostgreSQL advisory locks are database scoped. Serialize initial migration.
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1790634826)"); err != nil {
		return ErrUnavailable
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return ErrUnavailable
	}
	if _, err = tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS agency_schema_version (version integer NOT NULL)"); err != nil {
		return ErrUnavailable
	}
	var version int
	err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(version),0) FROM agency_schema_version").Scan(&version)
	if err != nil {
		return ErrUnavailable
	}
	if version < 0 || version > 1 {
		return ErrConflict
	}
	if version == 0 {
		if _, err = tx.Exec(ctx, reviewerMigration); err != nil {
			return ErrUnavailable
		}
		if _, err = tx.Exec(ctx, "INSERT INTO agency_schema_version(version) VALUES(1)"); err != nil {
			return ErrUnavailable
		}
	}
	if _, err = tx.Exec(ctx, "INSERT INTO agency_metadata(singleton,service_id) VALUES(true,$1) ON CONFLICT DO NOTHING", s.serviceID); err != nil {
		return ErrUnavailable
	}
	var serviceID string
	if err = tx.QueryRow(ctx, "SELECT service_id FROM agency_metadata WHERE singleton").Scan(&serviceID); err != nil {
		return ErrUnavailable
	}
	if serviceID != s.serviceID {
		return ErrConflict
	}
	return dbError(tx.Commit(ctx))
}

func (s *Store) Close()                          { s.pool.Close() }
func (s *Store) Ready(ctx context.Context) error { return dbError(s.pool.Ping(ctx)) }
func validText(v string, max int) bool {
	return strings.TrimSpace(v) != "" && len(v) <= max && !strings.ContainsRune(v, 0)
}
func opaque(prefix string) string { return prefix + rand.Text() }
func dbError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrConflict
	}
	return ErrUnavailable
}

func (s *Store) transaction(ctx context.Context, work func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback(ctx)
	if err = work(tx); err != nil {
		return err
	}
	return dbError(tx.Commit(ctx))
}

// account serializes changes for one durable account, including idempotency.
// Retired subject aliases are retained to prevent later accidental enrollment.
func (s *Store) account(ctx context.Context, tx pgx.Tx, subject string, create bool) (string, error) {
	if !validText(subject, 512) {
		return "", ErrDenied
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", subject); err != nil {
		return "", ErrUnavailable
	}
	var id string
	var current bool
	err := tx.QueryRow(ctx, "SELECT account_id,current FROM subject_aliases WHERE subject=$1", subject).Scan(&id, &current)
	if errors.Is(err, pgx.ErrNoRows) && create {
		id = opaque("acct_")
		if _, err = tx.Exec(ctx, "INSERT INTO accounts(id) VALUES($1)", id); err != nil {
			return "", dbError(err)
		}
		if _, err = tx.Exec(ctx, "INSERT INTO subject_aliases(subject,account_id) VALUES($1,$2)", subject, id); err != nil {
			return "", dbError(err)
		}
		if _, err = tx.Exec(ctx, "INSERT INTO grants(account_id,state) VALUES($1,'unconnected')", id); err != nil {
			return "", dbError(err)
		}
		current = true
	} else if err != nil {
		return "", dbError(err)
	}
	if !current {
		return "", ErrDenied
	}
	if err = tx.QueryRow(ctx, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE", id).Scan(&id); err != nil {
		return "", dbError(err)
	}
	return id, nil
}

func (s *Store) audit(ctx context.Context, tx pgx.Tx, account, actor, operation, prior, next, ref string) error {
	_, err := tx.Exec(ctx, "INSERT INTO audit(account_id,actor,operation,reason,prior_state,next_state,policy_version,decision_ref) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", account, actor, operation, "synthetic_demo_"+operation, prior, next, s.opts.PolicyVersion, ref)
	return dbError(err)
}

// Enroll is an operator fixture hook, never a citizen endpoint. It only inserts
// a new synthetic grant; repeat enrollment cannot overwrite an existing grant.
func (s *Store) Enroll(ctx context.Context, subject, initialGrantState string) error {
	if !grantState(initialGrantState) {
		return ErrConflict
	}
	return s.transaction(ctx, func(tx pgx.Tx) error {
		if !validText(subject, 512) {
			return ErrDenied
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", subject); err != nil {
			return ErrUnavailable
		}
		var old string
		err := tx.QueryRow(ctx, "SELECT g.state FROM grants g JOIN subject_aliases a ON a.account_id=g.account_id WHERE a.subject=$1", subject).Scan(&old)
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return ErrUnavailable
		}
		id, err := s.account(ctx, tx, subject, true)
		if err != nil {
			return err
		}
		if exists {
			if err = tx.QueryRow(ctx, "SELECT state FROM grants WHERE account_id=$1", id).Scan(&old); err != nil {
				return dbError(err)
			}
			if old != initialGrantState {
				return ErrConflict
			}
			return nil
		}
		if _, err = tx.Exec(ctx, "UPDATE grants SET state=$2,updated_at=clock_timestamp() WHERE account_id=$1", id, initialGrantState); err != nil {
			return dbError(err)
		}
		return s.audit(ctx, tx, id, "fixture-operator", "enroll", "unconnected", initialGrantState, opaque("dec_"))
	})
}

func grantState(state string) bool {
	switch state {
	case "unconnected", "active", "denied", "suspended", "revoked", "expired":
		return true
	}
	return false
}

func (s *Store) CreateRequest(ctx context.Context, subject, key string) (contracts.AccessRequest, error) {
	return s.CreateRequestWithPayload(ctx, subject, key, []byte(`{"purpose":"request_access"}`))
}

// CreateRequestWithPayload stores only a payload digest. The caller supplies a
// canonical, validated payload; conflicting key reuse cannot create new work.
// Unknown verified subjects receive an account mapping with no active grant.
func (s *Store) CreateRequestWithPayload(ctx context.Context, subject, key string, payload []byte) (out contracts.AccessRequest, err error) {
	if !validText(key, 128) || len(payload) > 4096 {
		return out, ErrConflict
	}
	digest := sha256.Sum256(payload)
	fingerprint := hex.EncodeToString(digest[:])
	err = s.transaction(ctx, func(tx pgx.Tx) error {
		account, err := s.account(ctx, tx, subject, true)
		if err != nil {
			return err
		}
		var stored, id string
		err = tx.QueryRow(ctx, "SELECT fingerprint,request_id FROM idempotency WHERE account_id=$1 AND service_id=$2 AND operation='request_access' AND key=$3", account, s.serviceID, key).Scan(&stored, &id)
		if err == nil {
			if stored != fingerprint {
				return ErrConflict
			}
			out, err = s.readRequest(ctx, tx, account, id, false)
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return ErrUnavailable
		}
		var state string
		if err = tx.QueryRow(ctx, "SELECT state FROM grants WHERE account_id=$1", account).Scan(&state); err != nil {
			return dbError(err)
		}
		if state == "active" || state == "suspended" {
			return ErrConflict
		}
		id = opaque("req_")
		ref := opaque("dec_")
		err = tx.QueryRow(ctx, "INSERT INTO requests(id,account_id,service_id,state,policy_version,decision_ref) VALUES($1,$2,$3,'pending',$4,$5) RETURNING id,service_id,state,created_at,updated_at", id, account, s.serviceID, s.opts.PolicyVersion, ref).Scan(&out.Id, &out.ServiceId, &out.State, &out.CreatedAt, &out.UpdatedAt)
		if err != nil {
			return dbError(err)
		}
		if _, err = tx.Exec(ctx, "INSERT INTO idempotency(account_id,service_id,operation,key,fingerprint,request_id) VALUES($1,$2,'request_access',$3,$4,$5)", account, s.serviceID, key, fingerprint, id); err != nil {
			return dbError(err)
		}
		return s.audit(ctx, tx, account, "verified-citizen", "request_access", "none", "pending", ref)
	})
	return out, err
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (s *Store) readRequest(ctx context.Context, q rowQuerier, account, id string, lock bool) (out contracts.AccessRequest, err error) {
	query := "SELECT id,service_id,state,created_at,updated_at FROM requests WHERE account_id=$1 AND service_id=$2 AND id=$3"
	if lock {
		query += " FOR UPDATE"
	}
	err = q.QueryRow(ctx, query, account, s.serviceID, id).Scan(&out.Id, &out.ServiceId, &out.State, &out.CreatedAt, &out.UpdatedAt)
	return out, dbError(err)
}

func (s *Store) GetRequest(ctx context.Context, subject, id string) (out contracts.AccessRequest, err error) {
	if !validText(subject, 512) {
		return out, ErrNotFound
	}
	var account string
	err = s.pool.QueryRow(ctx, "SELECT account_id FROM subject_aliases WHERE subject=$1 AND current", subject).Scan(&account)
	if err != nil {
		return out, dbError(err)
	}
	return s.readRequest(ctx, s.pool, account, id, false)
}

func (s *Store) ListRequests(ctx context.Context, subject string) ([]contracts.AccessRequest, error) {
	rows, err := s.pool.Query(ctx, "SELECT r.id,r.service_id,r.state,r.created_at,r.updated_at FROM requests r JOIN subject_aliases a ON a.account_id=r.account_id WHERE a.subject=$1 AND a.current AND r.service_id=$2 ORDER BY r.created_at,r.id", subject, s.serviceID)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer rows.Close()
	out := []contracts.AccessRequest{}
	for rows.Next() {
		var r contracts.AccessRequest
		if err = rows.Scan(&r.Id, &r.ServiceId, &r.State, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, ErrUnavailable
		}
		out = append(out, r)
	}
	return out, dbError(rows.Err())
}

func (s *Store) CancelRequest(ctx context.Context, subject, id string) (contracts.AccessRequest, error) {
	return s.cancel(ctx, subject, id, "")
}
func (s *Store) CancelRequestWithKey(ctx context.Context, subject, id, key string) (contracts.AccessRequest, error) {
	if !validText(key, 128) {
		return contracts.AccessRequest{}, ErrConflict
	}
	return s.cancel(ctx, subject, id, key)
}

// Approval and cancellation take the same account then request row locks. The
// first transaction to acquire those locks commits its transition; the loser
// returns ErrConflict and cannot alter the winner's grant or request state.
func (s *Store) cancel(ctx context.Context, subject, id, key string) (out contracts.AccessRequest, err error) {
	err = s.transaction(ctx, func(tx pgx.Tx) error {
		account, err := s.account(ctx, tx, subject, false)
		if errors.Is(err, ErrDenied) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if key != "" {
			var existing string
			err = tx.QueryRow(ctx, "SELECT fingerprint FROM idempotency WHERE account_id=$1 AND service_id=$2 AND operation='cancel_request' AND key=$3", account, s.serviceID, key).Scan(&existing)
			if err == nil && existing != id {
				return ErrConflict
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return ErrUnavailable
			}
		}
		out, err = s.readRequest(ctx, tx, account, id, true)
		if err != nil {
			return err
		}
		if out.State != contracts.AccessRequestStatePending && out.State != contracts.AccessRequestStateCancelled {
			return ErrConflict
		}
		if key != "" {
			if _, err = tx.Exec(ctx, "INSERT INTO idempotency(account_id,service_id,operation,key,fingerprint,request_id) VALUES($1,$2,'cancel_request',$3,$4,$4) ON CONFLICT DO NOTHING", account, s.serviceID, key, id); err != nil {
				return dbError(err)
			}
		}
		if out.State == contracts.AccessRequestStateCancelled {
			return nil
		}
		err = tx.QueryRow(ctx, "UPDATE requests SET state='cancelled',updated_at=clock_timestamp() WHERE id=$1 RETURNING updated_at", id).Scan(&out.UpdatedAt)
		if err != nil {
			return dbError(err)
		}
		out.State = contracts.AccessRequestStateCancelled
		return s.audit(ctx, tx, account, "verified-citizen", "cancel_request", "pending", "cancelled", opaque("dec_"))
	})
	return out, err
}

// Review is an operator-only hook. Authentication and agency-scoped operator
// credentials must be enforced by its private CLI/transport, never citizen APIs.
func (s *Store) Review(ctx context.Context, operator, requestID, decision string) error {
	if !validText(operator, 256) {
		return ErrDenied
	}
	target := ""
	switch decision {
	case "approve", "approved":
		target = "approved"
	case "deny", "denied":
		target = "denied"
	default:
		return ErrConflict
	}
	return s.review(ctx, operator, requestID, target, decision, "")
}

func (s *Store) review(ctx context.Context, operator, requestID, target, decision, applicantAccountID string) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		var account string
		if err := tx.QueryRow(ctx, "SELECT account_id FROM requests WHERE id=$1 AND service_id=$2", requestID, s.serviceID).Scan(&account); err != nil {
			return dbError(err)
		}
		if applicantAccountID != "" && applicantAccountID == account {
			return ErrDenied
		}
		if err := tx.QueryRow(ctx, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE", account).Scan(&account); err != nil {
			return dbError(err)
		}
		req, err := s.readRequest(ctx, tx, account, requestID, true)
		if err != nil {
			return err
		}
		if string(req.State) == target {
			return nil
		}
		if req.State != contracts.AccessRequestStatePending {
			return ErrConflict
		}
		ref := opaque("dec_")
		if _, err = tx.Exec(ctx, "UPDATE requests SET state=$2,updated_at=clock_timestamp(),policy_version=$3,decision_ref=$4 WHERE id=$1", requestID, target, s.opts.PolicyVersion, ref); err != nil {
			return dbError(err)
		}
		grant := "denied"
		if target == "approved" {
			grant = "active"
		}
		var priorGrant string
		if err = tx.QueryRow(ctx, "SELECT state FROM grants WHERE account_id=$1", account).Scan(&priorGrant); err != nil {
			return dbError(err)
		}
		if _, err = tx.Exec(ctx, "UPDATE grants SET state=$2,expires_at=NULL,updated_at=clock_timestamp() WHERE account_id=$1", account, grant); err != nil {
			return dbError(err)
		}
		if err = s.audit(ctx, tx, account, operator, "grant_"+decision, priorGrant, grant, ref); err != nil {
			return err
		}
		return s.audit(ctx, tx, account, operator, "review_"+decision, "pending", target, ref)
	})
}

func (s *Store) SetGrant(ctx context.Context, operator, subject, state string) error {
	if !validText(operator, 256) {
		return ErrDenied
	}
	if state != "active" && state != "suspended" && state != "revoked" && state != "expired" {
		return ErrConflict
	}
	return s.transaction(ctx, func(tx pgx.Tx) error {
		account, err := s.account(ctx, tx, subject, false)
		if err != nil {
			return err
		}
		var prior string
		if err = tx.QueryRow(ctx, "SELECT state FROM grants WHERE account_id=$1", account).Scan(&prior); err != nil {
			return dbError(err)
		}
		if prior == state {
			return nil
		}
		if state == "suspended" && prior != "active" || state == "expired" && prior != "active" || state == "active" && prior != "suspended" {
			return ErrConflict
		}
		if _, err = tx.Exec(ctx, "UPDATE grants SET state=$2,updated_at=clock_timestamp() WHERE account_id=$1", account, state); err != nil {
			return dbError(err)
		}
		return s.audit(ctx, tx, account, operator, "set_grant", prior, state, opaque("dec_"))
	})
}

func (s *Store) Status(ctx context.Context, subject string, proof federation.Assurance) (contracts.ServiceStatus, error) {
	return s.Authorize(ctx, subject, "status", proof)
}

func (s *Store) Authorize(ctx context.Context, subject, action string, proof federation.Assurance) (contracts.ServiceStatus, error) {
	return s.authorizeAt(ctx, subject, action, proof, time.Now().UTC())
}

// authorizeAt centralizes a single security-clock instant; production callers use Authorize.
func (s *Store) authorizeAt(ctx context.Context, subject, action string, proof federation.Assurance, now time.Time) (contracts.ServiceStatus, error) {
	out := contracts.ServiceStatus{ServiceId: s.serviceID, State: contracts.ServiceStateUnavailable, Effect: contracts.EffectIndeterminate, ReasonCode: "agency_unavailable", PolicyVersion: s.opts.PolicyVersion, DecisionRef: opaque("dec_"), CheckedAt: now, ValidUntil: now.Add(s.opts.DecisionTTL), AllowedActions: []string{}}
	grant := "unconnected"
	var expires *time.Time
	var current bool
	var pending *string
	err := s.pool.QueryRow(ctx, "SELECT g.state,g.expires_at,a.current,(SELECT r.id FROM requests r WHERE r.account_id=a.account_id AND r.service_id=$2 AND r.state='pending' LIMIT 1) FROM subject_aliases a JOIN grants g ON g.account_id=a.account_id WHERE a.subject=$1", subject, s.serviceID).Scan(&grant, &expires, &current, &pending)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, ErrUnavailable
	}
	if err == nil && !current {
		subject = ""
	}
	if pending != nil && grant != "active" && grant != "suspended" && grant != "revoked" {
		grant = "pending"
	}
	in := policyInput{Subject: subject, ServiceID: s.serviceID, Resource: s.serviceID, Action: action, Grant: grant, Proof: proof, Now: now}
	if expires != nil {
		in.GrantExpires = *expires
		if expires.After(now) && expires.Before(out.ValidUntil) {
			out.ValidUntil = *expires
		}
	}
	d, err := s.policy.evaluate(ctx, in)
	if err != nil {
		return out, ErrUnavailable
	}
	proofJSON, err := json.Marshal(proof)
	if err != nil {
		return out, ErrUnavailable
	}
	if _, err = s.pool.Exec(ctx, "INSERT INTO decisions(id,subject,action,effect,reason,policy_version,proof,checked_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", out.DecisionRef, subject, action, d.Effect, d.Reason, s.opts.PolicyVersion, proofJSON, now); err != nil {
		return out, ErrUnavailable
	}
	if d.Effect != contracts.EffectAssuranceRequired && proof.AuthTime != nil {
		if maxAge := s.policy.effectiveMaxAuthAge(action); maxAge > 0 {
			if deadline := proof.AuthTime.Add(maxAge); deadline.After(now) && deadline.Before(out.ValidUntil) {
				out.ValidUntil = deadline
			}
		}
	}
	out.Effect = d.Effect
	out.ReasonCode = d.Reason
	out.RequestRef = pending
	switch grant {
	case "active":
		out.State = contracts.ServiceStateActive
	case "pending":
		out.State = contracts.ServiceStatePending
	case "suspended":
		out.State = contracts.ServiceStateSuspended
	case "expired":
		out.State = contracts.ServiceStateExpired
	case "denied", "revoked":
		out.State = contracts.ServiceStateActionRequired
	default:
		out.State = contracts.ServiceStateUnconnected
	}
	if d.Reason == "grant_expired" {
		out.State = contracts.ServiceStateExpired
	}
	if d.Effect == contracts.EffectAssuranceRequired {
		out.State = contracts.ServiceStateActionRequired
		out.RequestRef = nil
		requirements := s.policy.publicRequirements(action)
		steps := []contracts.NextStep{{Kind: contracts.ContactAgency}}
		out.VerificationRequirements, out.NextSteps = &requirements, &steps
		return out, nil
	}
	if d.Reason == "principal_required" || d.Reason == "unsupported_action" {
		out.AllowedActions = []string{}
		out.RequestRef = nil
		return out, nil
	}
	out.AllowedActions = []string{"view_status"}
	if grant == "active" && d.Effect == contracts.EffectAllow {
		out.AllowedActions = append(out.AllowedActions, "launch")
	}
	if grant == "pending" {
		out.AllowedActions = append(out.AllowedActions, "cancel_request")
	}
	if grant == "unconnected" || grant == "denied" || grant == "revoked" || grant == "expired" {
		out.AllowedActions = append(out.AllowedActions, "request_access")
	}
	return out, nil
}

// MigrateSubject retires the old alias and moves the verified subject to the
// same account. Existing requests/grants keep their original durable owner.
// A subject already assigned to any account cannot merge or replace accounts.
func (s *Store) MigrateSubject(ctx context.Context, operator, oldSubject, newSubject string) error {
	if !validText(operator, 256) {
		return ErrDenied
	}
	if !validText(oldSubject, 512) || !validText(newSubject, 512) || oldSubject == newSubject {
		return ErrConflict
	}
	return s.transaction(ctx, func(tx pgx.Tx) error {
		subjects := []string{oldSubject, newSubject}
		sort.Strings(subjects)
		for _, subject := range subjects {
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", subject); err != nil {
				return ErrUnavailable
			}
		}
		account, err := s.account(ctx, tx, oldSubject, false)
		if err != nil {
			return err
		}
		var exists bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM subject_aliases WHERE subject=$1)", newSubject).Scan(&exists); err != nil {
			return dbError(err)
		}
		if exists {
			return ErrConflict
		}
		if _, err = tx.Exec(ctx, "UPDATE subject_aliases SET current=false WHERE subject=$1", oldSubject); err != nil {
			return dbError(err)
		}
		if _, err = tx.Exec(ctx, "INSERT INTO subject_aliases(subject,account_id) VALUES($1,$2)", newSubject, account); err != nil {
			return dbError(err)
		}
		return s.audit(ctx, tx, account, operator, "migrate_subject", "current_alias", "rotated_alias", opaque("dec_"))
	})
}
