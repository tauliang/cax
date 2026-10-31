package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/contracts"
)

func TestInspectCLIUsesOperatorTLSAndReturnsBoundedAgencyJSON(t *testing.T) {
	f := cliFixtureFor(t)
	for _, args := range [][]string{{"--agency", "agency-a", "inspect", "--person", "person-a"}, {"--agency", "agency-b", "inspect", "--subject", "verified-pairwise-subject"}} {
		var output, errs bytes.Buffer
		if code := run(context.Background(), args, f.get, &output, &errs); code != 0 {
			t.Fatalf("inspect failed=%d %s", code, errs.String())
		}
		var inspection agency.Inspection
		if json.Unmarshal(output.Bytes(), &inspection) != nil || inspection.Grant.State != "active" || len(inspection.Audit) != 1 || len(output.Bytes()) > 65536 {
			t.Fatal("inspection output omitted bounded agency grant/audit state")
		}
		if strings.Contains(output.String(), "person-a") || strings.Contains(output.String(), "verified-pairwise-subject") || strings.Contains(output.String(), f.env["CAX_OPERATOR_TOKEN_A"]) {
			t.Fatal("operator output exposed subject alias or credential")
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.paths) != 2 || f.paths[0] != "/operator/inspect" || f.paths[1] != "/operator/inspect" || f.requests[1]["subject"] != "verified-pairwise-subject" {
		t.Fatal("inspection did not use the agency-owned protected operator route")
	}
}

func TestInspectCLIRejectsMalformedUnboundedAndCrossAgencyReplies(t *testing.T) {
	f := cliFixtureFor(t)
	args := []string{"--agency", "agency-a", "inspect", "--person", "person-a"}
	for _, raw := range []string{"{", `{"ok":true}`, `{"service_id":"retirement","subject":"private"}`, strings.Repeat("x", 65537)} {
		f.replyBody.Store(raw)
		var output, errs bytes.Buffer
		if code := run(context.Background(), args, f.get, &output, &errs); code == 0 || output.Len() != 0 || strings.Contains(errs.String(), "private") {
			t.Fatal("malformed operator response was printed")
		}
	}
	now := time.Now().UTC()
	wrongService := agency.Inspection{ServiceID: "health", AccountID: "acct_12345678901234567890123456", AccountCreatedAt: now, Grant: agency.InspectedGrant{State: "active", UpdatedAt: now}, Requests: []contracts.AccessRequest{}, Audit: []agency.AuditEntry{}}
	raw, _ := json.Marshal(wrongService)
	f.replyBody.Store(string(raw))
	var rejected, diagnostic bytes.Buffer
	if code := run(context.Background(), args, f.get, &rejected, &diagnostic); code == 0 || rejected.Len() != 0 {
		t.Fatal("a valid inspection for another service was printed")
	}
	f.replyBody.Store("")
	saved := f.env["CAX_OPERATOR_TOKEN_A"]
	f.env["CAX_OPERATOR_TOKEN_A"] = f.env["CAX_OPERATOR_TOKEN_B"]
	var output, errs bytes.Buffer
	if code := run(context.Background(), args, f.get, &output, &errs); code == 0 || output.Len() != 0 {
		t.Fatal("cross-agency operator token disclosed inspection")
	}
	f.env["CAX_OPERATOR_TOKEN_A"] = saved
	for _, args := range [][]string{{"--agency", "agency-a", "inspect"}, {"--agency", "agency-a", "inspect", "--person", "person-a", "--subject", "other"}, {"--agency", "agency-a", "inspect", "--person", "person-c"}, {"--agency", "agency-a", "inspect", "--subject", "opaque", "--state", "active"}} {
		if code := run(context.Background(), args, f.get, &output, &errs); code == 0 {
			t.Fatal("invalid inspection input admitted")
		}
	}
}
