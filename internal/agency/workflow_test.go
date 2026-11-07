package agency

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/federation"
)

// A request waiting for information must still reserve the applicant's only open slot.
func TestInformationRequiredReservesOpenRequestSlot(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	request, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, "UPDATE requests SET state='information_required' WHERE id=$1", request.Id); err != nil {
		t.Fatalf("information-required state rejected: %v", err)
	}
	if _, err = s.CreateRequest(ctx, "alice", "second"); err != ErrConflict {
		t.Fatalf("duplicate open request: %v", err)
	}
	if err = s.migrate(ctx); err != nil {
		t.Fatalf("migration rerun: %v", err)
	}
}

// Every existing review path must advance the version atomically with its decision.
func TestReviewAdvancesRequestVersion(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	request, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	if err = reviewForTest(ctx, s, "operator", request.Id, "approve"); err != nil {
		t.Fatal(err)
	}
	var version int
	if err = s.pool.QueryRow(ctx, "SELECT version FROM requests WHERE id=$1", request.Id).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 2 {
		t.Fatalf("version after decision = %d, want 2", version)
	}
}

func TestVersionedInformationLifecycleAndOwnership(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	reviewer := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	got, err := s.TransitionRequest(ctx, reviewer, req.Id, 1, "review-key", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"})
	if err != nil || got.State != "information_required" || got.Version != 2 || got.PromptVersion != 1 {
		t.Fatalf("request information: %+v %v", got, err)
	}
	again, err := s.TransitionRequest(ctx, reviewer, req.Id, 1, "review-key", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"})
	if err != nil || again.Version != 2 {
		t.Fatalf("retry: %+v %v", again, err)
	}
	if _, err = s.TransitionRequest(ctx, reviewer, req.Id, 1, "review-key", ReviewDecision{Action: "deny"}); err != ErrConflict {
		t.Fatalf("conflicting retry: %v", err)
	}
	if _, err = s.CreateRequest(ctx, "alice", "second"); err != ErrConflict {
		t.Fatalf("second open request: %v", err)
	}
	if _, err = s.RespondToInformation(ctx, "bob", req.Id, 1, 2, "response-key", "yes"); err != ErrNotFound {
		t.Fatalf("cross-account response: %v", err)
	}
	got, err = s.RespondToInformation(ctx, "alice", req.Id, 1, 2, "response-key", "yes")
	if err != nil || got.State != "pending" || got.Version != 3 {
		t.Fatalf("response: %+v %v", got, err)
	}
	got, err = s.RespondToInformation(ctx, "alice", req.Id, 1, 2, "response-key", "yes")
	if err != nil || got.Version != 3 {
		t.Fatalf("response retry: %+v %v", got, err)
	}
	if _, err = s.RespondToInformation(ctx, "alice", req.Id, 1, 2, "response-key", "no"); err != ErrConflict {
		t.Fatalf("response conflict: %v", err)
	}
	got, err = s.TransitionRequest(ctx, reviewer, req.Id, 3, "approval-key", ReviewDecision{Action: "approve"})
	if err != nil || got.State != "approved" || got.Version != 4 {
		t.Fatalf("approval: %+v %v", got, err)
	}
	var response string
	if err = s.pool.QueryRow(ctx, "SELECT response FROM requests WHERE id=$1", req.Id).Scan(&response); err != nil || response != "yes" {
		t.Fatalf("agency response lost: %q %v", response, err)
	}
	again, err = s.TransitionRequest(ctx, reviewer, req.Id, 1, "review-key", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"})
	if err != nil || again.State != "information_required" || again.Version != 2 {
		t.Fatalf("retry after later decision: %+v %v", again, err)
	}
}

func TestVersionedCancellationWhileInformationRequired(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "review", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CancelRequestVersioned(ctx, "bob", req.Id, 2, "cancel"); err != ErrNotFound {
		t.Fatalf("other owner: %v", err)
	}
	got, err := s.CancelRequestVersioned(ctx, "alice", req.Id, 2, "cancel")
	if err != nil || got.State != "cancelled" || got.Version != 3 {
		t.Fatalf("cancel: %+v %v", got, err)
	}
	if _, err = s.RespondToInformation(ctx, "alice", req.Id, 1, 2, "reply", "yes"); err != ErrConflict {
		t.Fatalf("late response: %v", err)
	}
	if _, err = s.CreateRequest(ctx, "alice", "new"); err != nil {
		t.Fatalf("new request: %v", err)
	}
}

func TestApprovalCancellationOneWinner(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	type result struct {
		request VersionedRequest
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	go func() {
		<-start
		r, e := s.TransitionRequest(ctx, p, req.Id, 1, "review", ReviewDecision{Action: "approve"})
		results <- result{r, e}
	}()
	go func() {
		<-start
		r, e := s.CancelRequestVersioned(ctx, "alice", req.Id, 1, "cancel")
		results <- result{r, e}
	}()
	close(start)
	a, b := <-results, <-results
	if (a.err == nil) == (b.err == nil) {
		t.Fatalf("expected one winner: %+v %+v", a, b)
	}
	winner, loser := a, b
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if loser.err != ErrConflict || loser.request.State != winner.request.State || loser.request.Version != winner.request.Version {
		t.Fatalf("loser did not receive authoritative state: winner=%+v loser=%+v", winner, loser)
	}
	var grant string
	if err = s.pool.QueryRow(ctx, `SELECT g.state FROM grants g JOIN requests r ON r.account_id=g.account_id WHERE r.id=$1`, req.Id).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	if (winner.request.State == "approved") != (grant == "active") {
		t.Fatalf("inconsistent grant %s for %s", grant, winner.request.State)
	}
}

func TestVersionedConcurrentReviewersOneWinner(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		request VersionedRequest
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, action := range []string{"approve", "deny"} {
		go func(action string) {
			<-start
			p := ReviewerPrincipal{ID: action, AgencyID: "demo-a", Roles: []string{"reviewer"}}
			r, e := s.TransitionRequest(ctx, p, req.Id, 1, "key", ReviewDecision{Action: action})
			results <- result{r, e}
		}(action)
	}
	close(start)
	a, b := <-results, <-results
	if (a.err == nil) == (b.err == nil) {
		t.Fatalf("expected one winner: %+v %+v", a, b)
	}
	winner, loser := a, b
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if loser.err != ErrConflict || loser.request != winner.request {
		t.Fatalf("authoritative loser: %+v %+v", winner, loser)
	}
}

func TestVersionedAuditFailureRollsBackDecision(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `CREATE FUNCTION reject_review_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.operation LIKE 'review_%' THEN RAISE EXCEPTION 'reject'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_review_audit BEFORE INSERT ON audit FOR EACH ROW EXECUTE FUNCTION reject_review_audit()`); err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "key", ReviewDecision{Action: "approve"}); err != ErrUnavailable {
		t.Fatalf("audit failure: %v", err)
	}
	var state, grant string
	var version int
	if err = s.pool.QueryRow(ctx, `SELECT r.state,r.version,g.state FROM requests r JOIN grants g ON g.account_id=r.account_id WHERE r.id=$1`, req.Id).Scan(&state, &version, &grant); err != nil {
		t.Fatal(err)
	}
	if state != "pending" || version != 1 || grant != "unconnected" {
		t.Fatalf("rollback: %s %d %s", state, version, grant)
	}
}

func TestVersionedReviewerAuthorizationAndPromptBounds(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	var account string
	if err = s.pool.QueryRow(ctx, `SELECT account_id FROM requests WHERE id=$1`, req.Id).Scan(&account); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		p    ReviewerPrincipal
		d    ReviewDecision
		want error
	}{
		{"self approval", ReviewerPrincipal{ID: "self", AgencyID: "demo-a", Roles: []string{"reviewer"}, ApplicantAccountID: account}, ReviewDecision{Action: "approve"}, ErrDenied},
		{"viewer", ReviewerPrincipal{ID: "viewer", AgencyID: "demo-a", Roles: []string{"viewer"}}, ReviewDecision{Action: "approve"}, ErrDenied},
		{"cross agency", ReviewerPrincipal{ID: "other", AgencyID: "demo-b", Roles: []string{"reviewer"}}, ReviewDecision{Action: "approve"}, ErrNotFound},
		{"unknown prompt", ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}, ReviewDecision{Action: "request_information", Prompt: "free text"}, ErrConflict},
		{"terminal prompt", ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}, ReviewDecision{Action: "approve", Prompt: "confirm_synthetic_eligibility"}, ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.TransitionRequest(ctx, tc.p, req.Id, 1, "key", tc.d); err != tc.want {
				t.Fatalf("got %v want %v", err, tc.want)
			}
		})
	}
}

func TestReviewerQueueShowsVersionedInformationAction(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	_, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	page, err := s.ListReviewRequests(ctx, p, "", "pending", 10)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("queue: %+v %v", page, err)
	}
	if page.Items[0].Version != 1 {
		t.Fatalf("version: %+v", page.Items[0])
	}
	found := false
	for _, a := range page.Items[0].Actions {
		if a == "request_information" {
			found = true
		}
	}
	if !found {
		t.Fatalf("actions: %v", page.Items[0].Actions)
	}
}

func TestVersionedTerminalStatesRejectMutations(t *testing.T) {
	for _, action := range []string{"approve", "deny"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			s := store(t, "demo-a", Options{})
			req, err := s.CreateRequest(ctx, "alice", "first")
			if err != nil {
				t.Fatal(err)
			}
			p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
			winner, err := s.TransitionRequest(ctx, p, req.Id, 1, "key", ReviewDecision{Action: action})
			if err != nil {
				t.Fatal(err)
			}
			loser, err := s.TransitionRequest(ctx, p, req.Id, 2, "second", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"})
			if err != ErrConflict || loser != winner {
				t.Fatalf("terminal review: %+v %v", loser, err)
			}
			loser, err = s.CancelRequestVersioned(ctx, "alice", req.Id, 2, "cancel")
			if err != ErrConflict || loser != winner {
				t.Fatalf("terminal cancellation: %+v %v", loser, err)
			}
		})
	}
}

func TestOperatorServicePrincipalUsesAgencyOwnedAccountMapping(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	var account string
	if err = s.pool.QueryRow(ctx, `SELECT account_id FROM requests WHERE id=$1`, req.Id).Scan(&account); err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `INSERT INTO reviewer_identities(id,password_hash,roles,applicant_account_id) VALUES('operator-service','unused',ARRAY['reviewer'],$1)`, account); err != nil {
		t.Fatal(err)
	}
	p, err := s.OperatorServicePrincipal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "key", ReviewDecision{Action: "approve"}); err != ErrDenied {
		t.Fatalf("mapped operator self approval: %v", err)
	}
}

func TestLegacyRequestProjectionKeepsInformationRequiredPending(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "review", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRequest(ctx, "alice", req.Id)
	if err != nil || got.State != "pending" {
		t.Fatalf("legacy request projection: %+v %v", got, err)
	}
	status, err := s.Status(ctx, "alice", federation.Assurance{})
	if err != nil || status.RequestRef == nil || *status.RequestRef != req.Id || status.State != "pending" {
		t.Fatalf("legacy status: %+v %v", status, err)
	}
}

func TestVersionedRequestViewIsOwnedAndSanitized(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "review", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetVersionedRequest(ctx, "alice", req.Id)
	if err != nil || got.State != "information_required" || got.Version != 2 {
		t.Fatalf("v2 view: %+v %v", got, err)
	}
	if _, err = s.GetVersionedRequest(ctx, "bob", req.Id); err != ErrNotFound {
		t.Fatalf("cross owner: %v", err)
	}
	b, err := json.Marshal(got)
	if err != nil || strings.Contains(string(b), "confirm_synthetic") || strings.Contains(string(b), "response") {
		t.Fatalf("private data in view: %s %v", b, err)
	}
}

func TestLegacyCancellationAuditsActualInformationState(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "review", ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CancelRequest(ctx, "alice", req.Id); err != nil {
		t.Fatal(err)
	}
	var prior string
	if err = s.pool.QueryRow(ctx, `SELECT prior_state FROM audit WHERE operation='cancel_request' ORDER BY id DESC LIMIT 1`).Scan(&prior); err != nil || prior != "information_required" {
		t.Fatalf("prior audit state %q: %v", prior, err)
	}
}

func TestInformationHandoffRequiresOwnerPolicyNotActiveGrant(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	if _, err := s.CreateRequest(ctx, "alice", "first"); err != nil {
		t.Fatal(err)
	}
	decision, err := s.Authorize(ctx, "alice", "information_handoff", federation.Assurance{})
	if err != nil || decision.Effect != "allow" {
		t.Fatalf("owner handoff: %+v %v", decision, err)
	}
}

func TestLatestRequestRefIsBoundedToCurrentOwner(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	if got, err := s.LatestRequestRef(ctx, "unknown"); err != nil || got != nil {
		t.Fatalf("unknown: %v %v", got, err)
	}
	first, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CancelRequest(ctx, "alice", first.Id); err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateRequest(ctx, "alice", "second")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.LatestRequestRef(ctx, "alice")
	if err != nil || got == nil || *got != second.Id {
		t.Fatalf("latest: %v %v", got, err)
	}
	if got, err = s.LatestRequestRef(ctx, "bob"); err != nil || got != nil {
		t.Fatalf("other account: %v %v", got, err)
	}
}

func TestWorkflowMigrationPreservesVersionOneDataAndReruns(t *testing.T) {
	ctx := context.Background()
	dsn, _ := database(t)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err = conn.Exec(ctx, schema+reviewerMigration+`CREATE TABLE agency_schema_version(version integer NOT NULL); INSERT INTO agency_schema_version VALUES(1); INSERT INTO agency_metadata(singleton,service_id) VALUES(true,'demo-a'); INSERT INTO accounts(id) VALUES('acct'); INSERT INTO subject_aliases(subject,account_id) VALUES('owner','acct'); INSERT INTO grants(account_id,state) VALUES('acct','unconnected'); INSERT INTO requests(id,account_id,service_id,state,policy_version,decision_ref) VALUES('req','acct','demo-a','pending','old','ref'); INSERT INTO idempotency(account_id,service_id,operation,key,fingerprint,request_id) VALUES('acct','demo-a','request_access','key','digest','req'); INSERT INTO audit(account_id,actor,operation,reason,prior_state,next_state,policy_version,decision_ref) VALUES('acct','actor','request','reason','none','pending','old','ref')`); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(ctx, dsn, "demo-a")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var version, keys, audits int
	if err = s.pool.QueryRow(ctx, `SELECT r.version,(SELECT count(*) FROM idempotency),(SELECT count(*) FROM audit) FROM requests r WHERE id='req'`).Scan(&version, &keys, &audits); err != nil || version != 1 || keys != 1 || audits != 1 {
		t.Fatalf("preservation: %d %d %d %v", version, keys, audits, err)
	}
	if _, err = s.pool.Exec(ctx, `UPDATE agency_schema_version SET version=999`); err != nil {
		t.Fatal(err)
	}
	if err = s.migrate(ctx); err != ErrConflict {
		t.Fatalf("future migration: %v", err)
	}
}

func TestOperatorAuditLabelDoesNotSelectPrincipal(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.OperatorServicePrincipal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "key", ReviewDecision{Action: "approve", AuditLabel: "shift-a"}); err != nil {
		t.Fatal(err)
	}
	var actor, reason string
	if err = s.pool.QueryRow(ctx, `SELECT actor,reason FROM audit WHERE operation='review_approve'`).Scan(&actor, &reason); err != nil || actor != "operator-service" || !strings.Contains(reason, "shift-a") {
		t.Fatalf("audit actor %q reason %q: %v", actor, reason, err)
	}
}

func TestWorkflowRejectsStaleAndMalformedOwnerInputs(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	for _, d := range []ReviewDecision{{Action: "approve", AuditLabel: "forged"}, {Action: "invented"}, {Action: "request_information", Prompt: strings.Repeat("x", 4096)}} {
		if _, err = s.TransitionRequest(ctx, p, req.Id, 1, "key", d); err != ErrConflict {
			t.Fatalf("bad decision: %v", err)
		}
	}
	for _, answer := range []string{"", "other", strings.Repeat("x", 4096)} {
		if _, err = s.RespondToInformation(ctx, "alice", req.Id, 1, 1, "key", answer); err != ErrConflict {
			t.Fatalf("bad response: %v", err)
		}
	}
	if _, err = s.CancelRequestVersioned(ctx, "alice", req.Id, 0, "key"); err != ErrConflict {
		t.Fatalf("bad version: %v", err)
	}
	if _, err = s.GetVersionedRequest(ctx, "", req.Id); err != ErrNotFound {
		t.Fatalf("empty owner: %v", err)
	}
	s.Close()
	if _, err = s.LatestRequestRef(ctx, "alice"); err != ErrUnavailable {
		t.Fatalf("unavailable: %v", err)
	}
}

func TestInformationResponsesRetainEachPromptVersion(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	req, err := s.CreateRequest(ctx, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	for i, answer := range []string{"yes", "no"} {
		v := int64(1 + 2*i)
		decision := ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}
		if _, err = s.TransitionRequest(ctx, p, req.Id, v, fmt.Sprintf("review-%d", i), decision); err != nil {
			t.Fatal(err)
		}
		if _, err = s.RespondToInformation(ctx, "alice", req.Id, int64(i+1), v+1, fmt.Sprintf("answer-%d", i), answer); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT prompt_version,response FROM information_responses WHERE request_id=$1 ORDER BY prompt_version`, req.Id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var answers []string
	for rows.Next() {
		var version int
		var answer string
		if err = rows.Scan(&version, &answer); err != nil {
			t.Fatal(err)
		}
		answers = append(answers, fmt.Sprintf("%d:%s", version, answer))
	}
	if strings.Join(answers, ",") != "1:yes,2:no" {
		t.Fatalf("history: %v", answers)
	}
}

func TestVersionedTransitionTable(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{})
	p := ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	states := []string{"pending", "information_required", "approved", "denied", "cancelled"}
	operations := []string{"approve", "deny", "request_information", "respond", "cancel"}
	for _, state := range states {
		for _, operation := range operations {
			t.Run(state+"/"+operation, func(t *testing.T) {
				owner := state + "-" + operation
				req, err := s.CreateRequest(ctx, owner, "first")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.pool.Exec(ctx, `UPDATE requests SET state=$2,prompt_version=CASE WHEN $2='information_required' THEN 1 ELSE 0 END,prompt=CASE WHEN $2='information_required' THEN 'confirm_synthetic_eligibility' ELSE '' END WHERE id=$1`, req.Id, state); err != nil {
					t.Fatal(err)
				}
				allowed := state == "pending" && (operation == "approve" || operation == "deny" || operation == "request_information" || operation == "cancel") || state == "information_required" && (operation == "respond" || operation == "cancel")
				switch operation {
				case "respond":
					_, err = s.RespondToInformation(ctx, owner, req.Id, 1, 1, "key", "yes")
				case "cancel":
					_, err = s.CancelRequestVersioned(ctx, owner, req.Id, 1, "key")
				default:
					d := ReviewDecision{Action: operation}
					if operation == "request_information" {
						d.Prompt = "confirm_synthetic_eligibility"
					}
					_, err = s.TransitionRequest(ctx, p, req.Id, 1, owner, d)
				}
				if allowed && err != nil || !allowed && err != ErrConflict {
					t.Fatalf("allowed=%v err=%v", allowed, err)
				}
			})
		}
	}
}

func TestInformationHandoffHonorsSignedStrongerPolicy(t *testing.T) {
	ctx := context.Background()
	s := store(t, "demo-a", Options{CSPID: "logingov", ActionRequirements: []federation.ActionRequirement{{Version: "1.0.0", Action: "information_handoff", AcceptedCSPs: []string{"logingov"}, AAL: 1, VerificationCapability: "agency_support"}}})
	if _, err := s.CreateRequest(ctx, "alice", "first"); err != nil {
		t.Fatal(err)
	}
	decision, err := s.Authorize(ctx, "alice", "information_handoff", federation.Assurance{})
	if err != nil || decision.Effect != "assurance_required" || decision.RequestRef != nil {
		t.Fatalf("stronger policy downgraded: %+v %v", decision, err)
	}
}
