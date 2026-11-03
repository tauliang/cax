package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

type cliFixture struct {
	env       map[string]string
	manifest  deployment.Manifest
	path      string
	signer    trust.Keys
	mu        sync.Mutex
	requests  []map[string]any
	paths     []string
	status    atomic.Int64
	replyBody atomic.Value
}

func cliFixtureFor(t *testing.T) *cliFixture {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "keys")
	path := filepath.Join(dir, "config.jws")
	m, err := deployment.SetupLocal(root, path)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := trust.LoadKeys(filepath.Join(root, "authority", "signing"))
	if err != nil {
		t.Fatal(err)
	}
	f := &cliFixture{manifest: m, path: path, signer: signer, env: map[string]string{"CAX_MODE": "local", "CAX_KEYS_DIR": root, "CAX_CONFIG_FILE": path, "CAX_CONFIG_SIGNER": filepath.Join(root, "public", "config-signing.jwk"), "CAX_OPERATOR_TOKEN_A": strings.Repeat("a", 32), "CAX_OPERATOR_TOKEN_B": strings.Repeat("b", 32)}}
	f.status.Store(200)
	f.replyBody.Store("")
	for i, id := range []string{"agency-a", "agency-b"} {
		identity, err := transport.LoadIdentity(root, id)
		if err != nil {
			t.Fatal(err)
		}
		token := f.env["CAX_OPERATOR_TOKEN_A"]
		if i == 1 {
			token = f.env["CAX_OPERATOR_TOKEN_B"]
		}
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := transport.Caller(r, "operator"); err != nil {
				t.Error("CLI lacked operator mTLS identity")
				w.WriteHeader(403)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(403)
				return
			}
			var input map[string]any
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			f.mu.Lock()
			f.requests = append(f.requests, input)
			f.paths = append(f.paths, r.URL.Path)
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(int(f.status.Load()))
			if raw := f.replyBody.Load().(string); raw != "" {
				_, _ = w.Write([]byte(raw))
				return
			}
			if r.URL.Path == "/operator/inspect" {
				now := time.Now().UTC()
				_ = json.NewEncoder(w).Encode(agency.Inspection{ServiceID: f.manifest.Agencies[i].ServiceID, AccountID: "acct_12345678901234567890123456", AccountCreatedAt: now, Grant: agency.InspectedGrant{State: "active", UpdatedAt: now}, Requests: []contracts.AccessRequest{}, Audit: []agency.AuditEntry{{ID: 1, Actor: "reviewer-a", Operation: "enroll", Reason: "synthetic_demo_enroll", PriorState: "unconnected", NextState: "active", PolicyVersion: "v1", DecisionRef: "dec_12345678901234567890", RecordedAt: now}}})
				return
			}
			json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		}))
		server.TLS = identity.ServerTLS()
		server.StartTLS()
		t.Cleanup(server.Close)
		f.manifest.Agencies[i].InternalURL = server.URL
	}
	f.write(t)
	return f
}
func (f *cliFixture) get(k string) string { return f.env[k] }
func (f *cliFixture) write(t *testing.T) {
	t.Helper()
	signed, err := trust.Sign(f.manifest, f.signer.Signing, "cax-config+jws")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.path, []byte(signed), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestOperatorCLIUsesSignedDestinationsAndRealMutualTLS(t *testing.T) {
	f := cliFixtureFor(t)
	for _, args := range [][]string{
		{"--agency", "agency-a", "enroll", "--person", "person-a", "--state", "active"},
		{"--agency", "agency-a", "review", "--request-id", "req_1234567890123456", "--decision", "approve", "--expected-version", "1", "--idempotency-key", "review-key-123456", "--operator", "e2e"},
		{"--agency", "agency-a", "grant", "--person", "person-a", "--state", "revoked", "--expected-version", "1", "--idempotency-key", "grant-key-123456", "--operator", "e2e"},
		{"--agency", "agency-b", "enroll", "--person", "person-b", "--state", "unconnected"},
		{"--agency", "agency-b", "migrate", "--old-subject", "old-opaque", "--new-subject", "new-opaque", "--operator", "e2e"},
	} {
		var out, errs bytes.Buffer
		if code := run(context.Background(), args, f.get, &out, &errs); code != 0 {
			t.Fatalf("args%v code%d: %s", args, code, errs.String())
		}
		if strings.Contains(out.String()+errs.String(), "person-a") || strings.Contains(out.String()+errs.String(), f.env["CAX_OPERATOR_TOKEN_A"]) {
			t.Fatal("operator output exposed subject or token")
		}
	}
	if len(f.requests) != 5 || f.paths[0] != "/operator/enroll" || f.paths[1] != "/operator/review" || f.paths[2] != "/operator/grant" || f.paths[4] != "/operator/migrate" {
		t.Fatalf("incorrect agency operations: %v", f.paths)
	}
	key, err := deployment.LoadDerivation(f.env["CAX_KEYS_DIR"], "agency-a")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := trust.DeriveSubject(key, f.manifest.IDMEIssuer, "person-a", "idme", "agency-a")
	if err != nil {
		t.Fatal(err)
	}
	if f.requests[0]["subject"] != subject || f.requests[2]["subject"] != subject || f.requests[1]["operator"] != "e2e" || f.requests[1]["decision"] != "approve" {
		t.Fatalf("operation payload incorrect: %+v", f.requests)
	}
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"--agency", "agency-a", "subject", "--person", "person-a"}, f.get, &out, &errs); code != 0 || strings.TrimSpace(out.String()) != subject {
		t.Fatalf("operator subject helper: %d %s", code, errs.String())
	}
}

func TestOperatorCLIRejectsMissingBindingAndUnsafeInputs(t *testing.T) {
	f := cliFixtureFor(t)
	for _, args := range [][]string{
		{}, {"--unknown"}, {"--agency", "agency-a", "unknown"}, {"enroll", "--subject", "opaque"}, {"--agency", "gateway", "enroll", "--subject", "opaque"}, {"--agency", "agency-a", "enroll", "--subject", "opaque", "--person", "person-a"}, {"--agency", "agency-a", "enroll", "--person", "person-c"},
		{"--agency", "agency-a", "enroll"}, {"--agency", "agency-a", "enroll", "--subject", "opaque", "--state", "pending"}, {"--agency", "agency-a", "enroll", "--subject", "opaque", "unexpected"}, {"--agency", "agency-a", "grant", "--subject", "opaque", "--state", "unconnected"},
		{"--agency", "agency-a", "review", "--request-id", "short", "--decision", "approve"}, {"--agency", "agency-a", "review", "--request-id", "req_1234567890123456", "--decision", "suspend"}, {"--agency", "agency-a", "migrate", "--old-subject", "same", "--new-subject", "same"},
		{"--agency", "agency-a", "subject"},
	} {
		var out, errs bytes.Buffer
		if code := run(context.Background(), args, f.get, &out, &errs); code == 0 {
			t.Fatalf("invalid args admitted: %v", args)
		}
	}
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"--help"}, f.get, &out, &errs); code != 0 {
		t.Fatal("help failed")
	}
	if len(f.requests) != 0 {
		t.Fatalf("invalid command reached agency: %d", len(f.requests))
	}
}

func TestOperatorCLIRejectsWrongTokensOutagesAndStagingPersonHelper(t *testing.T) {
	f := cliFixtureFor(t)
	args := []string{"--agency", "agency-a", "grant", "--subject", "opaque-account", "--state", "revoked", "--expected-version", "1", "--idempotency-key", "grant-key-123456"}
	for _, status := range []int64{400, 403, 404, 409, 503} {
		f.status.Store(status)
		var out, errs bytes.Buffer
		if code := run(context.Background(), args, f.get, &out, &errs); code == 0 {
			t.Fatalf("HTTP%d reported success", status)
		}
		if strings.Contains(errs.String(), "opaque-account") {
			t.Fatal("error printed subject")
		}
	}
	f.status.Store(200)
	saved := f.env["CAX_OPERATOR_TOKEN_A"]
	f.env["CAX_OPERATOR_TOKEN_A"] = f.env["CAX_OPERATOR_TOKEN_B"]
	var out, errs bytes.Buffer
	if code := run(context.Background(), args, f.get, &out, &errs); code == 0 {
		t.Fatal("other agency operator token accepted")
	}
	f.env["CAX_OPERATOR_TOKEN_A"] = saved
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code := run(ctx, args, f.get, &out, &errs); code == 0 {
		t.Fatal("cancelled operator request succeeded")
	}
	f.env["CAX_OPERATOR_TOKEN_A"] = "short"
	if code := run(context.Background(), args, f.get, &out, &errs); code == 0 {
		t.Fatal("missing token admitted")
	}
	f.env["CAX_OPERATOR_TOKEN_A"] = saved
	f.env["CAX_MODE"] = "staging"
	if code := run(context.Background(), []string{"--agency", "agency-a", "subject", "--person", "person-a"}, f.get, &out, &errs); code == 0 {
		t.Fatal("staging fixture person derivation admitted")
	}
}

func TestReviewRequiresExplicitVersionAndKey(t *testing.T) {
	f := cliFixtureFor(t)
	var out, errs bytes.Buffer
	code := run(context.Background(), []string{"--agency", "agency-a", "review", "--request-id", "req_1234567890123456", "--decision", "approve"}, f.get, &out, &errs)
	if code != 2 || !strings.Contains(errs.String(), "expected-version") || !strings.Contains(errs.String(), "idempotency-key") {
		t.Fatalf("missing preconditions code=%d error=%q", code, errs.String())
	}
}

func TestReviewConflictReportsAuthoritativeState(t *testing.T) {
	f := cliFixtureFor(t)
	f.status.Store(409)
	f.replyBody.Store(`{"id":"req_1234567890123456","state":"approved","version":2,"prompt_version":0}`)
	var out, errs bytes.Buffer
	code := run(context.Background(), []string{"--agency", "agency-a", "review", "--request-id", "req_1234567890123456", "--decision", "deny", "--expected-version", "1", "--idempotency-key", "review-key-123456"}, f.get, &out, &errs)
	if code != 1 || !strings.Contains(errs.String(), "approved") || !strings.Contains(errs.String(), "2") {
		t.Fatalf("conflict code=%d output=%q", code, errs.String())
	}
}

func TestGrantRequiresExplicitPreconditionsAndApprovalSchedule(t *testing.T) {
	f := cliFixtureFor(t)
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"--agency", "agency-a", "grant", "--person", "person-a", "--state", "revoked"}, f.get, &out, &errs); code != 2 {
		t.Fatal("unversioned grant accepted")
	}
	args := []string{"--agency", "agency-a", "review", "--request-id", "req_1234567890123456", "--decision", "approve", "--expected-version", "1", "--idempotency-key", "schedule-key-" + strings.Repeat("x", 12), "--starts-at", "2026-10-31T00:00:00Z", "--expires-at", "2026-11-01T00:00:00Z", "--review-due-at", "2026-10-31T12:00:00Z"}
	if code := run(context.Background(), args, f.get, &out, &errs); code != 0 {
		t.Fatal("explicit schedule", code, errs.String())
	}
	if _, ok := f.requests[len(f.requests)-1]["schedule"]; !ok {
		t.Fatal("schedule omitted")
	}
	args[len(args)-1] = "2026-11-02T12:00:00Z"
	if code := run(context.Background(), args, f.get, &out, &errs); code != 2 {
		t.Fatal("invalid schedule accepted")
	}
}
