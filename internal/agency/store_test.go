package agency

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
)

var testAdminDSN string

// Tests own one ephemeral cluster and a separate database/role per store.
func TestMain(m *testing.M) {
	testAdminDSN = os.Getenv("CAX_TEST_DATABASE_URL")
	if testAdminDSN != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "cax-agency-pg-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	data := filepath.Join(dir, "data")
	run := func(name string, args ...string) error {
		b, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w: %s", name, err, b)
		}
		return nil
	}
	if err = run("initdb", "-D", data, "--no-locale", "-E", "UTF8", "--auth=trust"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if err = run("pg_ctl", "-D", data, "-l", filepath.Join(dir, "postgres.log"), "-o", fmt.Sprintf("-h 127.0.0.1 -p %d -k %s -F", port, dir), "-w", "start"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	testAdminDSN = fmt.Sprintf("postgres://%s@127.0.0.1:%d/postgres?sslmode=disable", os.Getenv("USER"), port)
	code := m.Run()
	if err := run("pg_ctl", "-D", data, "-m", "immediate", "-w", "stop"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

func database(t *testing.T) (string, string) {
	t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	name := fmt.Sprintf("agency_%d", time.Now().UnixNano())
	role := name + "_role"
	if _, err = admin.Exec(ctx, "CREATE ROLE "+pgx.Identifier{role}.Sanitize()+" LOGIN"); err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" OWNER "+pgx.Identifier{role}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec(ctx, "REVOKE CONNECT ON DATABASE "+pgx.Identifier{name}.Sanitize()+" FROM PUBLIC"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		_, _ = admin.Exec(ctx, "DROP ROLE "+pgx.Identifier{role}.Sanitize())
	})
	u, err := url.Parse(testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	u.User = url.User(role)
	return u.String(), role
}

func store(t *testing.T, id string, opts Options) *Store {
	t.Helper()
	dsn, _ := database(t)
	s, err := NewStoreWithOptions(context.Background(), dsn, id, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// Omitting durable idempotency or ownership predicates breaks this test.
func TestRequestsAreDurableIdempotentAndOwned(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	unknown, err := s.Status(ctx, "alice", federation.Assurance{})
	if err != nil || unknown.State != contracts.ServiceStateUnconnected {
		t.Fatalf("unknown: %+v %v", unknown, err)
	}
	req, err := s.CreateRequestWithPayload(ctx, "alice", "key-1", []byte("purpose=request_access"))
	if err != nil {
		t.Fatal(err)
	}
	if req.State != "pending" || len(req.Id) < 16 || req.ServiceId != "demo-a" {
		t.Fatalf("unsafe request: %+v", req)
	}
	repeat, err := s.CreateRequestWithPayload(ctx, "alice", "key-1", []byte("purpose=request_access"))
	if err != nil || repeat.Id != req.Id {
		t.Fatalf("repeat %+v %v", repeat, err)
	}
	if _, err = s.CreateRequestWithPayload(ctx, "alice", "key-1", []byte("purpose=other")); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting payload: %v", err)
	}
	if _, err = s.GetRequest(ctx, "mallory", req.Id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read other account: %v", err)
	}
	if _, err = s.CancelRequest(ctx, "mallory", req.Id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel other account: %v", err)
	}
	other, err := s.CreateRequest(ctx, "bob", "key-1")
	if err != nil || other.Id == req.Id {
		t.Fatalf("subject key scope: %+v %v", other, err)
	}
	if _, err = s.CreateRequest(ctx, "alice", "another-key"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate pending: %v", err)
	}
	got, err := s.GetRequest(ctx, "alice", req.Id)
	if err != nil || got.Id != req.Id {
		t.Fatalf("get: %+v %v", got, err)
	}
	listed, err := s.ListRequests(ctx, "alice")
	if err != nil || len(listed) != 1 || listed[0].Id != req.Id {
		t.Fatalf("rediscover: %+v %v", listed, err)
	}
	status, err := s.Status(ctx, "alice", federation.Assurance{})
	if err != nil || status.State != "pending" || status.RequestRef == nil || *status.RequestRef != req.Id {
		t.Fatalf("status %+v %v", status, err)
	}
	cfg := s.pool.Config().ConnString()
	s.Close()
	reopened, err := NewStore(ctx, cfg, "demo-a")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err = reopened.GetRequest(ctx, "alice", req.Id)
	if err != nil || got.Id != req.Id {
		t.Fatalf("restart lost request: %+v %v", got, err)
	}
	cancelled, err := reopened.CancelRequestWithKey(ctx, "alice", req.Id, "cancel-1")
	if err != nil || cancelled.State != "cancelled" {
		t.Fatalf("cancel %+v %v", cancelled, err)
	}
	again, err := reopened.CancelRequestWithKey(ctx, "alice", req.Id, "cancel-1")
	if err != nil || again.State != "cancelled" {
		t.Fatalf("cancel retry %+v %v", again, err)
	}
	replacement, err := reopened.CreateRequest(ctx, "alice", "key-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.CancelRequestWithKey(ctx, "alice", replacement.Id, "cancel-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancel key conflicting ID: %v", err)
	}
}

// Grant decisions must read current durable state, even after an allow response.
func TestOperatorLifecycleAndNextDecision(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	if err := s.Enroll(ctx, "fixture", "active"); err != nil {
		t.Fatal(err)
	}
	if err := s.Enroll(ctx, "fixture", "active"); err != nil {
		t.Fatal(err)
	}
	if err := s.Enroll(ctx, "fixture", "denied"); !errors.Is(err, ErrConflict) {
		t.Fatalf("enrollment rewrote grant: %v", err)
	}
	req, err := s.CreateRequest(ctx, "alice", "k")
	if err != nil {
		t.Fatal(err)
	}
	if err = reviewForTest(ctx, s, "operator-a", req.Id, "approve"); err != nil {
		t.Fatal(err)
	}
	if err = reviewForTest(ctx, s, "operator-a", req.Id, "approve"); err != nil {
		t.Fatalf("repeat approve: %v", err)
	}
	if err = reviewForTest(ctx, s, "operator-a", req.Id, "deny"); !errors.Is(err, ErrConflict) {
		t.Fatalf("approved -> denied: %v", err)
	}
	status, err := s.Authorize(ctx, "alice", "launch", federation.Assurance{})
	if err != nil || status.Effect != "allow" {
		t.Fatalf("approved: %+v %v", status, err)
	}
	if len(status.AllowedActions) == 0 || status.PolicyVersion == "" || len(status.DecisionRef) < 16 || !status.ValidUntil.After(status.CheckedAt) {
		t.Fatalf("invalid status: %+v", status)
	}
	for _, state := range []string{"suspended", "active", "revoked"} {
		if err = setGrantForTest(ctx, s, "operator-a", "alice", state); err != nil {
			t.Fatal(err)
		}
		status, err = s.Authorize(ctx, "alice", "view_resource", federation.Assurance{})
		if err != nil {
			t.Fatal(err)
		}
		want := contracts.EffectDeny
		if state == "active" {
			want = contracts.EffectAllow
		}
		if status.Effect != want {
			t.Fatalf("%s: %+v", state, status)
		}
	}
	if err = setGrantForTest(ctx, s, "", "alice", "active"); !errors.Is(err, ErrDenied) {
		t.Fatalf("missing operator: %v", err)
	}
	if err = reviewForTest(ctx, s, "", req.Id, "approve"); !errors.Is(err, ErrDenied) {
		t.Fatalf("missing reviewer: %v", err)
	}
	if err = setGrantForTest(ctx, s, "operator-a", "alice", "imaginary"); !errors.Is(err, ErrConflict) {
		t.Fatalf("invalid grant: %v", err)
	}
	if err = reviewForTest(ctx, s, "operator-a", req.Id, "imaginary"); !errors.Is(err, ErrConflict) {
		t.Fatalf("invalid decision: %v", err)
	}
	deny, err := s.CreateRequest(ctx, "bob", "deny-key")
	if err != nil {
		t.Fatal(err)
	}
	if err = reviewForTest(ctx, s, "operator-a", deny.Id, "deny"); err != nil {
		t.Fatal(err)
	}
	status, err = s.Status(ctx, "bob", federation.Assurance{})
	if err != nil || status.Effect != "deny" || status.ReasonCode != "request_denied" {
		t.Fatalf("denied %+v %v", status, err)
	}
	var count int
	if err = s.pool.QueryRow(ctx, "SELECT count(*) FROM audit WHERE actor='operator-a' AND policy_version <> '' AND prior_state <> '' AND next_state <> ''").Scan(&count); err != nil || count < 5 {
		t.Fatalf("audit count=%d: %v", count, err)
	}
}

// A missing account lock would permit multiple requests or approve/cancel split brain.
func TestConcurrentRequestsAndApprovalCancellation(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	var wg sync.WaitGroup
	ids := make(chan string, 16)
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Go(func() { r, err := s.CreateRequest(ctx, "alice", "same-key"); ids <- r.Id; errs <- err })
	}
	wg.Wait()
	close(ids)
	close(errs)
	var id string
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for next := range ids {
		if id != "" && id != next {
			t.Fatalf("duplicate requests: %s %s", id, next)
		}
		id = next
	}
	for i := 0; i < 12; i++ {
		subject := fmt.Sprintf("race-%d", i)
		r, err := s.CreateRequest(ctx, subject, "k")
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var cancelErr, approveErr error
		var result contracts.AccessRequest
		wg.Go(func() { <-start; result, cancelErr = s.CancelRequest(ctx, subject, r.Id) })
		wg.Go(func() { <-start; approveErr = reviewForTest(ctx, s, "operator-a", r.Id, "approve") })
		close(start)
		wg.Wait()
		actual, err := s.GetRequest(ctx, subject, r.Id)
		if err != nil {
			t.Fatal(err)
		}
		switch actual.State {
		case "approved":
			if approveErr != nil || !errors.Is(cancelErr, ErrConflict) {
				t.Fatalf("approval winner errors: %v %v", approveErr, cancelErr)
			}
		case "cancelled":
			if cancelErr != nil || result.State != "cancelled" || !errors.Is(approveErr, ErrConflict) {
				t.Fatalf("cancel winner errors: %v %v", approveErr, cancelErr)
			}
		default:
			t.Fatalf("race left state %s", actual.State)
		}
		decision, err := s.Authorize(ctx, subject, "launch", federation.Assurance{})
		if err != nil {
			t.Fatal(err)
		}
		if (actual.State == "approved") != (decision.Effect == "allow") {
			t.Fatalf("split brain: %+v %+v", actual, decision)
		}
	}
}

// Migration cannot orphan requests, reuse a retired alias, or merge accounts.
func TestSubjectMigrationPreservesContinuityAndRejectsMerge(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "old-subject", "migration-key")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.MigrateSubject(ctx, "operator-a", "old-subject", "new-subject"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRequest(ctx, "new-subject", req.Id)
	if err != nil || got.Id != req.Id {
		t.Fatalf("continuity %+v %v", got, err)
	}
	if _, err = s.GetRequest(ctx, "old-subject", req.Id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old subject still authorized: %v", err)
	}
	if _, err = s.CreateRequest(ctx, "old-subject", "new-key"); !errors.Is(err, ErrDenied) {
		t.Fatalf("retired alias reenrolled: %v", err)
	}
	if err = reviewForTest(ctx, s, "operator-a", req.Id, "approve"); err != nil {
		t.Fatal(err)
	}
	status, err := s.Authorize(ctx, "new-subject", "launch", federation.Assurance{})
	if err != nil || status.Effect != "allow" {
		t.Fatalf("migrated grant %+v %v", status, err)
	}
	if err = s.Enroll(ctx, "bob", "unconnected"); err != nil {
		t.Fatal(err)
	}
	if err = s.MigrateSubject(ctx, "operator-a", "new-subject", "bob"); !errors.Is(err, ErrConflict) {
		t.Fatalf("account merge allowed: %v", err)
	}
	if err = s.MigrateSubject(ctx, "", "new-subject", "third"); !errors.Is(err, ErrDenied) {
		t.Fatalf("missing operator: %v", err)
	}
}

// Cross-database roles and store service binding enforce real data isolation.
func TestAgencyDatabasesAndCredentialsAreIsolated(t *testing.T) {
	ctx := context.Background()
	dsnA, roleA := database(t)
	dsnB, _ := database(t)
	a, err := NewStore(ctx, dsnA, "demo-a")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := NewStore(ctx, dsnB, "demo-b")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r, err := a.CreateRequest(ctx, "same-subject", "k")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.GetRequest(ctx, "same-subject", r.Id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross agency read: %v", err)
	}
	if err = reviewForTest(ctx, b, "operator-a", r.Id, "approve"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross agency review: %v", err)
	}
	if wrong, err := NewStore(ctx, dsnA, "demo-b"); !errors.Is(err, ErrConflict) {
		if wrong != nil {
			wrong.Close()
		}
		t.Fatalf("shared DB accepted: %v", err)
	}
	cfg, err := pgx.ParseConfig(dsnB)
	if err != nil {
		t.Fatal(err)
	}
	cfg.User = roleA
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err == nil {
		defer conn.Close(ctx)
		_, err = conn.Exec(ctx, "SELECT * FROM requests")
	}
	if err == nil {
		t.Fatal("A credentials read B database")
	}
}

func TestStoreFailuresAreUnavailableAndDisplayIsSanitized(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{MinAAL: 2, PolicyVersion: "agency-a-v1"})
	if err := s.Enroll(ctx, "secret-subject", "active"); err != nil {
		t.Fatal(err)
	}
	status, err := s.Status(ctx, "secret-subject", federation.Assurance{})
	if err != nil || status.Effect != "assurance_required" {
		t.Fatalf("missing proof %+v %v", status, err)
	}
	if status.VerificationRequirements == nil || len(*status.VerificationRequirements) != 1 || (*status.VerificationRequirements)[0].Kind != contracts.AuthenticationAssurance || status.NextSteps == nil || len(*status.NextSteps) != 1 || (*status.NextSteps)[0].Kind != contracts.ContactAgency {
		t.Fatalf("missing sanitized requirements: %+v", status)
	}
	var rendered bytes.Buffer
	fmt.Fprintf(&rendered, "%+v", status)
	if strings.Contains(rendered.String(), "secret-subject") {
		t.Fatal("display contains subject")
	}
	if err = s.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	s.Close()
	status, err = s.Status(ctx, "secret-subject", federation.Assurance{})
	if !errors.Is(err, ErrUnavailable) || status.Effect != "indeterminate" || status.State != "unavailable" {
		t.Fatalf("outage represented as denial: %+v %v", status, err)
	}
}

// Competing fixture enrollment must not overwrite the first committed grant.
func TestConcurrentEnrollmentCannotOverwriteGrant(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	blocker, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	if _, err = blocker.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('new-fixture',0))"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, state := range []string{"active", "denied"} {
		state := state
		wg.Go(func() { errs <- s.Enroll(ctx, "new-fixture", state) })
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var waiting int
		err = s.pool.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event='advisory'").Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("enrollment did not reach lock")
		}
		time.Sleep(time.Millisecond)
	}
	if err = blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	close(errs)
	success, conflict := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else if errors.Is(err, ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("enrollment race overwrote grant: success=%d conflict=%d", success, conflict)
	}
}

// A cancellation retry must reserve its operation key even after prior cancel.
func TestCancellationKeyCannotBeReboundAfterUnkeyedCancellation(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	first, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CancelRequest(ctx, "alice", first.Id); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CancelRequestWithKey(ctx, "alice", first.Id, "cancel-key"); err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateRequest(ctx, "alice", "second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CancelRequestWithKey(ctx, "alice", second.Id, "cancel-key"); !errors.Is(err, ErrConflict) {
		t.Fatalf("rebound cancellation key: %v", err)
	}
}

func TestGrantExpiryBoundsDecisionAndPolicyFailureIsOutage(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{DecisionTTL: time.Minute})
	if err := s.Enroll(ctx, "alice", "active"); err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(10 * time.Second)
	if _, err := s.pool.Exec(ctx, "UPDATE grants SET expires_at=$1,review_due_at=NULL", expiry); err != nil {
		t.Fatal(err)
	}
	status, err := s.Status(ctx, "alice", federation.Assurance{})
	if err != nil || status.ValidUntil.Sub(expiry) > time.Millisecond || status.Effect != "allow" {
		t.Fatalf("validity not bounded: %+v %v", status, err)
	}
	if _, err = s.pool.Exec(ctx, "UPDATE grants SET starts_at=clock_timestamp()-interval '2 seconds',expires_at=clock_timestamp()-interval '1 second',review_due_at=NULL"); err != nil {
		t.Fatal(err)
	}
	status, err = s.Authorize(ctx, "alice", "launch", federation.Assurance{})
	if err != nil || status.State != "expired" || status.Effect != "deny" {
		t.Fatalf("expired grant allowed: %+v %v", status, err)
	}
	if err = s.SetGrant(ctx, "operator", "alice", "expired"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	status, err = s.Status(ctx, "alice", federation.Assurance{})
	if err != nil || status.State != "expired" {
		t.Fatalf("explicit expiry: %+v %v", status, err)
	}
	for _, action := range []string{"approve", "status"} {
		subject := "alice"
		if action == "status" {
			subject = ""
		}
		status, err = s.Authorize(ctx, subject, action, federation.Assurance{})
		if err != nil || status.Effect != "deny" || len(status.AllowedActions) != 0 {
			t.Fatalf("invalid principal/action permitted: %+v %v", status, err)
		}
	}
	broken := store(t, "demo-b", Options{PolicyModule: "package agency\nunrelated := true"})
	status, err = broken.Status(ctx, "alice", federation.Assurance{})
	if !errors.Is(err, ErrUnavailable) || status.State != "unavailable" || status.Effect != "indeterminate" {
		t.Fatalf("policy outage: %+v %v", status, err)
	}
}

func TestInvalidInputsAndMissingRecordsDoNotMutate(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	for _, fn := range []func() error{
		func() error { _, err := s.CreateRequest(ctx, "alice", ""); return err },
		func() error { _, err := s.CreateRequestWithPayload(ctx, "alice", "k", make([]byte, 4097)); return err },
		func() error { return s.Enroll(ctx, "alice", "pending") },
		func() error { _, err := s.CancelRequestWithKey(ctx, "alice", "missing", ""); return err },
		func() error { return s.MigrateSubject(ctx, "operator", "alice", "alice") },
		func() error { return s.MigrateSubject(ctx, "operator", "alice", "") },
	} {
		if err := fn(); !errors.Is(err, ErrConflict) {
			t.Fatalf("invalid input: %v", err)
		}
	}
	if _, err := s.CreateRequest(ctx, "", "k"); !errors.Is(err, ErrDenied) {
		t.Fatalf("empty subject: %v", err)
	}
	if _, err := s.GetRequest(ctx, "", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty owner: %v", err)
	}
	if err := setGrantForTest(ctx, s, "operator", "missing", "revoked"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing grant: %v", err)
	}
	if err := s.MigrateSubject(ctx, "operator", "missing", "new"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing migration: %v", err)
	}
	if err := s.Enroll(ctx, "alice", "unconnected"); err != nil {
		t.Fatal(err)
	}
	if err := setGrantForTest(ctx, s, "operator", "alice", "active"); !errors.Is(err, ErrConflict) {
		t.Fatalf("unapproved grant activated: %v", err)
	}
	if err := setGrantForTest(ctx, s, "operator", "alice", "suspended"); !errors.Is(err, ErrConflict) {
		t.Fatalf("unapproved grant suspended: %v", err)
	}
	if err := setGrantForTest(ctx, s, "operator", "alice", "unconnected"); !errors.Is(err, ErrConflict) {
		t.Fatalf("invalid operator target: %v", err)
	}
	empty, err := s.ListRequests(ctx, "alice")
	if err != nil || len(empty) != 0 {
		t.Fatalf("unexpected work: %+v %v", empty, err)
	}
	dsn, _ := database(t)
	for _, opts := range []Options{{PolicyVersion: strings.Repeat("x", 65)}, {DecisionTTL: 121 * time.Second}, {DecisionTTL: -time.Second}} {
		if bad, err := NewStoreWithOptions(ctx, dsn, "a", opts); !errors.Is(err, ErrConflict) {
			if bad != nil {
				bad.Close()
			}
			t.Fatalf("unsafe opts: %v", err)
		}
	}
	if _, err = NewStore(ctx, dsn, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing service: %v", err)
	}
	if _, err = NewStore(ctx, "postgres://%gh&", "a"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("invalid DSN: %v", err)
	}
	if _, err = NewStoreWithOptions(ctx, dsn, "a", Options{MinAAL: 9}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unsupported policy: %v", err)
	}
}

// Lost storage or failed business audit must fail closed and roll back writes.
func TestStorageFailuresRollbackBusinessChanges(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	if _, err := s.pool.Exec(ctx, "DROP TABLE audit"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(ctx, "alice", "k"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unaudited request: %v", err)
	}
	var accounts int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM accounts").Scan(&accounts); err != nil || accounts != 0 {
		t.Fatalf("partial transaction accounts=%d %v", accounts, err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequest(ctx, "alice", "k")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, "DROP TABLE audit"); err != nil {
		t.Fatal(err)
	}
	if err = reviewForTest(ctx, s, "operator", r.Id, "approve"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unaudited approval: %v", err)
	}
	got, err := s.GetRequest(ctx, "alice", r.Id)
	if err != nil || got.State != "pending" {
		t.Fatalf("approval partially committed: %+v %v", got, err)
	}
	if _, err = s.CancelRequest(ctx, "alice", r.Id); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unaudited cancel: %v", err)
	}
	s.Close()
	if err = s.Ready(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("readiness after DB outage: %v", err)
	}
	if _, err = s.CreateRequest(ctx, "alice", "another"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("create outage: %v", err)
	}
	if _, err = s.ListRequests(ctx, "alice"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("rediscovery outage: %v", err)
	}
	if _, err = s.GetRequest(ctx, "alice", r.Id); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("owned read outage: %v", err)
	}
}

// Approval changes both workflow and grant; each prior/new state stays local.
func TestApprovalAuditsGrantTransitionAndRepeatCannotRestoreRevocation(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	r, err := s.CreateRequest(ctx, "alice", "k")
	if err != nil {
		t.Fatal(err)
	}
	if err = reviewForTest(ctx, s, "operator-a", r.Id, "approve"); err != nil {
		t.Fatal(err)
	}
	var grantTransitions int
	if err = s.pool.QueryRow(ctx, "SELECT count(*) FROM audit WHERE actor='operator-a' AND prior_state='unconnected' AND next_state='active'").Scan(&grantTransitions); err != nil || grantTransitions != 1 {
		t.Fatalf("missing grant transition audit: count=%d err=%v", grantTransitions, err)
	}
	if err = setGrantForTest(ctx, s, "operator-a", "alice", "revoked"); err != nil {
		t.Fatal(err)
	}
	if err = reviewForTest(ctx, s, "operator-a", r.Id, "approve"); err != nil {
		t.Fatal(err)
	}
	status, err := s.Authorize(ctx, "alice", "launch", federation.Assurance{})
	if err != nil || status.Effect != "deny" || status.ReasonCode != "grant_revoked" {
		t.Fatalf("repeat approval restored revoked grant: %+v %v", status, err)
	}
}

func TestDecisionValidityIsBoundedByEffectiveAuthenticationAge(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{CSPID: "idme", MinAAL: 2, MaxAuthAge: 10 * time.Minute, AllowSyntheticEvidence: true, ActionRequirements: []federation.ActionRequirement{{Version: "1.0.0", Action: "launch", AcceptedCSPs: []string{"idme"}, AAL: 2, MaxAuthAgeSeconds: 300, VerificationCapability: "agency_support"}}})
	if err := s.Enroll(ctx, "alice", "active"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	auth := now.Add(-4*time.Minute - 55*time.Second)
	verified := now.Add(-time.Second)
	proof := federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &auth, VerifiedAt: &verified}
	decision, err := s.Authorize(ctx, "alice", "launch", proof)
	if err != nil || decision.Effect != contracts.EffectAllow || !decision.ValidUntil.Equal(auth.Add(5*time.Minute)) {
		t.Fatalf("decision exceeds freshness: %+v %v", decision, err)
	}
	globalAuth := now.Add(-9*time.Minute - 55*time.Second)
	proof.AuthTime = &globalAuth
	decision, err = s.Authorize(ctx, "alice", "view_status", proof)
	if err != nil || decision.Effect != contracts.EffectAllow || !decision.ValidUntil.Equal(globalAuth.Add(10*time.Minute)) {
		t.Fatalf("global freshness not bounded: %+v %v", decision, err)
	}
}

func TestPendingAndUnconnectedDecisionFreshnessDeadline(t *testing.T) {
	ctx := context.Background()
	opts := Options{CSPID: "idme", MinAAL: 2, MaxAuthAge: 10 * time.Minute, AllowSyntheticEvidence: true, ActionRequirements: []federation.ActionRequirement{{Version: "1.0.0", Action: "view_status", AcceptedCSPs: []string{"idme"}, AAL: 2, MaxAuthAgeSeconds: 300, VerificationCapability: "agency_support"}}}
	s := store(t, "demo-a", opts)
	request, err := s.CreateRequest(ctx, "pending-person", "freshness-test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	auth := now.Add(-4*time.Minute - 55*time.Second)
	verified := now.Add(-time.Second)
	deadline := auth.Add(5 * time.Minute)
	proof := federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &auth, VerifiedAt: &verified}
	for _, tc := range []struct {
		name, subject string
		state         contracts.ServiceState
		hasRequest    bool
	}{{"pending", "pending-person", contracts.ServiceStatePending, true}, {"unconnected", "unconnected-person", contracts.ServiceStateUnconnected, false}} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := s.authorizeAt(ctx, tc.subject, "status", proof, deadline.Add(-time.Nanosecond))
			if err != nil || before.Effect != contracts.EffectActionRequired || before.State != tc.state || !before.ValidUntil.Equal(deadline) {
				t.Fatalf("before deadline: %+v %v", before, err)
			}
			if (before.RequestRef != nil) != tc.hasRequest || (tc.hasRequest && *before.RequestRef != request.Id) {
				t.Fatalf("incorrect request reference: %+v", before)
			}
			for _, at := range []time.Time{deadline, deadline.Add(time.Nanosecond)} {
				after, err := s.authorizeAt(ctx, tc.subject, "status", proof, at)
				if err != nil || after.Effect != contracts.EffectAssuranceRequired || after.RequestRef != nil || len(after.AllowedActions) != 0 || !after.ValidUntil.After(at) {
					t.Fatalf("at or after deadline: %+v %v", after, err)
				}
			}
			unknown, err := s.authorizeAt(ctx, tc.subject, "status", federation.Assurance{}, deadline)
			if err != nil || unknown.Effect != contracts.EffectAssuranceRequired || unknown.RequestRef != nil || !unknown.ValidUntil.After(deadline) {
				t.Fatalf("unknown evidence response unusable: %+v %v", unknown, err)
			}
		})
	}
}
