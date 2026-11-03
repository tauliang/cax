package agency

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestReviewerRoleMatrix(t *testing.T) {
	for _, tc := range []struct {
		role, action string
		allowed      bool
	}{
		{"viewer", "list", true}, {"viewer", "review", false},
		{"reviewer", "list", true}, {"reviewer", "review", true},
		{"agency-admin", "list", true}, {"agency-admin", "review", true},
		{"agency-admin", "configure", true}, {"reviewer", "configure", false},
		{"citizen", "review", false},
	} {
		p := ReviewerPrincipal{AgencyID: "demo-a", Roles: []string{tc.role}}
		if got := p.Can(tc.action); got != tc.allowed {
			t.Errorf("%s %s: %v", tc.role, tc.action, got)
		}
	}
}

func TestReviewerCrossAgencyEnumeration(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "review-key")
	if err != nil {
		t.Fatal(err)
	}
	own := ReviewerPrincipal{ID: "operator", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	other := ReviewerPrincipal{ID: "operator", AgencyID: "demo-b", Roles: []string{"reviewer"}}
	page, err := s.ListReviewRequests(ctx, own, "", "", 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != req.Id || page.Items[0].AgeSeconds < 0 {
		t.Fatalf("own page: %+v %v", page, err)
	}
	if _, err = s.ListReviewRequests(ctx, other, "", "", 10); !errors.Is(err, ErrDenied) {
		t.Fatalf("cross agency: %v", err)
	}
	if err = reviewPrincipalForTest(ctx, s, other, req.Id, "approve"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross agency review: %v", err)
	}
}

func TestAuthenticateReviewerAndMigration(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	p := ReviewerPrincipal{ID: "local-reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if err := s.ProvisionReviewer(ctx, p, "a sufficiently long random password", true); err != nil {
		t.Fatal(err)
	}
	if err := s.ProvisionReviewer(ctx, p, "a different random password", true); err != nil {
		t.Fatal(err)
	}
	got, err := s.AuthenticateReviewer(ctx, "local-reviewer", "a sufficiently long random password", false)
	if err != nil || got.ID != p.ID || !got.Can("review") {
		t.Fatalf("auth: %+v %v", got, err)
	}
	if _, err = s.AuthenticateReviewer(ctx, "local-reviewer", "a different random password", false); !errors.Is(err, ErrDenied) {
		t.Fatalf("overwrite: %v", err)
	}
	if _, err = s.AuthenticateReviewer(ctx, "local-reviewer", "a sufficiently long random password", true); !errors.Is(err, ErrDenied) {
		t.Fatalf("staging: %v", err)
	}
	if _, err = s.AuthenticateReviewer(ctx, "unknown", "password", false); !errors.Is(err, ErrDenied) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestReviewerSelfApprovalAndPagination(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	first, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateRequest(ctx, "bob", "second")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	page, err := s.ListReviewRequests(ctx, p, "", "pending", 1)
	if err != nil || len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatalf("page %+v %v", page, err)
	}
	next, err := s.ListReviewRequests(ctx, p, page.NextCursor, "pending", 1)
	if err != nil || len(next.Items) != 1 || next.Items[0].ID == page.Items[0].ID {
		t.Fatalf("next %+v %v", next, err)
	}
	var account string
	if err = s.pool.QueryRow(ctx, "SELECT account_id FROM requests WHERE id=$1", first.Id).Scan(&account); err != nil {
		t.Fatal(err)
	}
	p.ApplicantAccountID = account
	if err = reviewPrincipalForTest(ctx, s, p, first.Id, "approve"); !errors.Is(err, ErrDenied) {
		t.Fatalf("self approval: %v", err)
	}
	p.Roles = []string{"viewer"}
	if err = reviewPrincipalForTest(ctx, s, p, first.Id, "approve"); !errors.Is(err, ErrDenied) {
		t.Fatalf("viewer: %v", err)
	}
}

func TestReviewerIdentityConfigurationBoundsAndAudit(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	p := ReviewerPrincipal{ID: "viewer", AgencyID: "demo-a", Roles: []string{"viewer"}}
	bad := p
	bad.Roles = []string{"viewer", "viewer", "viewer", "viewer"}
	if err := s.ProvisionReviewer(ctx, bad, "a sufficiently long password", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("too many roles: %v", err)
	}
	if err := s.ProvisionReviewer(ctx, p, "a sufficiently long password", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateReviewer(ctx, "viewer", "wrong password", false); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	var count int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM reviewer_security_audit WHERE principal='viewer' AND operation='authenticate' AND outcome='denied'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit count %d %v", count, err)
	}
}

func TestReviewerMigrationUpgradesPopulatedDatabaseAndRejectsFuture(t *testing.T) {
	ctx := context.Background()
	dsn, _ := database(t)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err = conn.Exec(ctx, schema); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, `INSERT INTO agency_metadata(singleton,service_id) VALUES(true,'demo-a'); INSERT INTO accounts(id) VALUES('acct-existing'); INSERT INTO subject_aliases(subject,account_id) VALUES('old-subject','acct-existing'); INSERT INTO grants(account_id,state) VALUES('acct-existing','active'); INSERT INTO requests(id,account_id,service_id,state,policy_version,decision_ref) VALUES('req-existing','acct-existing','demo-a','pending','old','old-ref')`); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(ctx, dsn, "demo-a")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = NewStore(ctx, dsn, "demo-a")
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.ListReviewRequests(ctx, ReviewerPrincipal{ID: "viewer", AgencyID: "demo-a", Roles: []string{"viewer"}}, "", "", 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "req-existing" {
		t.Fatalf("records lost: %+v %v", page, err)
	}
	s.Close()
	if _, err = conn.Exec(ctx, "UPDATE agency_schema_version SET version=99"); err != nil {
		t.Fatal(err)
	}
	if s, err = NewStore(ctx, dsn, "demo-a"); !errors.Is(err, ErrConflict) {
		if s != nil {
			s.Close()
		}
		t.Fatalf("future version: %v", err)
	}
}

func TestReviewerConfigurationAndAuditAreAtomic(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	admin := ReviewerPrincipal{ID: "admin", AgencyID: "demo-a", Roles: []string{"agency-admin"}}
	target := ReviewerPrincipal{ID: "new-admin", AgencyID: "demo-a", Roles: []string{"agency-admin"}}
	if err := s.ConfigureReviewer(ctx, admin, target, "a sufficiently long password"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM reviewer_security_audit WHERE principal='admin' AND operation='configure' AND outcome='success'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("attribution: %d %v", count, err)
	}
	if _, err := s.pool.Exec(ctx, "DROP TABLE reviewer_security_audit"); err != nil {
		t.Fatal(err)
	}
	target.ID = "unaudited-admin"
	if err := s.ConfigureReviewer(ctx, admin, target, "a sufficiently long password"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected audit failure: %v", err)
	}
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM reviewer_identities WHERE id=$1", target.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unaudited identity persisted: %d %v", count, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	target.ID = "cancelled-admin"
	if err := s.ConfigureReviewer(cancelled, admin, target, "a sufficiently long password"); err == nil {
		t.Fatal("cancelled configuration succeeded")
	}
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM reviewer_identities WHERE id=$1", target.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cancelled identity persisted: %d %v", count, err)
	}
}

func TestReviewerDetailIsScopedAndContainsCurrentAnswer(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "detail-first")
	if err != nil {
		t.Fatal(err)
	}
	reviewer := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = s.TransitionRequest(ctx, reviewer, req.Id, 1, "detail-review", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RespondToInformation(ctx, "alice", req.Id, 1, 2, "detail-response", "yes"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []ReviewerPrincipal{reviewer, {ID: "admin", AgencyID: "demo-a", Roles: []string{"agency-admin"}}} {
		detail, err := s.GetReviewDetail(ctx, p, req.Id)
		if err != nil || detail.ID != req.Id || detail.State != "pending" || detail.Version != 3 || detail.PromptVersion != 1 || detail.Prompt != "confirm_synthetic_eligibility" || detail.Response != "yes" {
			t.Fatalf("detail: %+v %v", detail, err)
		}
	}
	for _, tc := range []struct {
		p    ReviewerPrincipal
		want error
	}{{ReviewerPrincipal{ID: "viewer", AgencyID: "demo-a", Roles: []string{"viewer"}}, ErrDenied}, {ReviewerPrincipal{ID: "other", AgencyID: "demo-b", Roles: []string{"reviewer"}}, ErrNotFound}, {ReviewerPrincipal{ID: "citizen", AgencyID: "demo-a"}, ErrDenied}} {
		if _, err = s.GetReviewDetail(ctx, tc.p, req.Id); err != tc.want {
			t.Fatalf("denied: %v want %v", err, tc.want)
		}
	}
	if _, err = s.GetReviewDetail(ctx, reviewer, "other-request"); err != ErrNotFound {
		t.Fatalf("missing: %v", err)
	}
	page, err := s.ListReviewRequests(ctx, reviewer, "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(page)
	if err != nil || strings.Contains(string(encoded), "confirm_synthetic_eligibility") || strings.Contains(string(encoded), `"response"`) {
		t.Fatalf("queue exposed detail: %s %v", encoded, err)
	}
	if _, err = s.pool.Exec(ctx, `UPDATE requests SET response=$2 WHERE id=$1`, req.Id, strings.Repeat("private", 1024)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetReviewDetail(ctx, reviewer, req.Id); err != ErrUnavailable {
		t.Fatalf("unbounded response: %v", err)
	}
}
