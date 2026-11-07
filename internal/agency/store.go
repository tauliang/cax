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

//go:embed migrations/002_request_workflow.sql
var workflowMigration string

//go:embed migrations/003_timed_grants.sql
var grantsMigration string

//go:embed migrations/004_lifecycle_events.sql
var eventsMigration string

//go:embed migrations/005_agency_event_issuer.sql
var eventIssuerMigration string

//go:embed migrations/006_event_delivery.sql
var deliveryMigration string

type Store struct {
	deliveryMetrics deliveryMetrics
	eventIssuer     string
	pool            *pgxpool.Pool
	serviceID       string
	policy          *policy
	opts            Options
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
	configuredIssuer := opts.AgencyID
	if configuredIssuer != "" && !validText(configuredIssuer, 64) {
		return nil, ErrConflict
	}
	if opts.AgencyID == "" {
		opts.AgencyID = serviceID
	}
	if opts.PolicyVersion == "" {
		opts.PolicyVersion = "demo-policy-v1"
	}
	if opts.BusinessNow != nil && !opts.AllowSyntheticBusinessClock {
		return nil, ErrConflict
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
	s := &Store{eventIssuer: configuredIssuer, pool: pool, serviceID: serviceID, policy: p, opts: opts}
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
	if version < 0 || version > 6 {
		return ErrConflict
	}
	if version == 0 {
		if _, err = tx.Exec(ctx, reviewerMigration); err != nil {
			return ErrUnavailable
		}
		if _, err = tx.Exec(ctx, "INSERT INTO agency_schema_version(version) VALUES(1)"); err != nil {
			return ErrUnavailable
		}
		version = 1
	}
	if version == 1 {
		if _, err = tx.Exec(ctx, workflowMigration); err != nil {
			return ErrUnavailable
		}
		if _, err = tx.Exec(ctx, "INSERT INTO agency_schema_version(version) VALUES(2)"); err != nil {
			return ErrUnavailable
		}
	}
	if version <= 2 {
		if _, err = tx.Exec(ctx, grantsMigration); err != nil {
			return ErrUnavailable
		}
		if _, err = tx.Exec(ctx, "INSERT INTO agency_schema_version(version) VALUES(3)"); err != nil {
			return ErrUnavailable
		}
	}
	if version <= 3 {
		if _, err = tx.Exec(ctx, eventsMigration); err != nil {
			return ErrUnavailable
		}
		if _, err = tx.Exec(ctx, "INSERT INTO agency_schema_version(version) VALUES(4)"); err != nil {
			return ErrUnavailable
		}
	}
	if version <= 4 {
		if _, err = tx.Exec(ctx, eventIssuerMigration); err != nil {
			return ErrUnavailable
		}
		if _, err = tx.Exec(ctx, "INSERT INTO agency_schema_version(version) VALUES(5)"); err != nil {
			return ErrUnavailable
		}
	}
	if version <= 5 {
		if _, err = tx.Exec(ctx, deliveryMigration); err != nil {
			return ErrUnavailable
		}
		if _, err = tx.Exec(ctx, "INSERT INTO agency_schema_version(version) VALUES(6)"); err != nil {
			return ErrUnavailable
		}
	}
	if _, err = tx.Exec(ctx, "INSERT INTO agency_metadata(singleton,service_id,agency_id) VALUES(true,$1,NULLIF($2,'')) ON CONFLICT DO NOTHING", s.serviceID, s.eventIssuer); err != nil {
		return ErrUnavailable
	}
	if _, err = tx.Exec(ctx, "UPDATE agency_metadata SET agency_id=$1 WHERE singleton AND agency_id IS NULL AND $1<>''", s.eventIssuer); err != nil {
		return ErrUnavailable
	}
	var serviceID, pinnedIssuer string
	if err = tx.QueryRow(ctx, "SELECT service_id,COALESCE(agency_id,'') FROM agency_metadata WHERE singleton").Scan(&serviceID, &pinnedIssuer); err != nil {
		return ErrUnavailable
	}
	if serviceID != s.serviceID || (s.eventIssuer != "" && s.eventIssuer != pinnedIssuer) {
		return ErrConflict
	}
	s.eventIssuer = pinnedIssuer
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
	// Single agency admission order: capacity, reviewer idempotency, account,
	// request/grant. Includes lazy materialization and multi-account review pages.
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1790634828)"); err != nil {
		return ErrUnavailable
	}
	businessStamp := ""
	if s.opts.BusinessNow != nil || s.opts.SecurityNow != nil {
		businessStamp = s.businessNow(s.securityNow()).Format(time.RFC3339Nano)
	}
	if _, err = tx.Exec(ctx, "SELECT set_config('cax.security_now',$1,true),set_config('cax.business_now',$2,true)", s.securityNow().Format(time.RFC3339Nano), businessStamp); err != nil {
		return ErrUnavailable
	}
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
		schedule := s.defaultSchedule()
		var starts, expires, due *time.Time
		if initialGrantState == "active" || initialGrantState == "suspended" {
			starts = &schedule.StartsAt
			expires = &schedule.ExpiresAt
			due = &schedule.ReviewDueAt
		}
		if _, err = tx.Exec(ctx, "UPDATE grants SET state=$2,starts_at=$3,expires_at=$4,review_due_at=$5,updated_at=clock_timestamp() WHERE account_id=$1", id, initialGrantState, starts, expires, due); err != nil {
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
		g, err := s.materializeGrant(ctx, tx, account, s.businessNow(s.securityNow()))
		if err != nil {
			return err
		}
		state := g.State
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
	if out.State == "information_required" {
		out.State = contracts.AccessRequestStatePending
	}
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
		if r.State == "information_required" {
			r.State = contracts.AccessRequestStatePending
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
		var prior string
		if err = tx.QueryRow(ctx, "SELECT state FROM requests WHERE id=$1", id).Scan(&prior); err != nil {
			return dbError(err)
		}
		err = tx.QueryRow(ctx, "UPDATE requests SET state='cancelled',version=version+1,updated_at=clock_timestamp() WHERE id=$1 RETURNING updated_at", id).Scan(&out.UpdatedAt)
		if err != nil {
			return dbError(err)
		}
		out.State = contracts.AccessRequestStateCancelled
		return s.audit(ctx, tx, account, "verified-citizen", "cancel_request", prior, "cancelled", opaque("dec_"))
	})
	return out, err
}

// SetGrant is retired: all callers must supply an explicit version and retry key
// to ReviewGrant. It cannot revive or change a durable grant.
func (s *Store) SetGrant(ctx context.Context, operator, subject, state string) error {
	if !validText(operator, 256) {
		return ErrDenied
	}
	return ErrConflict
}

func (s *Store) Status(ctx context.Context, subject string, proof federation.Assurance) (contracts.ServiceStatus, error) {
	return s.Authorize(ctx, subject, "status", proof)
}

func (s *Store) Authorize(ctx context.Context, subject, action string, proof federation.Assurance) (contracts.ServiceStatus, error) {
	return s.authorizeAt(ctx, subject, action, proof, s.securityNow())
}

// authorizeAt centralizes a single security-clock instant; production callers use Authorize.
func (s *Store) authorizeAt(ctx context.Context, subject, action string, proof federation.Assurance, now time.Time) (contracts.ServiceStatus, error) {
	out := contracts.ServiceStatus{ServiceId: s.serviceID, State: contracts.ServiceStateUnavailable, Effect: contracts.EffectIndeterminate, ReasonCode: "agency_unavailable", PolicyVersion: s.opts.PolicyVersion, DecisionRef: opaque("dec_"), CheckedAt: now, ValidUntil: now.Add(s.opts.DecisionTTL), AllowedActions: []string{}}
	grant := "unconnected"
	business := s.businessNow(now)
	var pending *string
	var schedule ReviewedGrant
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		account, e := s.account(ctx, tx, subject, false)
		if errors.Is(e, ErrNotFound) {
			return nil
		}
		if errors.Is(e, ErrDenied) {
			subject = ""
			return nil
		}
		if e != nil {
			return e
		}
		schedule, e = s.materializeGrant(ctx, tx, account, business)
		if e != nil {
			return e
		}
		grant = schedule.State
		return dbError(tx.QueryRow(ctx, "SELECT (SELECT id FROM requests WHERE account_id=$1 AND service_id=$2 AND state IN ('pending','information_required') LIMIT 1)", account, s.serviceID).Scan(&pending))
	})
	if err != nil {
		return out, err
	}
	if pending != nil && (grant == "unconnected" || grant == "denied") {
		grant = "pending"
	}
	if grant == "active" && business.Before(schedule.StartsAt) {
		grant = "scheduled"
	}
	for _, boundary := range []time.Time{schedule.StartsAt, schedule.ExpiresAt} {
		if boundary.After(business) {
			deadline := now.Add(boundary.Sub(business))
			if deadline.Before(out.ValidUntil) {
				out.ValidUntil = deadline
			}
		}
	}
	in := policyInput{Subject: subject, ServiceID: s.serviceID, Resource: s.serviceID, Action: action, Grant: grant, Proof: proof, Now: now}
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
	if !schedule.ExpiresAt.IsZero() {
		deadline := schedule.ExpiresAt
		next := contracts.GrantContactAgency
		if grant == "scheduled" {
			deadline = schedule.StartsAt
			next = contracts.GrantWaitForActivation
		}
		if grant == "expired" || grant == "revoked" {
			next = contracts.GrantRequestAccess
		}
		out.GrantDeadline = &deadline
		out.GrantNextAction = &next
	}
	out.Effect = d.Effect
	out.ReasonCode = d.Reason
	out.RequestRef = pending
	switch grant {
	case "active":
		out.State = contracts.ServiceStateActive
	case "scheduled":
		out.State = contracts.ServiceStateActionRequired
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
		out.GrantDeadline = nil
		out.GrantNextAction = nil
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
