package agencyhttp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tauliang/cax/internal/agency"
)

func inspectPost(t *testing.T, f *fixture, body any, role, token string) *httptest.ResponseRecorder {
	t.Helper()
	encoded, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", f.opts.PublicURL+"/operator/inspect", bytes.NewReader(encoded))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	if role != "" {
		cert := verifiedCert(t, role)
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	}
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}

func TestOperatorInspectionRequiresBothRoleAndAgencyCredential(t *testing.T) {
	f := fixtureFor(t)
	ctx := context.Background()
	request, err := f.store.CreateRequest(ctx, "alice", "alice-key")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.Enroll(ctx, "bob", "active"); err != nil {
		t.Fatal(err)
	}
	body := map[string]string{"subject": "alice"}
	for _, role := range []string{"", "cax", "agency-a", "agency-b"} {
		w := inspectPost(t, f, body, role, f.opts.OperatorToken)
		if w.Code != 403 || strings.Contains(w.Body.String(), request.Id) {
			t.Fatal("citizen or agency credentials exposed operator inspection")
		}
	}
	if w := inspectPost(t, f, body, "operator", strings.Repeat("b", 32)); w.Code != 403 {
		t.Fatal("other agency operator token inspected this account")
	}
	w := inspectPost(t, f, body, "operator", f.opts.OperatorToken)
	if w.Code != 200 {
		t.Fatalf("inspect=%d %s", w.Code, w.Body.String())
	}
	var result agency.Inspection
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Requests) != 1 || result.Requests[0].Id != request.Id || result.Grant.State != "unconnected" || len(result.Audit) != 1 || len(w.Body.Bytes()) > 65536 || strings.Contains(w.Body.String(), "alice") || strings.Contains(w.Body.String(), "bob") {
		t.Fatal("operator inspection crossed identity or output boundaries")
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("operator account inspection can be cached")
	}
	if w = inspectPost(t, f, map[string]string{"subject": "missing"}, "operator", f.opts.OperatorToken); w.Code != 404 {
		t.Fatal("missing account was enrolled or disclosed")
	}
	if w = inspectPost(t, f, map[string]string{"subject": "alice", "state": "active"}, "operator", f.opts.OperatorToken); w.Code != 400 {
		t.Fatal("inspection accepted mutation fields")
	}
	if err = f.store.MigrateSubject(ctx, "reviewer-a", "alice", "alice-v2"); err != nil {
		t.Fatal(err)
	}
	if w = inspectPost(t, f, body, "operator", f.opts.OperatorToken); w.Code != 404 {
		t.Fatal("retired alias retained inspection access")
	}
	if w = inspectPost(t, f, map[string]string{"subject": "alice-v2"}, "operator", f.opts.OperatorToken); w.Code != 200 {
		t.Fatal("current migrated alias lost inspection")
	}
	f.store.Close()
	if w = inspectPost(t, f, map[string]string{"subject": "alice-v2"}, "operator", f.opts.OperatorToken); w.Code != 503 {
		t.Fatal("unavailable agency inspection claimed success")
	}
}
