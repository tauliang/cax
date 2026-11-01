package agency

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
	"strings"
	"testing"
	"time"
)

// Removing the transaction trigger must make a committed request lack its event.
func TestOutboxRequestTransaction(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{AgencyID: "agency-a"})
	if err := s.Enroll(ctx, "private-subject-canary", "unconnected"); err != nil {
		t.Fatal(err)
	}
	var account string
	if err := s.pool.QueryRow(ctx, `SELECT account_id FROM subject_aliases WHERE subject='private-subject-canary'`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO subscriptions(handle,account_id,service_id,session_id,consent_id,generation,expires_at) VALUES('opaque-service-handle-abcdefghijklmnopqrstuvwxyz',$1,'demo-a','private-session','private-consent',1,clock_timestamp()+interval '10 minutes')`, account); err != nil {
		t.Fatalf("subscription persistence unavailable: %v", err)
	}
	if _, err := s.CreateRequest(ctx, "private-subject-canary", "key"); err != nil {
		tx, _ := s.pool.Begin(ctx)
		_, raw := tx.Exec(ctx, `INSERT INTO requests(id,account_id,service_id,state,policy_version,decision_ref) VALUES('diagnostic',$1,'demo-a','pending','v1','ref')`, account)
		tx.Rollback(ctx)
		t.Fatalf("request error=%v raw=%v", err, raw)
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("business commit needs exactly one event: %d %v", n, err)
	}
}

func TestOutboxRollbackRetryAndNewRequestStream(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	s := store(t, "demo-a", Options{AgencyID: "agency-a", SecurityNow: func() time.Time { return now }})
	sub := federation.Subscription{Handle: strings.Repeat("h", 43), Generation: 1, ExpiresAt: now.Add(10 * time.Minute)}
	lease := trust.SubscriptionLease{ConsentID: "consent-private-canary", Generation: 1, ExpiresAt: sub.ExpiresAt}
	if err := s.Subscribe(ctx, "subject-private-canary", "session-private-canary", lease, sub); err != nil {
		t.Fatal(err)
	}
	req, err := s.CreateRequest(ctx, "subject-private-canary", "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateRequest(ctx, "subject-private-canary", "first"); err != nil {
		t.Fatal(err)
	}
	events, err := s.PendingEvents(ctx, 100)
	if err != nil || len(events) != 1 {
		t.Fatalf("duplicate event: %+v %v", events, err)
	}
	if _, err = s.CancelRequest(ctx, "subject-private-canary", req.Id); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateRequest(ctx, "subject-private-canary", "second"); err != nil {
		t.Fatal(err)
	}
	events, err = s.PendingEvents(ctx, 100)
	if err != nil || len(events) != 3 {
		t.Fatalf("stream: %+v %v", events, err)
	}
	versions := map[int64]bool{}
	for _, event := range events {
		versions[event.AggregateVersion] = true
		b, _ := json.Marshal(event)
		for _, secret := range []string{"subject-private-canary", "session-private-canary", "consent-private-canary", "account_id", "request_id", "evidence"} {
			if strings.Contains(string(b), secret) {
				t.Fatal("identity in event")
			}
		}
	}
	if !versions[1] || !versions[2] || !versions[3] {
		t.Fatalf("request rows reset stream: %+v", versions)
	}
	var auditBefore int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM audit`).Scan(&auditBefore)
	err = s.transaction(ctx, func(tx pgx.Tx) error {
		var account string
		tx.QueryRow(ctx, `SELECT account_id FROM subscriptions WHERE handle=$1`, sub.Handle).Scan(&account)
		if _, e := tx.Exec(ctx, `UPDATE requests SET state='cancelled',version=version+1 WHERE account_id=$1 AND state='pending'`, account); e != nil {
			return e
		}
		if e := s.audit(ctx, tx, account, "test", "rollback", "pending", "cancelled", "ref"); e != nil {
			return e
		}
		return ErrConflict
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	var n, auditAfter int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox`).Scan(&n)
	s.pool.QueryRow(ctx, `SELECT count(*) FROM audit`).Scan(&auditAfter)
	if n != 3 || auditAfter != auditBefore {
		t.Fatalf("rollback leaked event/audit: %d %d/%d", n, auditBefore, auditAfter)
	}
	if err = s.Unsubscribe(ctx, sub.Handle, 1); err != nil {
		t.Fatal(err)
	}
	if err = s.Subscribe(ctx, "subject-private-canary", "session-private-canary", lease, sub); !errors.Is(err, ErrConflict) {
		t.Fatalf("late subscribe restored: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if err = s.CleanupEvents(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM subscriptions`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("cleanup %d %v", n, err)
	}
}

func TestOutboxConcurrentCapacityRejectsWholeMutation(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	s := store(t, "demo-a", Options{AgencyID: "agency-a", SecurityNow: func() time.Time { return now }})
	for _, owner := range []string{"one", "two"} {
		sub := federation.Subscription{Handle: owner + strings.Repeat("h", 40), Generation: 1, ExpiresAt: now.Add(10 * time.Minute)}
		if err := s.Subscribe(ctx, owner, owner, trust.SubscriptionLease{ConsentID: owner, Generation: 1, ExpiresAt: sub.ExpiresAt}, sub); err != nil {
			t.Fatal(err)
		}
	}
	// Valid schema rows occupy 9,999 slots; concurrent mutations compete for one.
	_, err := s.pool.Exec(ctx, `INSERT INTO event_outbox(id,subscription_handle,event_type,aggregate_version,payload,occurred_at,expires_at) SELECT 'seed-'||i,'one'||repeat('h',40),'request-changed',i,'{}',$1,$2 FROM generate_series(1,9999) i`, now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// Seed stream beyond fixture rows, preventing uniqueness collisions.
	_, err = s.pool.Exec(ctx, `INSERT INTO event_streams SELECT account_id,'demo-a','request-changed',10000 FROM subscriptions`)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for _, owner := range []string{"one", "two"} {
		go func(owner string) { _, e := s.CreateRequest(ctx, owner, "key"); results <- e }(owner)
	}
	wins, full := 0, 0
	for range 2 {
		e := <-results
		if e == nil {
			wins++
		} else if errors.Is(e, ErrUnavailable) {
			full++
		} else {
			t.Fatal(e)
		}
	}
	if wins != 1 || full != 1 {
		t.Fatalf("admission winners=%d full=%d", wins, full)
	}
	var events, requests, audits int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox`).Scan(&events)
	s.pool.QueryRow(ctx, `SELECT count(*) FROM requests`).Scan(&requests)
	s.pool.QueryRow(ctx, `SELECT count(*) FROM audit`).Scan(&audits)
	if events != 10000 || requests != 1 || audits != 1 {
		t.Fatalf("partial overflow: events=%d requests=%d audits=%d", events, requests, audits)
	}
}

func TestSubscriptionBoundsIndependentHandlesAndDeadRetention(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	s := store(t, "demo-a", Options{AgencyID: "agency-a", SecurityNow: func() time.Time { return now }})
	good := federation.Subscription{Handle: strings.Repeat("h", 43), Generation: 1, ExpiresAt: now.Add(5 * time.Minute)}
	lease := trust.SubscriptionLease{ConsentID: "private", Generation: 1, ExpiresAt: good.ExpiresAt}
	for _, name := range []string{"overlong", "expired", "generation", "subject"} {
		t.Run(name, func(t *testing.T) {
			sub := good
			owner := "alice"
			if name == "overlong" {
				sub.ExpiresAt = sub.ExpiresAt.Add(time.Second)
			}
			if name == "expired" {
				sub.ExpiresAt = now
			}
			if name == "generation" {
				sub.Generation = 2
			}
			if name == "subject" {
				owner = ""
			}
			if err := s.Subscribe(ctx, owner, "sid", lease, sub); !errors.Is(err, ErrDenied) {
				t.Fatalf("invalid lease: %v", err)
			}
		})
	}
	if err := s.Subscribe(ctx, "alice", "sid", lease, good); err != nil {
		t.Fatal(err)
	}
	if err := s.Subscribe(ctx, "alice", "sid", lease, good); err != nil {
		t.Fatal("idempotent subscription", err)
	}
	other := good
	other.Handle = strings.Repeat("b", 43)
	if err := s.Subscribe(ctx, "alice", "sid2", lease, other); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(ctx, "alice", "create"); err != nil {
		t.Fatal(err)
	}
	events, err := s.PendingEvents(ctx, 100)
	if err != nil || len(events) != 2 {
		t.Fatalf("independent fanout %d %v", len(events), err)
	}
	if events[0].SubscriptionHandle == events[1].SubscriptionHandle || events[0].Id == events[1].Id {
		t.Fatal("shared handles/events")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE event_outbox SET state='dead',dead_at=$1,retain_until=$2`, now, now.Add(24*time.Hour+time.Second)); err == nil {
		t.Fatal("unbounded dead retention accepted")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE event_outbox SET state='dead',dead_at=$1,retain_until=$2`, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if err = s.CleanupEvents(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox`).Scan(&n)
	if n != 0 {
		t.Fatal("dead retention cleanup")
	}
}

func TestOutboxTimeTransitionsAreLazyAuditedAndExactlyOnce(t *testing.T) {
	ctx := context.Background()
	wall := time.Now().UTC().Truncate(time.Second)
	business := wall
	s := store(t, "demo-a", Options{AgencyID: "agency-a", SecurityNow: func() time.Time { return wall }, BusinessNow: func() time.Time { return business }, AllowSyntheticBusinessClock: true})
	sub := federation.Subscription{Handle: strings.Repeat("t", 43), Generation: 1, ExpiresAt: wall.Add(10 * time.Minute)}
	if err := s.Subscribe(ctx, "alice", "sid", trust.SubscriptionLease{ConsentID: "consent", Generation: 1, ExpiresAt: sub.ExpiresAt}, sub); err != nil {
		t.Fatal(err)
	}
	req, err := s.CreateRequest(ctx, "alice", "request")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{AgencyID: "agency-a", ID: "reviewer", Roles: []string{"reviewer"}}
	schedule := GrantSchedule{StartsAt: business.Add(time.Hour), ExpiresAt: business.Add(4 * time.Hour), ReviewDueAt: business.Add(2 * time.Hour)}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "approve", ReviewDecision{Action: "approve", Schedule: &schedule}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		offset time.Duration
		op     string
	}{{time.Hour, "activate_grant"}, {2 * time.Hour, "review_due"}, {4 * time.Hour, "expire_grant"}} {
		business = wall.Add(step.offset)
		for range 2 {
			if _, err = s.Status(ctx, "alice", federation.Assurance{}); err != nil {
				t.Fatal(err)
			}
		}
		var n int
		s.pool.QueryRow(ctx, `SELECT count(*) FROM audit WHERE operation=$1`, step.op).Scan(&n)
		if n != 1 {
			t.Fatalf("%s audit count %d", step.op, n)
		}
	}
	events, err := s.PendingEvents(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	grants := 0
	versions := map[int64]bool{}
	for _, e := range events {
		if e.Type == "grant-changed" {
			grants++
			versions[e.AggregateVersion] = true
		}
		if !e.OccurredAt.Equal(wall) || e.ExpiresAt.After(wall.Add(5*time.Minute)) {
			t.Fatal("business time changed event security validity")
		}
	}
	if grants != 4 || len(versions) != 4 {
		t.Fatalf("time transitions: %d %+v", grants, versions)
	}
}
func TestOutboxMigrationPreservesPopulatedAgencyAndReruns(t *testing.T) {
	ctx := context.Background()
	dsn, _ := database(t)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, schema+reviewerMigration+workflowMigration+grantsMigration+`CREATE TABLE agency_schema_version(version integer NOT NULL);INSERT INTO agency_schema_version VALUES(3);INSERT INTO agency_metadata VALUES(true,'demo-a');INSERT INTO accounts(id) VALUES('old');INSERT INTO subject_aliases(subject,account_id) VALUES('owner','old');INSERT INTO grants(account_id,state) VALUES('old','unconnected');INSERT INTO requests(id,account_id,service_id,state,policy_version,decision_ref) VALUES('existing','old','demo-a','pending','v1','ref');INSERT INTO audit(account_id,actor,operation,reason,prior_state,next_state,policy_version,decision_ref) VALUES('old','reviewer','existing','reason','none','pending','v1','ref')`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s, err := NewStore(ctx, dsn, "demo-a")
		if err != nil {
			t.Fatal(err)
		}
		var requests, audits, events, version int
		s.pool.QueryRow(ctx, `SELECT count(*) FROM requests`).Scan(&requests)
		s.pool.QueryRow(ctx, `SELECT count(*) FROM audit`).Scan(&audits)
		s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox`).Scan(&events)
		s.pool.QueryRow(ctx, `SELECT max(version) FROM agency_schema_version`).Scan(&version)
		s.Close()
		if requests != 1 || audits != 1 || events != 0 || version != 5 {
			t.Fatalf("migration lost/duplicated records: %d/%d/%d/v%d", requests, audits, events, version)
		}
	}
}

func TestOutboxFanoutCannotPartiallyFitAndAuditFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	s := store(t, "demo-a", Options{AgencyID: "agency-a", SecurityNow: func() time.Time { return now }})
	for _, handle := range []string{strings.Repeat("a", 43), strings.Repeat("b", 43)} {
		sub := federation.Subscription{Handle: handle, Generation: 1, ExpiresAt: now.Add(10 * time.Minute)}
		if err := s.Subscribe(ctx, "alice", "sid", trust.SubscriptionLease{ConsentID: "consent", Generation: 1, ExpiresAt: sub.ExpiresAt}, sub); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO event_outbox(id,subscription_handle,event_type,aggregate_version,payload,occurred_at,expires_at) SELECT 'seed-'||i,repeat('a',43),'request-changed',i,'{}',$1,$2 FROM generate_series(1,9999) i`, now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateRequest(ctx, "alice", "request"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("partial fanout accepted: %v", err)
	}
	var requests int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM requests`).Scan(&requests)
	if requests != 0 {
		t.Fatal("partial business mutation")
	}
	if _, err = s.pool.Exec(ctx, `DELETE FROM event_outbox;CREATE FUNCTION fail_event_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test audit unavailable'; END $$;CREATE TRIGGER fail_event_audit BEFORE INSERT ON audit FOR EACH ROW EXECUTE FUNCTION fail_event_audit()`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateRequest(ctx, "alice", "request"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("audit failure accepted %v", err)
	}
	for _, table := range []string{"requests", "audit", "event_outbox", "event_streams"} {
		var n int
		if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("rollback leaked %s=%d %v", table, n, err)
		}
	}
}
func TestDenyLegacyRequestDoesNotEmitUnchangedGrant(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	s := store(t, "demo-a", Options{AgencyID: "agency-a", SecurityNow: func() time.Time { return now }})
	req, err := s.CreateRequest(ctx, "alice", "request")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `UPDATE grants SET state='active',starts_at=$1,expires_at=$2,version=7`, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	sub := federation.Subscription{Handle: strings.Repeat("d", 43), Generation: 1, ExpiresAt: now.Add(5 * time.Minute)}
	if err = s.Subscribe(ctx, "alice", "sid", trust.SubscriptionLease{ConsentID: "c", Generation: 1, ExpiresAt: sub.ExpiresAt}, sub); err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "agency-a", Roles: []string{"reviewer"}}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "deny", ReviewDecision{Action: "deny"}); err != nil {
		t.Fatal(err)
	}
	events, err := s.PendingEvents(ctx, 10)
	if err != nil || len(events) != 1 || events[0].Type != "request-changed" {
		t.Fatalf("phantom grant invalidation: %+v %v", events, err)
	}
}

func TestDirectSQLLifecycleUsesPinnedAgencyIssuerNotCallerSettings(t *testing.T) {
	ctx := context.Background()
	s := store(t, "retirement", Options{AgencyID: "agency-a"})
	now := time.Now().UTC().Truncate(time.Second)
	sub := federation.Subscription{Handle: strings.Repeat("i", 43), Generation: 1, ExpiresAt: now.Add(10 * time.Minute)}
	if err := s.Subscribe(ctx, "private-owner", "sid", trust.SubscriptionLease{ConsentID: "consent", Generation: 1, ExpiresAt: sub.ExpiresAt}, sub); err != nil {
		t.Fatal(err)
	}
	req, err := s.CreateRequest(ctx, "private-owner", "request")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `DELETE FROM event_outbox`); err != nil {
		t.Fatal(err)
	}
	keys, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	for _, spoof := range []string{"", "agency-attacker"} {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if spoof != "" {
			if _, err = tx.Exec(ctx, `SELECT set_config('cax.agency_id',$1,true)`, spoof); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE requests SET version=version+1 WHERE id=$1`, req.Id); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.PendingEvents(ctx, 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("direct mutation events: %d %v", len(events), err)
	}
	for _, event := range events {
		token, err := trust.Sign(event, keys.Signing, "cax-lifecycle+jws")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = trust.VerifyLifecycle(token, &keys.Signing.PublicKey, "agency-a", "retirement", time.Now()); err != nil {
			t.Fatalf("direct SQL event rejected by pinned agency verifier: issuer=%q: %v", event.Issuer, err)
		}
	}
}

func TestIssuerMigrationPreservesSchemaFourAndPinsOnlyExplicitIdentity(t *testing.T) {
	ctx := context.Background()
	dsn, _ := database(t)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, schema+reviewerMigration+workflowMigration+grantsMigration+`CREATE TABLE agency_schema_version(version integer NOT NULL);INSERT INTO agency_schema_version VALUES(4);INSERT INTO agency_metadata VALUES(true,'retirement');INSERT INTO accounts(id) VALUES('old');INSERT INTO subject_aliases(subject,account_id) VALUES('owner','old');INSERT INTO grants(account_id,state) VALUES('old','unconnected');INSERT INTO requests(id,account_id,service_id,state,policy_version,decision_ref) VALUES('existing','old','retirement','pending','v1','ref');INSERT INTO audit(account_id,actor,operation,reason,prior_state,next_state,policy_version,decision_ref) VALUES('old','reviewer','existing','reason','none','pending','v1','ref');`+eventsMigration)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `INSERT INTO subscriptions(handle,account_id,service_id,session_id,consent_id,generation,expires_at) VALUES(repeat('m',43),'old','retirement','sid','consent',1,clock_timestamp()+interval '10 minutes');UPDATE requests SET version=version+1 WHERE id='existing'`)
	if err != nil {
		t.Fatal(err)
	}
	var oldPayload []byte
	var oldExpiry time.Time
	if err = conn.QueryRow(ctx, `SELECT payload,expires_at FROM event_outbox`).Scan(&oldPayload, &oldExpiry); err != nil {
		t.Fatal(err)
	}
	legacy, err := NewStore(ctx, dsn, "retirement")
	if err != nil {
		t.Fatal(err)
	}
	var unbound bool
	if err = conn.QueryRow(ctx, `SELECT agency_id IS NULL FROM agency_metadata`).Scan(&unbound); err != nil || !unbound || legacy.eventIssuer != "" {
		t.Fatal("legacy migration invented an event identity")
	}
	sub := federation.Subscription{Handle: strings.Repeat("z", 43), Generation: 1, ExpiresAt: time.Now().Add(time.Minute)}
	if err = legacy.Subscribe(ctx, "owner", "sid", trust.SubscriptionLease{ConsentID: "c", Generation: 1, ExpiresAt: sub.ExpiresAt}, sub); !errors.Is(err, ErrUnavailable) {
		t.Fatal("unbound subscription accepted", err)
	}
	if _, err = conn.Exec(ctx, `UPDATE requests SET version=version+1 WHERE id='existing'`); err == nil {
		t.Fatal("unbound direct SQL fanout accepted")
	}
	legacy.Close()
	for range 2 {
		bound, err := NewStoreWithOptions(ctx, dsn, "retirement", Options{AgencyID: "agency-a"})
		if err != nil {
			t.Fatal(err)
		}
		if bound.eventIssuer != "agency-a" {
			t.Fatal("explicit identity not pinned")
		}
		bound.Close()
	}
	if different, err := NewStoreWithOptions(ctx, dsn, "retirement", Options{AgencyID: "agency-b"}); !errors.Is(err, ErrConflict) {
		if different != nil {
			different.Close()
		}
		t.Fatal("agency identity rebound", err)
	}
	reopened, err := NewStore(ctx, dsn, "retirement")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.eventIssuer != "agency-a" {
		t.Fatal("omitted identity lost existing pin")
	}
	var payload []byte
	var expiry time.Time
	var version int
	if err = conn.QueryRow(ctx, `SELECT payload,expires_at FROM event_outbox`).Scan(&payload, &expiry); err != nil || string(payload) != string(oldPayload) || !expiry.Equal(oldExpiry) {
		t.Fatal("upgrade rewrote or extended old queued event")
	}
	if err = conn.QueryRow(ctx, `SELECT max(version) FROM agency_schema_version`).Scan(&version); err != nil || version != 5 {
		t.Fatal("migration version", version, err)
	}
	for _, table := range []string{"accounts", "requests", "audit", "subscriptions", "event_outbox"} {
		var n int
		if err = conn.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("migration changed %s: %d %v", table, n, err)
		}
	}
}
