package agencyhttp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/logingov"
)

func scenarioProject(profile string) deployment.LocalProject {
	hash := sha256.Sum256([]byte(strings.Repeat("a", 32)))
	controls := []string{"agency-decisions", "agency-events"}
	if profile == "fixture" {
		controls = append(controls, "business-clock", "fixture-accounts", "fixture-assurance", "agency-failure")
	}
	return deployment.LocalProject{Version: "1.0.0", Kind: "local-synthetic-project", Root: "/private/tmp/test", Project: "test-project", Profile: profile, RunID: strings.Repeat("a", 64), ConfigSHA256: strings.Repeat("b", 64), Controls: controls, OperatorHashes: map[string]string{"agency-a": hex.EncodeToString(hash[:])}, Resources: []deployment.LocalResource{}}
}
func TestScenarioProfileRejectsStagingAndRealClockEvidenceTrust(t *testing.T) {
	m := deployment.Manifest{Mode: "local", CSPID: "logingov", Upstream: &deployment.Upstream{Issuer: logingov.SandboxIssuer}}
	p := scenarioProject("logingov-real")
	control, err := NewScenarioControl(m, p, "agency-a", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"five-bundle-consent@1", "timed-grants@1", "stronger-fixture@1", "partial-failure@1", "system-clock@1", "gateway-key@1"} {
		if _, err := control.Plan(name); err == nil {
			t.Fatal("real profile allowed", name)
		}
	}
	for _, name := range []string{"governance@1", "events@1"} {
		if _, err := control.Plan(name); err != nil {
			t.Fatal(name, err)
		}
	}
	m.Mode = "staging"
	if _, err := NewScenarioControl(m, p, "agency-a", strings.Repeat("a", 32)); err == nil {
		t.Fatal("staging controls enabled")
	}
	m.Mode = "local"
	if _, err := NewScenarioControl(m, scenarioProject("fixture"), "agency-a", strings.Repeat("a", 32)); err == nil {
		t.Fatal("fixture marker accepted actual issuer")
	}
	if _, err := NewScenarioControl(m, p, "agency-b", strings.Repeat("a", 32)); err == nil {
		t.Fatal("cross agency token")
	}
}
func TestScenarioBusinessClockIsBoundedAndSecurityClockUnchanged(t *testing.T) {
	m := deployment.Manifest{Mode: "local", CSPID: "synthetic", SyntheticProfile: "synthetic-validated-v1", SyntheticIssuer: "http://127.0.0.1:8089/synthetic"}
	c, err := NewScenarioControl(m, scenarioProject("fixture"), "agency-a", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if err = c.apply(nil, ScenarioInput{Version: "1.0.0", Name: "timed-grants@1", Action: "advance", Seconds: 3600}); err != nil {
		t.Fatal(err)
	}
	if d := c.BusinessNow().Sub(before); d < time.Hour || d > time.Hour+time.Second {
		t.Fatal(d)
	}
	if time.Since(before) > time.Second {
		t.Fatal("security clock changed")
	}
	for _, seconds := range []int64{-1, 86401} {
		if c.apply(nil, ScenarioInput{Version: "1.0.0", Name: "timed-grants@1", Action: "advance", Seconds: seconds}) == nil {
			t.Fatal("unbounded offset")
		}
	}
	if c.apply(nil, ScenarioInput{Version: "1.0.0", Name: "stronger-fixture@1", Action: "select", FixtureIssuer: logingov.SandboxIssuer}) == nil {
		t.Fatal("real issuer evidence control")
	}
	if err = c.apply(nil, ScenarioInput{Version: "1.0.0", Name: "stronger-fixture@1", Action: "select", FixtureIssuer: m.SyntheticIssuer}); err != nil {
		t.Fatal(err)
	}
}

func TestFixtureClockAdvanceAndResetDoNotChangeRegisteredProfileClock(t *testing.T) {
	token := strings.Repeat("a", 32)
	registered := deployment.Manifest{Mode: "local", CSPID: "logingov", Upstream: &deployment.Upstream{Issuer: logingov.SandboxIssuer}}
	realClock, err := NewScenarioControl(registered, scenarioProject("logingov-real"), "agency-a", token)
	if err != nil {
		t.Fatal(err)
	}
	fixture := deployment.Manifest{Mode: "local", CSPID: "synthetic", SyntheticProfile: "synthetic-validated-v1", SyntheticIssuer: "http://127.0.0.1:8089/synthetic"}
	fixtureClock, err := NewScenarioControl(fixture, scenarioProject("fixture"), "agency-a", token)
	if err != nil {
		t.Fatal(err)
	}
	for _, seconds := range []int64{3600, 0} {
		request := ScenarioInput{Version: "1.0.0", Name: "timed-grants@1", Action: "advance", Seconds: seconds}
		if err := realClock.apply(nil, request); err == nil {
			t.Fatal("registered profile accepted a synthetic clock change")
		}
		if err := fixtureClock.apply(nil, request); err != nil {
			t.Fatal(err)
		}
		if fixtureClock.Snapshot()["business_offset_seconds"] != seconds || realClock.Snapshot()["business_offset_seconds"] != int64(0) {
			t.Fatal("fixture clock adjustment changed the registered profile")
		}
	}
}
func TestScenarioHandlerRequiresOperatorMTLSAndTokenAndStrictBody(t *testing.T) {
	m := deployment.Manifest{Mode: "local", CSPID: "synthetic", SyntheticProfile: "synthetic-validated-v1", SyntheticIssuer: "http://127.0.0.1:8089/synthetic"}
	c, err := NewScenarioControl(m, scenarioProject("fixture"), "agency-a", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	handler := c.Handler(nil)
	for _, body := range []string{`{"version":"1.0.0","name":"timed-grants@1","action":"advance","seconds":3600}`, `{}`} {
		r := httptest.NewRequest("POST", "/operator/scenarios/v1/apply", bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+strings.Repeat("a", 32))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatal(w.Code)
		}
	}
	raw, _ := json.Marshal(c.Snapshot())
	if strings.Contains(string(raw), strings.Repeat("a", 32)) || strings.Contains(string(raw), "subject") {
		t.Fatal("unsafe inspection")
	}
}

func TestActualProviderRuntimeCannotUseLegacyFixtureEnrollment(t *testing.T) {
	f := fixtureFor(t)
	opts := f.opts
	opts.RejectFixtureEnrollment = true
	server, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/operator/enroll", strings.NewReader(`{"subject":"unknown-actual-account","state":"active"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+opts.OperatorToken)
	cert := verifiedCert(t, "operator")
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("legacy enrollment admitted", w.Code)
	}
	if _, err = f.store.Inspect(context.Background(), "unknown-actual-account"); !errors.Is(err, agency.ErrNotFound) {
		t.Fatal("unknown actual account was created", err)
	}
}

func scenarioInvoke(t *testing.T, h http.Handler, method, path, body, role, token string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if role != "" {
		cert := verifiedCert(t, role)
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestScenarioAuthenticatedWorkflowAndStrictUnion(t *testing.T) {
	ctx := context.Background()
	f := fixtureFor(t, agency.Options{AgencyID: "agency-a"})
	m := deployment.Manifest{Mode: "local", CSPID: "synthetic", SyntheticProfile: "synthetic-validated-v1", SyntheticIssuer: "http://127.0.0.1:8089/synthetic"}
	c, err := NewScenarioControl(m, scenarioProject("fixture"), "agency-a", f.opts.OperatorToken)
	if err != nil {
		t.Fatal(err)
	}
	h := c.Handler(f.store)
	for _, tc := range []struct {
		method, path, body, role, token string
		status                          int
	}{
		{"GET", "/operator/scenarios/v1/inspect", "", "operator", f.opts.OperatorToken, 200},
		{"GET", "/operator/scenarios/v1/plan?name=governance@1", "", "operator", f.opts.OperatorToken, 200},
		{"GET", "/operator/scenarios/v1/plan?name=unknown@1", "", "operator", f.opts.OperatorToken, 400},
		{"GET", "/operator/scenarios/v1/unknown", "", "operator", f.opts.OperatorToken, 404},
		{"GET", "/operator/scenarios/v1/inspect", "", "cax", f.opts.OperatorToken, 403},
		{"GET", "/operator/scenarios/v1/inspect", "", "operator", strings.Repeat("b", 32), 403},
		{"POST", "/operator/scenarios/v1/apply", `{"version":"1.0.0","name":"events@1","action":"hold","seconds":0}`, "operator", f.opts.OperatorToken, 400},
		{"POST", "/operator/scenarios/v1/apply", `{"version":"1.0.0","name":"events@1","action":"hold","subject":""}`, "operator", f.opts.OperatorToken, 400},
		{"POST", "/operator/scenarios/v1/apply", `{"version":"1.0.0","name":"events@1","action":"hold","unknown":true}`, "operator", f.opts.OperatorToken, 400},
		{"POST", "/operator/scenarios/v1/apply", `{} {}`, "operator", f.opts.OperatorToken, 400},
	} {
		if w := scenarioInvoke(t, h, tc.method, tc.path, tc.body, tc.role, tc.token); w.Code != tc.status {
			t.Fatalf("%s %s: %d want %d", tc.method, tc.path, w.Code, tc.status)
		}
	}
	if err = c.apply(ctx, ScenarioInput{Version: "1.0.0", Name: "five-bundle-consent@1", Action: "prepare-fixture", Subject: "scenario-owner"}); err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(ctx, "scenario-owner", "scenario-request-key-0001")
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"deny", "approve"} {
		in := ScenarioInput{Version: "1.0.0", Name: "governance@1", Action: action, RequestID: req.Id, ExpectedVersion: 1, IdempotencyKey: "scenario-decision-key-" + action}
		raw, _ := json.Marshal(in)
		w := scenarioInvoke(t, h, "POST", "/operator/scenarios/v1/apply", string(raw), "operator", f.opts.OperatorToken)
		if action == "deny" && w.Code != 200 || action == "approve" && w.Code != 409 {
			t.Fatal(action, w.Code)
		}
	}
	missing := ScenarioInput{Version: "1.0.0", Name: "governance@1", Action: "approve", RequestID: "unknown-request-0000", ExpectedVersion: 1, IdempotencyKey: "unknown-decision-key-0001"}
	if err = c.apply(ctx, missing); !errors.Is(err, agency.ErrNotFound) {
		t.Fatal(err)
	}
	for _, name := range []string{"events@1", "partial-failure@1"} {
		plan, _ := c.Plan(name)
		for _, action := range plan.Actions {
			if err = c.apply(ctx, ScenarioInput{Version: "1.0.0", Name: name, Action: action}); err != nil {
				t.Fatal(err)
			}
		}
	}
	c.unavailable.Store(true)
	wrapped := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	if w := scenarioInvoke(t, wrapped, "POST", "/federation/v2/authorize", "", "", ""); w.Code != 503 {
		t.Fatal(w.Code)
	}
	if w := scenarioInvoke(t, wrapped, "GET", "/healthz", "", "", ""); w.Code != 204 {
		t.Fatal(w.Code)
	}
}

func TestScenarioDeliveryHoldAndReplayUseRealHTTPWithOriginalDeadline(t *testing.T) {
	var bodies []string
	var bodyMu sync.Mutex
	count := func() int { bodyMu.Lock(); defer bodyMu.Unlock(); return len(bodies) }
	equal := func() bool { bodyMu.Lock(); defer bodyMu.Unlock(); return len(bodies) == 2 && bodies[0] == bodies[1] }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodyMu.Lock()
		bodies = append(bodies, string(raw))
		bodyMu.Unlock()
		w.WriteHeader(204)
	}))
	defer server.Close()
	m := deployment.Manifest{Mode: "local", CSPID: "synthetic", SyntheticProfile: "synthetic-validated-v1"}
	c, err := NewScenarioControl(m, scenarioProject("fixture"), "agency-a", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: c.DeliveryTransport(http.DefaultTransport)}
	invoke := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "POST", server.URL, strings.NewReader("unchanged-signed-event"))
		res, err := client.Do(req)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	c.eventMode.Store(1)
	if invoke() == nil || count() != 0 || c.held.Load() != 1 {
		t.Fatal("hold was acknowledged or reached receiver")
	}
	c.eventMode.Store(2)
	if invoke() != nil || !equal() || c.replayed.Load() != 1 {
		t.Fatal("exact signed replay not delivered")
	}
	c.eventMode.Store(0)
	if invoke() != nil || count() != 3 {
		t.Fatal("restore failed")
	}
}
