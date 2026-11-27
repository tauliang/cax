package agencyhttp

import (
	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/federation"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSyntheticProvenanceShownOnlyAfterAgencyAuthorization(t *testing.T) {
	f := fixtureFor(t, agency.Options{CSPID: "synthetic", AllowSyntheticEvidence: true, MinAAL: 2})
	f.opts.CSPID = "synthetic"
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	proof := federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &now, VerifiedAt: &now}
	token := randomToken()
	if err = f.server.sessions.Put(token, browserSession{Subject: "alice-secret", SessionID: "session-opaque", Proof: proof}); err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: f.server.sessionCookie, Value: token}
	w := resource(f, cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Agency policy decision: allow") || !strings.Contains(w.Body.String(), "synthetic:fixture") || !strings.Contains(w.Body.String(), "synthetic-validated-v1") {
		t.Fatalf("missing agency-only provenance: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "alice-secret") || strings.Contains(w.Body.String(), "auth_time") {
		t.Fatal("identity/freshness disclosed")
	}
	f.active.Store(false)
	w = resource(f, cookie)
	if w.Code != 403 || strings.Contains(w.Body.String(), "synthetic:fixture") {
		t.Fatal("unauthorized provenance visible")
	}
}
