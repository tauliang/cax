package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/agencyhttp"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

func inspectDatabase(t *testing.T, service string) *agency.Store {
	t.Helper()
	// PostgreSQL's Unix socket path is limited to 103 bytes on macOS; a
	// test-name-based t.TempDir can exceed that bound before the server starts.
	dir, err := os.MkdirTemp("", "cax-inspect-pg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	data := filepath.Join(dir, "data")
	command := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			log, _ := os.ReadFile(filepath.Join(dir, "postgres.log"))
			t.Fatalf("local PostgreSQL fixture failed: %v %s %s", err, out, log)
		}
	}
	command("initdb", "-D", data, "--no-locale", "-E", "UTF8", "--auth=trust")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	command("pg_ctl", "-D", data, "-l", filepath.Join(dir, "postgres.log"), "-o", fmt.Sprintf("-h 127.0.0.1 -p %d -k %s -F", port, dir), "-w", "start")
	t.Cleanup(func() { _ = exec.Command("pg_ctl", "-D", data, "-m", "immediate", "-w", "stop").Run() })
	u := url.URL{Scheme: "postgres", User: url.User(os.Getenv("USER")), Host: net.JoinHostPort("127.0.0.1", fmt.Sprint(port)), Path: "/postgres", RawQuery: "sslmode=disable"}
	store, err := agency.NewStore(context.Background(), u.String(), service)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store
}

func TestInspectCLIReadsActualAgencyPostgresThroughMutualTLS(t *testing.T) {
	f := cliFixtureFor(t)
	ctx := context.Background()
	root := f.env["CAX_KEYS_DIR"]
	metadata := f.manifest.Agencies[0]
	store := inspectDatabase(t, metadata.ServiceID)
	key, err := deployment.LoadDerivation(root, metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := trust.DeriveSubject(key, f.manifest.IDMEIssuer, "person-a", "idme", metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequest(ctx, verified, "inspect-integration-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.TransitionRequest(ctx, agency.ReviewerPrincipal{ID: "actual-reviewer", AgencyID: metadata.ServiceID, Roles: []string{"reviewer"}}, request.Id, 1, "review-key", agency.ReviewDecision{Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	keys, err := trust.LoadKeys(filepath.Join(root, metadata.ID))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := transport.LoadIdentity(root, metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := agencyhttp.New(agencyhttp.Options{Store: store, ID: metadata.ID, ServiceID: metadata.ServiceID, PublicURL: metadata.PublicURL, PortalURL: f.manifest.PortalURL, GatewayURL: f.manifest.GatewayInternalURL, Keys: keys, GatewaySigning: f.manifest.GatewaySigning.Key.(*ecdsa.PublicKey), GatewayClient: identity.Client("gateway"), OperatorToken: f.env["CAX_OPERATOR_TOKEN_A"]})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler.Handler())
	server.TLS = identity.ServerTLS()
	server.StartTLS()
	t.Cleanup(server.Close)
	f.manifest.Agencies[0].InternalURL = server.URL
	f.write(t)
	var output, errs bytes.Buffer
	args := []string{"--agency", metadata.ID, "inspect", "--person", "person-a"}
	if code := run(ctx, args, f.get, &output, &errs); code != 0 {
		t.Fatalf("real operator inspection=%d %s", code, errs.String())
	}
	var result agency.Inspection
	if err = json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ServiceID != metadata.ServiceID || result.Grant.State != "active" || len(result.Requests) != 1 || result.Requests[0].Id != request.Id || result.Requests[0].State != "approved" || len(result.Audit) != 3 || result.Audit[0].Actor != "actual-reviewer" {
		t.Fatal("CLI did not return committed agency grant/request/audit state")
	}
	account := result.AccountID
	saved := f.env["CAX_OPERATOR_TOKEN_A"]
	f.env["CAX_OPERATOR_TOKEN_A"] = f.env["CAX_OPERATOR_TOKEN_B"]
	output.Reset()
	if code := run(ctx, args, f.get, &output, &errs); code == 0 || output.Len() != 0 {
		t.Fatal("agency B token inspected agency A PostgreSQL records")
	}
	f.env["CAX_OPERATOR_TOKEN_A"] = saved
	replacement, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	nextSubject, err := trust.DeriveSubject(replacement.Derivation, f.manifest.IDMEIssuer, "person-a", f.manifest.CSPID, metadata.ID)
	if err != nil || nextSubject == verified {
		t.Fatal("new derivation root did not yield an independent alias")
	}
	output.Reset()
	migration := []string{"--agency", metadata.ID, "migrate", "--old-subject", verified, "--new-subject", nextSubject, "--operator", "actual-reviewer"}
	if code := run(ctx, migration, f.get, &output, &errs); code != 0 {
		t.Fatal("authorized operator migration failed")
	}
	output.Reset()
	if code := run(ctx, args, f.get, &output, &errs); code == 0 || output.Len() != 0 {
		t.Fatal("retired subject inspected migrated account")
	}
	output.Reset()
	args = []string{"--agency", metadata.ID, "inspect", "--subject", nextSubject}
	if code := run(ctx, args, f.get, &output, &errs); code != 0 {
		t.Fatalf("migrated inspection=%d %s", code, errs.String())
	}
	if json.Unmarshal(output.Bytes(), &result) != nil || result.AccountID != account || len(result.Audit) != 4 ||
		result.Grant.State != "active" || len(result.Requests) != 1 || result.Requests[0].Id != request.Id || result.Requests[0].State != "approved" {
		t.Fatal("account continuity or migration audit was lost")
	}
}
