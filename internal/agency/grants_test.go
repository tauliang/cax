package agency

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/federation"
	"sync/atomic"
	"testing"
	"time"
)

func TestTimedGrantBoundariesAndTerminal(t *testing.T) {
	ctx := context.Background()
	wall := time.Now().UTC().Truncate(time.Second).Add(500 * time.Millisecond)
	business := wall
	s := store(t, "timed", Options{SecurityNow: func() time.Time { return wall }, BusinessNow: func() time.Time { return business }, AllowSyntheticBusinessClock: true})
	req, err := s.CreateRequest(ctx, "alice", "new")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "timed", Roles: []string{"reviewer"}}
	schedule := GrantSchedule{StartsAt: wall.Add(10 * time.Second), ExpiresAt: wall.Add(20 * time.Second), ReviewDueAt: wall.Add(15 * time.Second)}
	_, err = s.TransitionRequest(ctx, p, req.Id, 1, "approve", ReviewDecision{Action: "approve", Schedule: &schedule})
	if err != nil {
		t.Fatal(err)
	}
	inspection, _ := s.Inspect(ctx, "alice")
	for _, tc := range []struct {
		delta time.Duration
		allow bool
	}{{10*time.Second - time.Microsecond, false}, {10 * time.Second, true}, {10*time.Second + time.Microsecond, true}, {20*time.Second - time.Microsecond, true}, {20 * time.Second, false}, {20*time.Second + time.Microsecond, false}} {
		business = wall.Add(tc.delta)
		status, e := s.Authorize(ctx, "alice", "launch", federation.Assurance{})
		if e != nil || (status.Effect == "allow") != tc.allow {
			t.Fatalf("boundary %v: %+v %v", tc.delta, status, e)
		}
		if tc.allow && status.ValidUntil.After(wall.Add(schedule.ExpiresAt.Sub(business))) {
			t.Fatal("validity exceeds business boundary")
		}
	}
	_, err = s.ReviewGrant(ctx, p, inspection.AccountID, inspection.Grant.Version, "resume", GrantDecision{Action: "resume"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("terminal resumed: %v", err)
	}
	if _, err = s.CreateRequest(ctx, "alice", "new-after-expiry"); err != nil {
		t.Fatal(err)
	}
}
func TestGrantScheduleValidation(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	good := GrantSchedule{StartsAt: now, ExpiresAt: now.Add(time.Hour), ReviewDueAt: now.Add(time.Minute)}
	if !good.Valid() {
		t.Fatal("valid UTC schedule rejected")
	}
	for _, bad := range []GrantSchedule{{}, {StartsAt: now, ExpiresAt: now}, {StartsAt: now, ExpiresAt: now.Add(-time.Second)}, {StartsAt: now.Add(time.Nanosecond), ExpiresAt: good.ExpiresAt}, {StartsAt: now.In(time.FixedZone("offset", 3600)), ExpiresAt: good.ExpiresAt}, {StartsAt: now, ExpiresAt: good.ExpiresAt, ReviewDueAt: good.ExpiresAt}} {
		if bad.Valid() {
			t.Fatalf("invalid accepted: %+v", bad)
		}
	}
}

func TestReviewGrantDecisionsRestartAndSecurityIsolation(t *testing.T) {
	ctx := context.Background()
	wall := time.Now().UTC().Truncate(time.Microsecond)
	business := wall
	opts := Options{SecurityNow: func() time.Time { return wall }, BusinessNow: func() time.Time { return business }, AllowSyntheticBusinessClock: true, MaxAuthAge: time.Minute, AllowSyntheticEvidence: true}
	dsn, _ := database(t)
	s, err := NewStoreWithOptions(ctx, dsn, "timed", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	if err = s.Enroll(ctx, "alice", "active"); err != nil {
		t.Fatal(err)
	}
	i, _ := s.Inspect(ctx, "alice")
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "timed", Roles: []string{"reviewer"}}
	business = wall.Add(12 * time.Hour)
	page, err := s.ListReviewGrants(ctx, p, "", 25)
	if err != nil || len(page) != 1 || page[0].ReviewState != "due" {
		t.Fatalf("due %+v %v", page, err)
	}
	first, err := s.ReviewGrant(ctx, p, i.AccountID, i.Grant.Version, "keep", GrantDecision{Action: "keep"})
	if err != nil || !first.ExpiresAt.Equal(*i.Grant.ExpiresAt) {
		t.Fatalf("keep %+v %v", first, err)
	}
	repeat, err := s.ReviewGrant(ctx, p, i.AccountID, i.Grant.Version, "keep", GrantDecision{Action: "keep"})
	if err != nil || repeat.Version != first.Version {
		t.Fatal("retry", repeat, err)
	}
	if _, err = s.ReviewGrant(ctx, p, i.AccountID, first.Version, "keep", GrantDecision{Action: "revoke"}); !errors.Is(err, ErrConflict) {
		t.Fatal("key rebinding", err)
	}
	suspended, err := s.ReviewGrant(ctx, p, i.AccountID, first.Version, "suspend", GrantDecision{Action: "suspend"})
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ReviewGrant(ctx, p, i.AccountID, suspended.Version, "resume", GrantDecision{Action: "resume"})
	if err != nil || !resumed.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatal("resume extension", err)
	}
	oldAuth := wall.Add(-2 * time.Minute)
	proof := federation.Assurance{AuthTime: &oldAuth, VerifiedAt: &oldAuth, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1"}
	status, err := s.Authorize(ctx, "alice", "launch", proof)
	if err != nil || status.Effect != "assurance_required" || !status.CheckedAt.Equal(wall) {
		t.Fatalf("security time altered %+v %v", status, err)
	}
	s.Close()
	s, err = NewStoreWithOptions(ctx, dsn, "timed", opts)
	if err != nil {
		t.Fatal(err)
	}
	page, err = s.ListReviewGrants(ctx, p, "", 25)
	if err != nil || page[0].ReviewState != "keep" || page[0].Version != resumed.Version {
		t.Fatalf("restart %+v %v", page, err)
	}
	revoked, err := s.ReviewGrant(ctx, p, i.AccountID, resumed.Version, "revoke", GrantDecision{Action: "revoke"})
	if err != nil {
		t.Fatal(err)
	}
	business = wall // rollback cannot restore persisted terminal state.
	if _, err = s.ReviewGrant(ctx, p, i.AccountID, revoked.Version, "resume-terminal", GrantDecision{Action: "resume"}); !errors.Is(err, ErrConflict) {
		t.Fatal("revived", err)
	}
	if err = s.SetGrant(ctx, "operator", "alice", "active"); !errors.Is(err, ErrConflict) {
		t.Fatal("legacy bypass", err)
	}
}
func TestTerminalGrantCannotResume(t *testing.T) {
	ctx := context.Background()
	s := store(t, "timed", Options{})
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	for _, state := range []string{"revoked", "expired", "denied", "unconnected"} {
		if err := s.Enroll(ctx, state, state); err != nil {
			t.Fatal(err)
		}
		i, _ := s.Inspect(ctx, state)
		if _, e := s.ReviewGrant(ctx, p, i.AccountID, i.Grant.Version, state, GrantDecision{Action: "resume"}); !errors.Is(e, ErrConflict) {
			t.Fatalf("%s revived %v", state, e)
		}
	}
}
func TestReviewGrantScopeAndRace(t *testing.T) {
	ctx := context.Background()
	s := store(t, "timed", Options{})
	if err := s.Enroll(ctx, "alice", "active"); err != nil {
		t.Fatal(err)
	}
	i, _ := s.Inspect(ctx, "alice")
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	for _, bad := range []ReviewerPrincipal{{ID: "v", AgencyID: "timed", Roles: []string{"viewer"}}, {ID: "r", AgencyID: "other", Roles: p.Roles}, {ID: "r", AgencyID: "timed", Roles: p.Roles, ApplicantAccountID: i.AccountID}} {
		if _, err := s.ReviewGrant(ctx, bad, i.AccountID, 1, "bad", GrantDecision{Action: "revoke"}); err == nil {
			t.Fatal("scope accepted")
		}
	}
	outcomes := make(chan error, 2)
	for _, action := range []string{"suspend", "revoke"} {
		go func(a string) {
			_, err := s.ReviewGrant(ctx, p, i.AccountID, 1, a, GrantDecision{Action: a})
			outcomes <- err
		}(action)
	}
	wins := 0
	for range 2 {
		err := <-outcomes
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatal("multiple race winners", wins)
	}
}

func TestLegacyGrantMigrationPreservesFixedExpiryAndReruns(t *testing.T) {
	ctx := context.Background()
	dsn, _ := database(t)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err = conn.Exec(ctx, schema+reviewerMigration+workflowMigration+`CREATE TABLE agency_schema_version(version integer NOT NULL);INSERT INTO agency_schema_version VALUES(2);INSERT INTO agency_metadata VALUES(true,'timed')`); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, state := range []string{"active", "suspended", "revoked", "expired", "denied", "unconnected"} {
		for _, fixed := range []bool{false, true} {
			id := fmt.Sprintf("%s-%t", state, fixed)
			var expiry *time.Time
			if fixed {
				v := base.Add(-time.Hour)
				expiry = &v
			}
			if _, err = conn.Exec(ctx, `INSERT INTO accounts(id) VALUES($1);`, id); err != nil {
				t.Fatal(err)
			}
			if _, err = conn.Exec(ctx, `INSERT INTO subject_aliases(subject,account_id) VALUES($1,$1)`, id); err != nil {
				t.Fatal(err)
			}
			if _, err = conn.Exec(ctx, `INSERT INTO grants(account_id,state,expires_at,updated_at) VALUES($1,$2,$3,$4)`, id, state, expiry, base); err != nil {
				t.Fatal(err)
			}
		}
	}
	s, err := NewStore(ctx, dsn, "timed")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"active", "suspended", "revoked", "expired", "denied", "unconnected"} {
		for _, fixed := range []bool{false, true} {
			id := fmt.Sprintf("%s-%t", state, fixed)
			i, err := s.Inspect(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if i.Grant.State != state {
				t.Fatal("migration changed state", state)
			}
			if fixed {
				if !i.Grant.ExpiresAt.Equal(base.Add(-time.Hour)) || !i.Grant.StartsAt.Equal(base.Add(-time.Hour-time.Microsecond)) {
					t.Fatalf("fixed deadline changed: %+v", i.Grant)
				}
			} else if state == "active" || state == "suspended" {
				if !i.Grant.ExpiresAt.Equal(base.Add(24 * time.Hour)) {
					t.Fatal("renewed legacy expiry")
				}
			} else if i.Grant.ExpiresAt != nil {
				t.Fatal("terminal/unconnected fabricated schedule")
			}
		}
	}
	status, err := s.Authorize(ctx, "active-false", "launch", federation.Assurance{})
	if err != nil || status.State != "expired" || status.Effect != "deny" {
		t.Fatalf("old legacy grant renewed %+v %v", status, err)
	}
}
func TestExpiryReviewRevocationRaceAndReplayCannotRenew(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	var clock atomic.Int64
	clock.Store(now.UnixMicro())
	s := store(t, "timed", Options{BusinessNow: func() time.Time { return time.UnixMicro(clock.Load()).UTC() }, AllowSyntheticBusinessClock: true})
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	req, _ := s.CreateRequest(ctx, "alice", "new")
	schedule := GrantSchedule{StartsAt: now, ExpiresAt: now.Add(time.Hour), ReviewDueAt: now.Add(time.Minute)}
	decision := ReviewDecision{Action: "approve", Schedule: &schedule}
	if _, err := s.TransitionRequest(ctx, p, req.Id, 1, "approval", decision); err != nil {
		t.Fatal(err)
	}
	i, _ := s.Inspect(ctx, "alice")
	clock.Store(schedule.ExpiresAt.UnixMicro())
	errorsOut := make(chan error, 3)
	go func() { _, err := s.Authorize(ctx, "alice", "launch", federation.Assurance{}); errorsOut <- err }()
	for _, action := range []string{"keep", "revoke"} {
		go func(action string) {
			_, err := s.ReviewGrant(ctx, p, i.AccountID, i.Grant.Version, action, GrantDecision{Action: action})
			errorsOut <- err
		}(action)
	}
	for range 3 {
		if err := <-errorsOut; err != nil && !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	if _, err := s.TransitionRequest(ctx, p, req.Id, 1, "approval", decision); err != nil {
		t.Fatal("exact old approval retry", err)
	}
	i, _ = s.Inspect(ctx, "alice")
	if i.Grant.State != "expired" || i.Grant.Version != 3 || !i.Grant.ExpiresAt.Equal(schedule.ExpiresAt) {
		t.Fatalf("expiry lost or replay renewed %+v", i.Grant)
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit WHERE operation='expire_grant'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate expiry audit", count, err)
	}
	req2, err := s.CreateRequest(ctx, "alice", "fresh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.TransitionRequest(ctx, p, req2.Id, 1, "fresh-approval", ReviewDecision{Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	i, _ = s.Inspect(ctx, "alice")
	if i.Grant.State != "active" || !i.Grant.ExpiresAt.After(schedule.ExpiresAt) {
		t.Fatal("fresh approval failed")
	}
}
func TestGrantValidationFailures(t *testing.T) {
	ctx := context.Background()
	s := store(t, "timed", Options{})
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	if _, err := NewStoreWithOptions(ctx, "", "timed", Options{BusinessNow: time.Now}); err != ErrConflict {
		t.Fatal("unlabelled synthetic clock")
	}
	for _, limit := range []int{0, 101} {
		if _, err := s.ListReviewGrants(ctx, p, "", limit); err != ErrConflict {
			t.Fatal("unbounded queue")
		}
	}
	if _, err := s.ListReviewGrants(ctx, ReviewerPrincipal{AgencyID: "other"}, "", 25); err != ErrNotFound {
		t.Fatal("cross agency")
	}
	if _, err := s.ListReviewGrants(ctx, ReviewerPrincipal{AgencyID: "timed"}, "", 25); err != ErrDenied {
		t.Fatal("no role")
	}
	if _, err := s.ReviewGrant(ctx, p, "missing", 0, "", GrantDecision{}); err != ErrConflict {
		t.Fatal("invalid preconditions")
	}
	if _, err := s.ReviewGrant(ctx, p, "missing", 1, "key", GrantDecision{}); err != ErrNotFound {
		t.Fatal("missing grant")
	}
	req, _ := s.CreateRequest(ctx, "alice", "new")
	bad := GrantSchedule{}
	if _, err := s.TransitionRequest(ctx, p, req.Id, 1, "bad", ReviewDecision{Action: "approve", Schedule: &bad}); err != ErrConflict {
		t.Fatal("invalid schedule")
	}
}

func TestGrantScheduleWireRejectsAmbiguousInstants(t *testing.T) {
	for _, body := range []string{`{"starts_at":"2026-10-31T00:00:00-00:00","expires_at":"2026-11-01T00:00:00Z"}`, `{"starts_at":"2026-10-31T00:00:00.0000001Z","expires_at":"2026-11-01T00:00:00Z"}`, `{"starts_at":"2026-10-31T00:00:00Z","expires_at":"2026-11-01T00:00:00Z","extra":true}`} {
		var schedule GrantSchedule
		if err := json.Unmarshal([]byte(body), &schedule); err == nil {
			t.Fatal("ambiguous schedule accepted", body)
		}
	}
}

func TestLegacyPendingApprovalCannotExtendLiveGrant(t *testing.T) {
	ctx := context.Background()
	s := store(t, "timed", Options{})
	req, _ := s.CreateRequest(ctx, "alice", "req")
	i, _ := s.Inspect(ctx, "alice")
	now := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := s.pool.Exec(ctx, `UPDATE grants SET state='active',starts_at=$2,expires_at=$3 WHERE account_id=$1`, i.AccountID, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	if _, err := s.TransitionRequest(ctx, p, req.Id, 1, "legacy-approval", ReviewDecision{Action: "approve"}); err != ErrConflict {
		t.Fatal("extended an existing live grant", err)
	}
}
func TestGrantScheduleWireRoundTrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, due := range []time.Time{{}, now.Add(time.Minute)} {
		g := GrantSchedule{StartsAt: now, ExpiresAt: now.Add(time.Hour), ReviewDueAt: due}
		b, _ := json.Marshal(g)
		var result GrantSchedule
		if err := json.Unmarshal(b, &result); err != nil || !result.Valid() {
			t.Fatal("roundtrip", string(b), err)
		}
	}
}

func TestTimedGrantBoundaryProperties(t *testing.T) {
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second)
	business := base
	s := store(t, "timed", Options{BusinessNow: func() time.Time { return business }, AllowSyntheticBusinessClock: true})
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	for n := 1; n <= 24; n++ {
		subject := fmt.Sprintf("property-%d", n)
		req, err := s.CreateRequest(ctx, subject, "new")
		if err != nil {
			t.Fatal(err)
		}
		start := base.Add(time.Duration(n*7919) * time.Microsecond)
		expiry := start.Add(time.Duration(n*13+1) * time.Microsecond)
		schedule := GrantSchedule{StartsAt: start, ExpiresAt: expiry}
		business = base
		if _, err = s.TransitionRequest(ctx, p, req.Id, 1, subject, ReviewDecision{Action: "approve", Schedule: &schedule}); err != nil {
			t.Fatal(err)
		}
		for _, at := range []time.Time{start.Add(-time.Microsecond), start, start.Add(time.Microsecond), expiry.Add(-time.Microsecond), expiry, expiry.Add(time.Microsecond)} {
			business = at
			status, err := s.Authorize(ctx, subject, "view_resource", federation.Assurance{})
			want := !at.Before(start) && at.Before(expiry)
			if err != nil || (status.Effect == "allow") != want {
				t.Fatalf("interval %d at %v: %+v %v", n, at, status, err)
			}
		}
	}
}
func TestGrantReviewAuditFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	s := store(t, "timed", Options{})
	if err := s.Enroll(ctx, "alice", "active"); err != nil {
		t.Fatal(err)
	}
	i, _ := s.Inspect(ctx, "alice")
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	if _, err := s.pool.Exec(ctx, `ALTER TABLE audit ADD CONSTRAINT reject_review CHECK(operation <> 'grant_revoke')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewGrant(ctx, p, i.AccountID, i.Grant.Version, "revoke", GrantDecision{Action: "revoke"}); err != ErrUnavailable {
		t.Fatal("audit failure ignored", err)
	}
	after, _ := s.Inspect(ctx, "alice")
	if after.Grant.State != "active" || after.Grant.Version != i.Grant.Version {
		t.Fatal("unaudited mutation committed")
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM grant_idempotency`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial retry record", count, err)
	}
}

func TestGrantViewsUseUTC(t *testing.T) {
	ctx := context.Background()
	s := store(t, "timed", Options{})
	if err := s.Enroll(ctx, "alice", "active"); err != nil {
		t.Fatal(err)
	}
	i, _ := s.Inspect(ctx, "alice")
	if _, offset := i.Grant.StartsAt.Zone(); offset != 0 {
		t.Fatal("inspection does not display UTC")
	}
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	page, err := s.ListReviewGrants(ctx, p, "", 25)
	if err != nil {
		t.Fatal(err)
	}
	if _, offset := page[0].StartsAt.Zone(); offset != 0 {
		t.Fatal("review view does not display UTC")
	}
}

func TestNewApprovalGetsDistinctDueReviewEvenWithSameDeadline(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	s := store(t, "timed", Options{})
	p := ReviewerPrincipal{ID: "r", AgencyID: "timed", Roles: []string{"reviewer"}}
	schedule := GrantSchedule{StartsAt: now.Add(-time.Minute), ReviewDueAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Hour)}
	req, _ := s.CreateRequest(ctx, "alice", "first")
	if _, err := s.TransitionRequest(ctx, p, req.Id, 1, "first", ReviewDecision{Action: "approve", Schedule: &schedule}); err != nil {
		t.Fatal(err)
	}
	page, _ := s.ListReviewGrants(ctx, p, "", 25)
	first := page[0]
	if _, err := s.ReviewGrant(ctx, p, first.AccountID, first.Version, "revoke", GrantDecision{Action: "revoke"}); err != nil {
		t.Fatal(err)
	}
	req, _ = s.CreateRequest(ctx, "alice", "second")
	if _, err := s.TransitionRequest(ctx, p, req.Id, 1, "second", ReviewDecision{Action: "approve", Schedule: &schedule}); err != nil {
		t.Fatal(err)
	}
	page, _ = s.ListReviewGrants(ctx, p, "", 25)
	if page[0].ReviewState != "due" || page[0].ReviewID == first.ReviewID {
		t.Fatal("new approval reused old terminal review", page)
	}
	if _, err := s.ReviewGrant(ctx, p, first.AccountID, first.Version, "old-cycle-keep", GrantDecision{Action: "keep"}); err != ErrConflict {
		t.Fatal("stale cycle mutated new grant", err)
	}
	if _, err := s.ReviewGrant(ctx, p, first.AccountID, first.Version, "revoke", GrantDecision{Action: "revoke"}); err != nil {
		t.Fatal("exact prior cycle replay", err)
	}
	current, _ := s.ListReviewGrants(ctx, p, "", 25)
	if current[0].State != "active" || current[0].ReviewID != page[0].ReviewID {
		t.Fatal("prior replay changed new grant", current)
	}

}

func TestLegacyRequestDenialPreservesExistingGrant(t *testing.T) {
	for _, state := range []string{"active", "suspended", "revoked", "expired", "denied"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			s := store(t, "timed", Options{})
			req, err := s.CreateRequest(ctx, "alice", "legacy-request")
			if err != nil {
				t.Fatal(err)
			}
			before, err := s.Inspect(ctx, "alice")
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Truncate(time.Microsecond)
			if _, err = s.pool.Exec(ctx, `UPDATE grants SET state=$2,starts_at=$3,expires_at=$4,review_due_at=$5,version=7,approval_version=3 WHERE account_id=$1`, before.AccountID, state, now.Add(-time.Hour), now.Add(time.Hour), now.Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
			read := func() ReviewedGrant {
				t.Helper()
				var g ReviewedGrant
				err := s.transaction(ctx, func(tx pgx.Tx) error { var e error; g, e = readGrant(ctx, tx, before.AccountID); return e })
				if err != nil {
					t.Fatal(err)
				}
				return g
			}
			original := read()
			p := ReviewerPrincipal{ID: "reviewer", AgencyID: "timed", Roles: []string{"reviewer"}}
			first, err := s.TransitionRequest(ctx, p, req.Id, 1, "deny-legacy", ReviewDecision{Action: "deny"})
			if err != nil || first.State != "denied" || first.Version != 2 {
				t.Fatalf("request decision: %+v %v", first, err)
			}
			repeat, err := s.TransitionRequest(ctx, p, req.Id, 1, "deny-legacy", ReviewDecision{Action: "deny"})
			if err != nil || repeat != first {
				t.Fatalf("exact request retry: %+v %v", repeat, err)
			}
			actual := read()
			if actual.State != original.State || actual.Version != original.Version || actual.ApprovalVersion != original.ApprovalVersion || !actual.StartsAt.Equal(original.StartsAt) || !actual.ExpiresAt.Equal(original.ExpiresAt) || !actual.ReviewDueAt.Equal(original.ReviewDueAt) {
				t.Fatalf("denial changed existing grant: before=%+v after=%+v", original, actual)
			}
			var grantAudits, requestAudits, keys int
			if err = s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM audit WHERE account_id=$1 AND operation='grant_deny'),(SELECT count(*) FROM audit WHERE account_id=$1 AND operation='review_deny' AND prior_state='pending' AND next_state='denied'),(SELECT count(*) FROM workflow_idempotency WHERE actor='reviewer:reviewer' AND operation='review' AND key='deny-legacy')`, before.AccountID).Scan(&grantAudits, &requestAudits, &keys); err != nil || grantAudits != 0 || requestAudits != 1 || keys != 1 {
				t.Fatalf("audit/retry state: grants=%d requests=%d keys=%d %v", grantAudits, requestAudits, keys, err)
			}
		})
	}
}

func TestConcurrentGrantKeyConflictReturnsCommittedState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := store(t, "timed", Options{})
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "timed", Roles: []string{"reviewer"}}
	accounts := map[string]string{}
	for _, subject := range []string{"alice", "bob"} {
		if err := s.Enroll(ctx, subject, "active"); err != nil {
			t.Fatal(err)
		}
		i, err := s.Inspect(ctx, subject)
		if err != nil {
			t.Fatal(err)
		}
		accounts[subject] = i.AccountID
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION delay_grant_key() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(881177); RETURN NEW; END $$; CREATE TRIGGER delay_grant_key BEFORE INSERT ON grant_idempotency FOR EACH ROW EXECUTE FUNCTION delay_grant_key();`); err != nil {
		t.Fatal(err)
	}
	gate, err := s.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Release()
	if _, err = gate.Exec(ctx, `SELECT pg_advisory_lock(881177)`); err != nil {
		t.Fatal(err)
	}
	defer gate.Exec(context.Background(), `SELECT pg_advisory_unlock(881177)`)
	type result struct {
		subject string
		grant   ReviewedGrant
		err     error
	}
	results := make(chan result, 2)
	for subject, account := range accounts {
		go func(subject, account string) {
			g, e := s.ReviewGrant(ctx, p, account, 1, "same-actor-key", GrantDecision{Action: "suspend"})
			results <- result{subject, g, e}
		}(subject, account)
	}
	// Before the fix both writers block at the insertion trigger. With key
	// serialization, one blocks there and one at the key lock before account work.
	ready := false
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		var blocked int
		if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND NOT granted AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked == 2 {
			ready = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err = gate.Exec(ctx, `SELECT pg_advisory_unlock(881177)`); err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Fatal("both concurrent decisions did not reach controlled lock waits")
	}
	wins, conflicts := 0, 0
	for range 2 {
		r := <-results
		committed, e := s.Inspect(ctx, r.subject)
		if e != nil {
			t.Fatal(e)
		}
		if r.err == nil {
			wins++
			if committed.Grant.State != "suspended" || committed.Grant.Version != 2 {
				t.Fatal("winner not committed")
			}
		} else if errors.Is(r.err, ErrConflict) {
			conflicts++
			if committed.Grant.State != "active" || committed.Grant.Version != 1 {
				t.Fatal("loser mutated its grant")
			}
			if r.grant.State != committed.Grant.State || r.grant.Version != committed.Grant.Version {
				t.Errorf("conflict returned rolled-back state: returned=%s v%d committed=%s v%d", r.grant.State, r.grant.Version, committed.Grant.State, committed.Grant.Version)
			}
		} else {
			t.Fatal(r.err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("wins=%d conflicts=%d", wins, conflicts)
	}
	var audits, keys int
	if err = s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM audit WHERE operation='grant_suspend'),(SELECT count(*) FROM grant_idempotency)`).Scan(&audits, &keys); err != nil || audits != 1 || keys != 1 {
		t.Fatalf("partial loser records: audit=%d keys=%d %v", audits, keys, err)
	}
}

func TestGrantKeyLockHonorsCallerDeadline(t *testing.T) {
	ctx := context.Background()
	s := store(t, "timed", Options{})
	if err := s.Enroll(ctx, "alice", "active"); err != nil {
		t.Fatal(err)
	}
	i, err := s.Inspect(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "timed", Roles: []string{"reviewer"}}
	key := "blocked-key"
	fingerprint := workflowFingerprint(p.ID, key)
	gate, err := s.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Release()
	if _, err = gate.Exec(ctx, `SELECT pg_advisory_lock(1790634827,hashtext($1))`, fingerprint); err != nil {
		t.Fatal(err)
	}
	defer gate.Exec(ctx, `SELECT pg_advisory_unlock(1790634827,hashtext($1))`, fingerprint)
	bounded, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	result, err := s.ReviewGrant(bounded, p, i.AccountID, i.Grant.Version, key, GrantDecision{Action: "suspend"})
	if err != ErrUnavailable || result.AccountID != "" || time.Since(started) > time.Second {
		t.Fatalf("key wait ignored caller deadline: %+v %v", result, err)
	}
	after, err := s.Inspect(ctx, "alice")
	if err != nil || after.Grant.State != "active" || after.Grant.Version != i.Grant.Version {
		t.Fatal("cancelled wait mutated grant", after.Grant, err)
	}
}
