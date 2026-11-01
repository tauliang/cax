package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

// This deliberately nonconformant adapter authenticates real mTLS assertions and
// replay IDs, but ignores unknown JSON fields, body size and trailing JSON. It
// proves the kit detects those defects rather than unrelated required-field or
// syntax failures. It is a test double for these boundaries, not a reference engine.
type laxAdapter struct {
	unknownMetadata atomic.Bool
	privateReply    atomic.Bool
	mu              sync.Mutex
	seen            map[string]bool
	accepted        map[string]int
}

func signedBoundaryFixture(t *testing.T) (Config, *runner, *laxAdapter) {
	t.Helper()
	root := t.TempDir()
	pki := filepath.Join(root, "pki")
	if e := transport.Provision(pki); e != nil {
		t.Fatal(e)
	}
	agencyKeys, e := trust.NewKeys()
	if e != nil {
		t.Fatal(e)
	}
	gatewayKeys, e := trust.NewKeys()
	if e != nil {
		t.Fatal(e)
	}
	if e = trust.WriteKeys(filepath.Join(root, "gateway"), gatewayKeys); e != nil {
		t.Fatal(e)
	}
	c := Config{Version: "1.0.0", Profile: "reference", Provider: "synthetic", Agency: "agency-a", Service: "reference", PKI: pki, GatewayKeys: filepath.Join(root, "gateway"), Signing: jose.JSONWebKey{Key: &agencyKeys.Signing.PublicKey}, Encryption: jose.JSONWebKey{Key: &agencyKeys.Encryption.PublicKey}, OperatorToken: token(), RunID: token(), Required: Required}
	fixture := &laxAdapter{seen: map[string]bool{}, accepted: map[string]int{}}
	agencyID, e := transport.LoadIdentity(pki, c.Agency)
	if e != nil {
		t.Fatal(e)
	}
	server := serve(agencyID, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		thumb, e := transport.Caller(req, "cax")
		if e != nil {
			transport.Error(w, 403, "forbidden", "Not authorized.")
			return
		}
		if req.Method == "GET" && req.URL.Path == "/.well-known/cax-adapter" {
			m := Metadata{Version: "1.0.0", Agency: c.Agency, Service: c.Service, Endpoint: c.Endpoint, Versions: []string{"v1", "v2"}, Capabilities: Required, ExpiresAt: time.Now().Add(time.Minute)}
			raw, _ := json.Marshal(m)
			var fields map[string]any
			json.Unmarshal(raw, &fields)
			if fixture.unknownMetadata.Load() {
				fields["undeclared_metadata"] = "private-canary"
			}
			signed, e := trust.Sign(fields, agencyKeys.Signing, "cax-adapter-metadata+jws")
			if e != nil {
				http.Error(w, "fixture failure", 503)
				return
			}
			transport.JSON(w, 200, federation.Envelope{Payload: signed})
			return
		}
		if req.Method != "POST" || (req.URL.Path != "/federation/v2/authorize" && req.URL.Path != "/federation/v2/access-status:batch") {
			http.Error(w, "unsupported fixture operation", 503)
			return
		}
		body, e := io.ReadAll(req.Body)
		if e != nil {
			http.Error(w, "fixture read failure", 503)
			return
		}
		// Deliberately permissive decode and unlimited read: these are the defects
		// that the production kit must report, not desirable adapter behavior.
		decoder := json.NewDecoder(bytes.NewReader(body))
		var in federation.AgencyRequest
		if decoder.Decode(&in) != nil || in.Action != "status" || in.ServiceId != c.Service || len(in.Nonce) < 32 || in.Assertion == "" {
			transport.Error(w, 400, "invalid_request", "Invalid request.")
			return
		}
		claims, e := trust.Open(in.Assertion, agencyKeys.Encryption, &gatewayKeys.Signing.PublicKey, trust.Expect{CSPID: c.Provider, Issuer: federation.GatewayIssuer, Audience: c.Agency, ServiceID: c.Service, Action: "status", Purpose: "status", Nonce: in.Nonce, CallerThumbprint: thumb, Now: time.Now()})
		if e != nil {
			transport.Error(w, 403, "forbidden", "Not authorized.")
			return
		}
		fixture.mu.Lock()
		if fixture.seen[claims.ID] {
			fixture.mu.Unlock()
			transport.Error(w, 403, "forbidden", "Not authorized.")
			return
		}
		fixture.seen[claims.ID] = true
		if bytes.Contains(body, []byte(`"unexpected"`)) {
			fixture.accepted["unknown-field"]++
		}
		if len(body) > 65536 {
			fixture.accepted["oversized-json"]++
		}
		var second any
		if decoder.Decode(&second) == nil {
			fixture.accepted["trailing-json"]++
		}
		fixture.mu.Unlock()
		now := time.Now().UTC()
		data, _ := json.Marshal(contracts.ServiceStatus{ServiceId: c.Service, State: contracts.ServiceStateUnconnected, Effect: contracts.EffectActionRequired, AllowedActions: []string{"view_status", "request_access"}, ReasonCode: "request_access", PolicyVersion: "fixture-v1", DecisionRef: token(), CheckedAt: now, ValidUntil: now.Add(time.Minute)})
		response := federation.Response{Issuer: c.Agency, Audience: federation.PortalAudience, Nonce: in.Nonce, ServiceID: c.Service, IssuedAt: now, ExpiresAt: now.Add(time.Minute), Data: data}
		raw, _ := json.Marshal(response)
		var fields map[string]any
		json.Unmarshal(raw, &fields)
		if fixture.privateReply.Load() {
			fields["upstream_subject"] = "private-canary"
		}
		signed, e := trust.Sign(fields, agencyKeys.Signing, "cax-agency-response+jws")
		if e != nil {
			http.Error(w, "fixture failure", 503)
			return
		}
		transport.JSON(w, 200, federation.Envelope{Payload: signed})
	}))
	t.Cleanup(server.Close)
	c.Endpoint = server.URL
	c.ControlURL = server.URL
	caller, e := transport.LoadIdentity(pki, "cax")
	if e != nil {
		t.Fatal(e)
	}
	operator, e := transport.LoadIdentity(pki, "operator")
	if e != nil {
		t.Fatal(e)
	}
	client := caller.Client(c.Agency)
	opClient := operator.Client(c.Agency)
	t.Cleanup(client.CloseIdleConnections)
	t.Cleanup(opClient.CloseIdleConnections)
	r := &runner{ctx: context.Background(), c: c, client: client, operator: opClient, gateway: gatewayKeys, encryption: &agencyKeys.Encryption.PublicKey, signing: &agencyKeys.Signing.PublicKey, thumb: trust.Thumbprint(caller.Certificate.Leaf), report: Report{Passed: true}}
	return c, r, fixture
}
func caseStatus(t *testing.T, report Report, name string) string {
	t.Helper()
	for _, c := range report.Cases {
		if c.Name == name {
			return c.Status
		}
	}
	t.Fatalf("missing case %s", name)
	return ""
}

func TestSignedMetadataRejectsAuthenticatedUnknownFields(t *testing.T) {
	c, _, fixture := signedBoundaryFixture(t)
	if caseStatus(t, Run(context.Background(), c), "signed-metadata-negotiation") != "pass" {
		t.Fatal("otherwise-valid signed metadata baseline failed")
	}
	fixture.unknownMetadata.Store(true)
	report := Run(context.Background(), c)
	if caseStatus(t, report, "signed-metadata-negotiation") != "fail" {
		t.Fatal("correctly signed metadata with unknown field accepted")
	}
}
func TestSignedResponseRejectsAuthenticatedPrivateFields(t *testing.T) {
	_, r, fixture := signedBoundaryFixture(t)
	code, _, e := r.request("/federation/v2/authorize", token(), "status", nil, nil)
	if e != nil || code != 200 {
		t.Fatal("otherwise-valid authenticated signed reply baseline failed")
	}
	fixture.privateReply.Store(true)
	code, _, e = r.request("/federation/v2/authorize", token(), "status", nil, nil)
	if code != 200 || e == nil {
		t.Fatal("correctly signed reply with private unknown field accepted")
	}
}
func TestPayloadNegativesDetectPermissiveAuthenticatedAdapter(t *testing.T) {
	_, r, fixture := signedBoundaryFixture(t)
	code, _, e := r.request("/federation/v2/authorize", token(), "status", nil, nil)
	if e != nil || code != 200 {
		t.Fatal("valid authenticated adapter baseline failed")
	}
	r.security()
	for _, name := range []string{"unknown-field", "oversized-json", "trailing-json"} {
		if caseStatus(t, r.report, name) != "fail" {
			t.Errorf("kit falsely passed %s against permissive authenticated adapter", name)
		}
		fixture.mu.Lock()
		accepted := fixture.accepted[name]
		fixture.mu.Unlock()
		if accepted != 1 {
			t.Errorf("%s mutation did not reach authenticated success exactly once", name)
		}
	}
}
