package agency

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestInspectionReturnsOnlyTheCurrentAgencyAccountAndAudit(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{PolicyVersion: "inspect-policy-v1"})
	request, err := s.CreateRequest(ctx, "alice", "alice-key")
	if err != nil {
		t.Fatal(err)
	}
	if err = reviewForTest(ctx, s, "reviewer-a", request.Id, "approve"); err != nil {
		t.Fatal(err)
	}
	if err = setGrantForTest(ctx, s, "reviewer-a", "alice", "suspended"); err != nil {
		t.Fatal(err)
	}
	if err = s.Enroll(ctx, "bob", "active"); err != nil {
		t.Fatal(err)
	}
	inspection, err := s.Inspect(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if inspection.ServiceID != "demo-a" || inspection.AccountID == "" || inspection.AccountCreatedAt.IsZero() || inspection.Grant.State != "suspended" || inspection.Grant.UpdatedAt.IsZero() || len(inspection.Requests) != 1 || inspection.Requests[0].Id != request.Id || inspection.Requests[0].State != "approved" {
		t.Fatal("inspection omitted current agency-owned grant/request state")
	}
	if len(inspection.Audit) != 4 {
		t.Fatalf("audit length=%d", len(inspection.Audit))
	}
	latest := inspection.Audit[0]
	if latest.Actor != "reviewer-a" || latest.Operation != "grant_suspend" || latest.PriorState != "active" || latest.NextState != "suspended" || latest.Reason == "" || latest.PolicyVersion != "inspect-policy-v1" || latest.DecisionRef == "" || latest.RecordedAt.IsZero() {
		t.Fatal("operator inspection lost audit provenance")
	}
	encoded, _ := json.Marshal(inspection)
	if strings.Contains(string(encoded), "alice") || strings.Contains(string(encoded), "bob") || strings.Contains(string(encoded), "subject") || strings.Contains(string(encoded), "proof") {
		t.Fatal("inspection returned identity aliases or another account")
	}
	other, err := s.Inspect(ctx, "bob")
	if err != nil || other.AccountID == inspection.AccountID || len(other.Requests) != 0 || len(other.Audit) != 1 {
		t.Fatal("inspection crossed account ownership")
	}
	foreign := store(t, "demo-b", Options{})
	if _, err = foreign.Inspect(ctx, "alice"); !errors.Is(err, ErrNotFound) {
		t.Fatal("agency B inspected agency A's account")
	}
}

func TestInspectionRejectsMissingAndRetiredAliasesWithoutEnrollment(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	for _, subject := range []string{"", strings.Repeat("x", 513), "missing"} {
		if _, err := s.Inspect(ctx, subject); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing account: %v", err)
		}
	}
	var count int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM accounts").Scan(&count); err != nil || count != 0 {
		t.Fatal("inspection enrolled an unknown account")
	}
	if err := s.Enroll(ctx, "old-subject", "active"); err != nil {
		t.Fatal(err)
	}
	before, err := s.Inspect(ctx, "old-subject")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.MigrateSubject(ctx, "reviewer-a", "old-subject", "new-subject"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Inspect(ctx, "old-subject"); !errors.Is(err, ErrNotFound) {
		t.Fatal("retired alias bypassed inspection ownership")
	}
	after, err := s.Inspect(ctx, "new-subject")
	if err != nil || after.AccountID != before.AccountID || after.Grant.State != "active" {
		t.Fatal("authorized subject migration lost inspection continuity")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.Inspect(cancelled, "new-subject"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("cancelled inspection=%v", err)
	}
}

func TestInspectionBoundsLatestRequestsAuditAndEncodedSize(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	if err := s.Enroll(ctx, "alice", "active"); err != nil {
		t.Fatal(err)
	}
	account, err := s.Inspect(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO audit(account_id,actor,operation,reason,prior_state,next_state,policy_version,decision_ref)
	 SELECT $1,'reviewer','observe','synthetic_demo_observe','active','active','v1','decision-'||i FROM generate_series(1,105) i`, account.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO requests(id,account_id,service_id,state,policy_version,decision_ref)
	 SELECT 'req_'||lpad(i::text,26,'0'),$1,'demo-a','cancelled','v1','decision-'||i FROM generate_series(1,105) i`, account.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := s.Inspect(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(inspection.Audit) != 100 || len(inspection.Requests) != 100 || !inspection.AuditTruncated || !inspection.RequestsTruncated {
		t.Fatal("unbounded or unreported operator history")
	}
	for i := 1; i < len(inspection.Audit); i++ {
		if inspection.Audit[i].ID >= inspection.Audit[i-1].ID {
			t.Fatal("audit history did not preserve newest-first ordering")
		}
	}
	encoded, _ := json.Marshal(inspection)
	if len(encoded) >= 65536 {
		t.Fatal("inspection exceeded the operator JSON transport bound")
	}
	_, err = s.pool.Exec(ctx, "UPDATE audit SET actor=$1 WHERE account_id=$2", strings.Repeat("<", 256), account.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	inspection, err = s.Inspect(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(inspection)
	if len(encoded) >= 65536 || len(inspection.Audit) > 100 || len(inspection.Requests) > 100 {
		t.Fatal("escaped audit text bypassed the byte bound")
	}
}
