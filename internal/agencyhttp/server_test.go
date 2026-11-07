package agencyhttp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transient"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

var testAdminDSN string

// Tests own one ephemeral cluster and a separate database/role per store.
func TestMain(m *testing.M) {
	testAdminDSN = os.Getenv("CAX_TEST_DATABASE_URL")
	if testAdminDSN != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "cax-agency-pg-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	data := filepath.Join(dir, "data")
	run := func(name string, args ...string) error {
		b, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w: %s", name, err, b)
		}
		return nil
	}
	if err = run("initdb", "-D", data, "--no-locale", "-E", "UTF8", "--auth=trust"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if err = run("pg_ctl", "-D", data, "-l", filepath.Join(dir, "postgres.log"), "-o", fmt.Sprintf("-h 127.0.0.1 -p %d -k %s -F", port, dir), "-w", "start"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	testAdminDSN = fmt.Sprintf("postgres://%s@127.0.0.1:%d/postgres?sslmode=disable", os.Getenv("USER"), port)
	code := m.Run()
	if err := run("pg_ctl", "-D", data, "-m", "immediate", "-w", "stop"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

type fixture struct {
	server  *Server
	store   *agency.Store
	opts    Options
	gateway trust.Keys
	caller  *x509.Certificate
	active  atomic.Bool
	clock   atomic.Int64
	calls   atomic.Int64
}

func fixtureFor(t *testing.T, overrides ...agency.Options) *fixture {
	t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("agencyhttp_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		admin.Close(ctx)
	})
	u, err := url.Parse(testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	opts := agency.Options{}
	if len(overrides) > 0 {
		opts = overrides[0]
	}
	st, err := agency.NewStoreWithOptions(ctx, u.String(), "demo-a", opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err = st.Enroll(ctx, "alice-secret", "active"); err != nil {
		t.Fatal(err)
	}
	a, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	g, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{store: st, gateway: g, caller: verifiedCert(t, "cax")}
	f.active.Store(true)
	f.clock.Store(time.Now().Unix())
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.URL.Path != "/internal/v1/context-status" || r.Method != "POST" {
			t.Errorf("unexpected gateway request %s %s", r.Method, r.URL.Path)
		}
		var input federation.AgencySessionRequest
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if err := d.Decode(&input); err != nil || input.SessionID != "session-opaque" {
			t.Errorf("invalid gateway lookup: %+v %v", input, err)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(federation.ContextStatus{Active: f.active.Load()})
	}))
	t.Cleanup(gateway.Close)
	f.opts = Options{Store: st, ID: "agency-a", ServiceID: "demo-a", PublicURL: "https://agency-a.example", PortalURL: "https://portal.example", GatewayURL: gateway.URL, Keys: a, GatewaySigning: &g.Signing.PublicKey, GatewayClient: gateway.Client(), OperatorToken: strings.Repeat("a", 32), Now: func() time.Time { return time.Unix(f.clock.Load(), 0).UTC() }}
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func verifiedCert(t *testing.T, role string) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	uri, _ := url.Parse("spiffe://cax/local/" + role)
	template := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: role}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, URIs: []*url.URL{uri}}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	if _, err = cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatal(err)
	}
	return cert
}

func (f *fixture) assertion(t *testing.T, subject, action string, mutate func(*trust.Assertion)) federation.AgencyRequest {
	t.Helper()
	now := f.opts.Now()
	purpose := action
	if action == "status" || action == "read_request" || action == "view_status" {
		purpose = "status"
	}
	a := trust.Assertion{Claims: jwt.Claims{Issuer: federation.GatewayIssuer, Subject: subject, Audience: jwt.Audience{f.opts.ID}, IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(time.Minute)), ID: randomToken()}, CSPID: "idme", AgencyID: f.opts.ID, ServiceID: f.opts.ServiceID, Action: action, Purpose: purpose, Nonce: randomToken(), SessionID: "session-opaque", Confirmation: trust.Confirmation{Thumbprint: trust.Thumbprint(f.caller)}}
	if mutate != nil {
		mutate(&a)
	}
	token, err := trust.Seal(a, f.gateway.Signing, &f.opts.Keys.Encryption.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return federation.AgencyRequest{Action: action, Assertion: token, Nonce: a.Nonce, ServiceId: f.opts.ServiceID}
}

func (f *fixture) post(t *testing.T, path string, value any, cert *x509.Certificate) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", f.opts.PublicURL+path, bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	if cert != nil {
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	}
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}

func (f *fixture) reply(t *testing.T, w *httptest.ResponseRecorder, nonce string, dst any) {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var envelope federation.Envelope
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	var reply federation.Response
	if err := trust.Verify(envelope.Payload, &f.opts.Keys.Signing.PublicKey, "cax-agency-response+jws", &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Issuer != f.opts.ID || reply.Audience != "cax" || reply.Nonce != nonce || reply.ServiceID != f.opts.ServiceID || reply.ExpiresAt.After(reply.IssuedAt.Add(120*time.Second)) {
		t.Fatalf("uncorrelated reply: %+v", reply)
	}
	if bytes.Contains(reply.Data, []byte("alice-secret")) {
		t.Fatal("subject leaked to portal")
	}
	if err := json.Unmarshal(reply.Data, dst); err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestFederationStatusRequiresBoundProofAndRejectsReplay(t *testing.T) {
	f := fixtureFor(t)
	req := f.assertion(t, "alice-secret", "status", nil)
	for _, role := range []string{"", "gateway", "operator"} {
		var cert *x509.Certificate
		if role != "" {
			cert = verifiedCert(t, role)
		}
		w := f.post(t, "/federation/v1/access-status:batch", req, cert)
		if w.Code != 403 {
			t.Fatalf("role %q admitted: %d", role, w.Code)
		}
	}
	var status contracts.ServiceStatus
	f.reply(t, f.post(t, "/federation/v1/access-status:batch", req, f.caller), req.Nonce, &status)
	if status.State != "active" || status.Effect != "allow" {
		t.Fatalf("status %+v", status)
	}
	if w := f.post(t, "/federation/v1/access-status:batch", req, f.caller); w.Code != 403 {
		t.Fatalf("replay admitted: %d", w.Code)
	}
	for _, change := range []func(*trust.Assertion){func(a *trust.Assertion) { a.AgencyID = "agency-b"; a.Audience = jwt.Audience{"agency-b"} }, func(a *trust.Assertion) { a.Action = "launch" }, func(a *trust.Assertion) { a.Purpose = "launch" }, func(a *trust.Assertion) { a.Confirmation.Thumbprint = trust.Thumbprint(verifiedCert(t, "other")) }} {
		req = f.assertion(t, "alice-secret", "status", change)
		if w := f.post(t, "/federation/v1/access-status:batch", req, f.caller); w.Code != 403 {
			t.Fatalf("scope substitution admitted: %d %s", w.Code, w.Body)
		}
	}
	f.active.Store(false)
	req = f.assertion(t, "alice-secret", "status", nil)
	if w := f.post(t, "/federation/v1/access-status:batch", req, f.caller); w.Code != 403 {
		t.Fatalf("logged-out context admitted: %d", w.Code)
	}
}

func TestRequestRoutesEnforceOwnershipConfirmationAndScope(t *testing.T) {
	f := fixtureFor(t)
	req := f.assertion(t, "bob-secret", "request_access", nil)
	req.Confirmed = ptr(true)
	req.IdempotencyKey = ptr(strings.Repeat("k", 16))
	var created contracts.AccessRequest
	f.reply(t, f.post(t, "/federation/v1/access-requests", req, f.caller), req.Nonce, &created)
	read := f.assertion(t, "bob-secret", "read_request", nil)
	read.RequestId = &created.Id
	var found contracts.AccessRequest
	f.reply(t, f.post(t, "/federation/v1/access-requests/"+created.Id, read, f.caller), read.Nonce, &found)
	if found.Id != created.Id {
		t.Fatal("wrong request")
	}
	for _, action := range []string{"read_request", "cancel_request"} {
		r := f.assertion(t, "mallory-secret", action, nil)
		r.RequestId = &created.Id
		path := "/federation/v1/access-requests/" + created.Id
		if action == "cancel_request" {
			path += "/cancel"
		}
		if w := f.post(t, path, r, f.caller); w.Code != 404 {
			t.Fatalf("cross-user %s: %d", action, w.Code)
		}
	}
	cancel := f.assertion(t, "bob-secret", "cancel_request", nil)
	cancel.RequestId = &created.Id
	var cancelled contracts.AccessRequest
	f.reply(t, f.post(t, "/federation/v1/access-requests/"+created.Id+"/cancel", cancel, f.caller), cancel.Nonce, &cancelled)
	if cancelled.State != "cancelled" {
		t.Fatalf("not cancelled: %+v", cancelled)
	}
	bad := f.assertion(t, "other", "request_access", nil)
	bad.IdempotencyKey = ptr("short")
	bad.Confirmed = ptr(true)
	if w := f.post(t, "/federation/v1/access-requests", bad, f.caller); w.Code != 400 {
		t.Fatalf("short key: %d", w.Code)
	}
	bad = f.assertion(t, "other", "request_access", nil)
	bad.IdempotencyKey = ptr(strings.Repeat("k", 16))
	if w := f.post(t, "/federation/v1/access-requests", bad, f.caller); w.Code != 400 {
		t.Fatalf("unconfirmed: %d", w.Code)
	}
	read = f.assertion(t, "bob-secret", "read_request", nil)
	read.RequestId = ptr("wrong-request-id-000")
	if w := f.post(t, "/federation/v1/access-requests/"+created.Id, read, f.caller); w.Code != 400 {
		t.Fatalf("path/body mismatch: %d", w.Code)
	}
	operator := f.assertion(t, "alice-secret", "approve", nil)
	if w := f.post(t, "/federation/v1/authorize", operator, f.caller); w.Code != 400 {
		t.Fatalf("operator action through cax: %d", w.Code)
	}
}

func TestOperatorRequiresBothAgencyTokenAndRole(t *testing.T) {
	f := fixtureFor(t)
	body := map[string]string{"subject": "fixture-person", "state": "active"}
	for _, role := range []string{"", "cax", "operator"} {
		var cert *x509.Certificate
		if role != "" {
			cert = verifiedCert(t, role)
		}
		if w := f.post(t, "/operator/enroll", body, cert); w.Code != 403 {
			t.Fatalf("missing token role %s: %d", role, w.Code)
		}
	}
	invoke := func(path string, value any, role, token string) *httptest.ResponseRecorder {
		data, _ := json.Marshal(value)
		r := httptest.NewRequest("POST", f.opts.PublicURL+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		cert := verifiedCert(t, role)
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		return w
	}
	if w := invoke("/operator/enroll", body, "cax", f.opts.OperatorToken); w.Code != 403 {
		t.Fatalf("citizen operator credentials admitted: %d", w.Code)
	}
	if w := invoke("/operator/enroll", body, "operator", strings.Repeat("b", 32)); w.Code != 403 {
		t.Fatalf("other agency token admitted: %d", w.Code)
	}
	if w := invoke("/operator/enroll", body, "operator", f.opts.OperatorToken); w.Code != 200 {
		t.Fatalf("enroll: %d %s", w.Code, w.Body)
	}
	r, err := f.store.CreateRequest(context.Background(), "bob", "k")
	if err != nil {
		t.Fatal(err)
	}
	if w := invoke("/operator/review", map[string]any{"request_id": r.Id, "decision": "approve", "operator": "reviewer-a"}, "operator", f.opts.OperatorToken); w.Code != http.StatusConflict {
		t.Fatalf("review without preconditions: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		path  string
		value any
	}{
		{"/operator/review", map[string]any{"request_id": r.Id, "decision": "approve", "operator": "reviewer-a", "expected_version": 1, "idempotency_key": "review-key-123456"}},
		{"/operator/grant", map[string]any{"subject": "bob", "state": "suspended", "operator": "reviewer-a", "expected_version": 2, "idempotency_key": "grant-key-123456"}},
		{"/operator/migrate", map[string]string{"old_subject": "bob", "new_subject": "bob-v2", "operator": "reviewer-a"}},
	} {
		if w := invoke(tc.path, tc.value, "operator", f.opts.OperatorToken); w.Code != 200 {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body)
		}
	}
	w := invoke("/operator/review", map[string]any{"request_id": r.Id, "decision": "deny", "operator": "other-label", "expected_version": 1, "idempotency_key": "review-key-other-123"}, "operator", f.opts.OperatorToken)
	var current agency.VersionedRequest
	if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &current) != nil || current.State != "approved" || current.Version != 2 {
		t.Fatalf("conflict lacks authoritative state: %d %s", w.Code, w.Body)
	}
}

func TestBrowserBoundLaunchAndCurrentResourceAuthorization(t *testing.T) {
	f := fixtureFor(t)
	state := strings.Repeat("s", 43)
	start := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(start, httptest.NewRequest("GET", f.opts.PublicURL+"/launch/start?state="+state, nil))
	if start.Code != 302 {
		t.Fatalf("launch start: %d %s", start.Code, start.Body)
	}
	location, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Host != "portal.example" || location.Path != "/launch/complete" || location.Query().Get("service_id") != "demo-a" || location.Query().Get("state") != state {
		t.Fatalf("untrusted redirect: %s", location)
	}
	cookies := start.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("unsafe challenge cookie: %+v", cookies)
	}
	challenge := location.Query().Get("challenge")
	sum := sha256.Sum256([]byte(cookies[0].Value))
	if challenge != base64.RawURLEncoding.EncodeToString(sum[:]) {
		t.Fatal("challenge not bound to secret cookie")
	}
	launch := f.assertion(t, "alice-secret", "launch", nil)
	launch.Confirmed = ptr(true)
	launch.BrowserChallenge = &challenge
	var intent federation.LaunchResult
	f.reply(t, f.post(t, "/federation/v1/launch-intents", launch, f.caller), launch.Nonce, &intent)
	complete := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", f.opts.PublicURL+"/launch/complete?code="+intent.Intent, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		return w
	}
	if w := complete(nil); w.Code != 403 {
		t.Fatalf("other browser launch: %d", w.Code)
	}
	done := complete(cookies[0])
	if done.Code != 302 || done.Header().Get("Location") != "/resource" {
		t.Fatalf("complete launch: %d %s", done.Code, done.Body)
	}
	var session *http.Cookie
	for _, cookie := range done.Result().Cookies() {
		if cookie.Value != "" && cookie.Name != cookies[0].Name {
			session = cookie
		}
	}
	if session == nil || !session.HttpOnly || !session.Secure {
		t.Fatal("missing protected session")
	}
	if w := complete(cookies[0]); w.Code != 403 {
		t.Fatalf("intent replay: %d", w.Code)
	}
	resource := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", f.opts.PublicURL+"/resource", nil)
		r.AddCookie(session)
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		return w
	}
	if w := resource(); w.Code != 200 || !strings.Contains(w.Body.String(), "simulated") || strings.Contains(w.Body.String(), "alice-secret") {
		t.Fatalf("resource: %d %s", w.Code, w.Body)
	}
	f.active.Store(false)
	if w := resource(); w.Code != 403 {
		t.Fatalf("gateway logout did not invalidate agency session: %d", w.Code)
	}
	f.active.Store(true)
	inspection, _ := f.store.Inspect(context.Background(), "alice-secret")
	principal, _ := f.store.OperatorServicePrincipal(context.Background())
	if _, err = f.store.ReviewGrant(context.Background(), principal, inspection.AccountID, inspection.Grant.Version, "resource-revoke", agency.GrantDecision{Action: "revoke"}); err != nil {
		t.Fatal(err)
	}
	if w := resource(); w.Code != 403 {
		t.Fatalf("current revoked grant admitted: %d", w.Code)
	}
}

func TestOperatorRequiresBearerScheme(t *testing.T) {
	f := fixtureFor(t)
	cert := verifiedCert(t, "operator")
	body := `{"subject":"fixture","state":"active"}`
	for _, header := range []string{f.opts.OperatorToken, "Basic " + f.opts.OperatorToken, "bearer " + f.opts.OperatorToken} {
		r := httptest.NewRequest("POST", f.opts.PublicURL+"/operator/enroll", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", header)
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("non-bearer credential admitted: %d", w.Code)
		}
	}
}

func TestConfigurationRejectsUnsafeOrIncompleteBindings(t *testing.T) {
	f := fixtureFor(t)
	for _, change := range []func(*Options){
		func(o *Options) { o.Store = nil }, func(o *Options) { o.ID = "bad cookie" }, func(o *Options) { o.ServiceID = "" }, func(o *Options) { o.OperatorToken = "short" }, func(o *Options) { o.OperatorToken = " " + o.OperatorToken }, func(o *Options) { o.GatewayClient = nil },
		func(o *Options) { o.PublicURL = "https://user:password@agency.example" }, func(o *Options) { o.PublicURL = "https://agency.example/path" }, func(o *Options) { o.PublicURL = "https://agency.example?redirect=evil" }, func(o *Options) { o.PublicURL = "https://agency.example#fragment" }, func(o *Options) { o.PublicURL = "http://public.example" }, func(o *Options) { o.PublicURL = "file:///tmp/site" }, func(o *Options) { o.PublicURL = "%invalid" },
		func(o *Options) { o.Keys.Encryption = nil }, func(o *Options) { o.Keys.Signing = nil }, func(o *Options) { o.GatewaySigning = nil },
	} {
		o := f.opts
		change(&o)
		if server, err := New(o); err == nil || server != nil {
			t.Fatalf("invalid options accepted: %+v", o)
		}
	}
	o := f.opts
	o.Now = nil
	o.PublicURL = "http://agency-a.localhost:8082/"
	o.PortalURL = "http://cax.localhost:8080/"
	o.GatewayClient = &http.Client{}
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", o.PublicURL+"launch/start?state="+strings.Repeat("s", 32), nil))
	if w.Code != 302 || w.Result().Cookies()[0].Secure {
		t.Fatalf("local HTTP cookie: %d %+v", w.Code, w.Result().Cookies())
	}
}

func TestStrictJSONAndEndpointBindings(t *testing.T) {
	f := fixtureFor(t)
	for _, tc := range []struct {
		body, media string
		status      int
	}{
		{`{"unexpected":"private-subject"}`, "application/json", 400},
		{`{`, "application/json", 400},
		{`{} {}`, "application/json", 400},
		{`{"assertion":"` + strings.Repeat("x", 65536) + `"}`, "application/json", 400},
		{`{}`, "text/plain", 415},
	} {
		r := httptest.NewRequest("POST", f.opts.PublicURL+"/federation/v1/access-status:batch", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.media)
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{f.caller}, VerifiedChains: [][]*x509.Certificate{{f.caller}}}
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "private-subject") {
			t.Fatalf("strict JSON %d: %s", w.Code, w.Body)
		}
	}
	for _, change := range []func(*federation.AgencyRequest){func(r *federation.AgencyRequest) { r.ServiceId = "other" }, func(r *federation.AgencyRequest) { r.Action = "launch" }, func(r *federation.AgencyRequest) { r.Nonce = "short" }, func(r *federation.AgencyRequest) { r.Assertion = "" }} {
		req := f.assertion(t, "alice-secret", "status", nil)
		change(&req)
		if w := f.post(t, "/federation/v1/access-status:batch", req, f.caller); w.Code != 400 {
			t.Fatalf("request binding: %d", w.Code)
		}
	}
	for _, challenge := range []*string{nil, ptr("short"), ptr(strings.Repeat("a", 43))} {
		req := f.assertion(t, "alice-secret", "launch", nil)
		req.Confirmed = ptr(true)
		req.BrowserChallenge = challenge
		if w := f.post(t, "/federation/v1/launch-intents", req, f.caller); w.Code != 400 {
			t.Fatalf("invalid challenge: %d", w.Code)
		}
	}
	req := f.assertion(t, "alice-secret", "launch", nil)
	req.BrowserChallenge = ptr(challengeHash("valid"))
	if w := f.post(t, "/federation/v1/launch-intents", req, f.caller); w.Code != 400 {
		t.Fatalf("unconfirmed launch: %d", w.Code)
	}
	req = f.assertion(t, "alice-secret", "read_request", nil)
	if w := f.post(t, "/federation/v1/authorize", req, f.caller); w.Code != 400 {
		t.Fatalf("missing request target: %d", w.Code)
	}
	req = f.assertion(t, "alice-secret", "status", nil)
	f.clock.Add(60)
	if w := f.post(t, "/federation/v1/access-status:batch", req, f.caller); w.Code != 403 {
		t.Fatalf("expired assertion: %d", w.Code)
	}
}

func TestAuthorizeReturnsSignedCurrentDecisionAndOwnedRequestOnly(t *testing.T) {
	f := fixtureFor(t)
	for _, subject := range []string{"alice-secret", "unknown"} {
		req := f.assertion(t, subject, "launch", nil)
		var status contracts.ServiceStatus
		f.reply(t, f.post(t, "/federation/v1/authorize", req, f.caller), req.Nonce, &status)
		want := "allow"
		if subject == "unknown" {
			want = "deny"
		}
		if string(status.Effect) != want {
			t.Fatalf("launch current decision: %+v", status)
		}
	}
	r, err := f.store.CreateRequest(context.Background(), "bob", "k")
	if err != nil {
		t.Fatal(err)
	}
	req := f.assertion(t, "bob", "read_request", nil)
	req.RequestId = &r.Id
	var status contracts.ServiceStatus
	f.reply(t, f.post(t, "/federation/v1/authorize", req, f.caller), req.Nonce, &status)
	if status.Effect != "allow" {
		t.Fatalf("owner rejected: %+v", status)
	}
	req = f.assertion(t, "mallory", "read_request", nil)
	req.RequestId = &r.Id
	if w := f.post(t, "/federation/v1/authorize", req, f.caller); w.Code != 404 {
		t.Fatalf("authorize leaked other request: %d", w.Code)
	}
	req = f.assertion(t, "alice-secret", "request_access", nil)
	req.Confirmed = ptr(true)
	req.IdempotencyKey = ptr(strings.Repeat("k", 16))
	if w := f.post(t, "/federation/v1/access-requests", req, f.caller); w.Code != 409 {
		t.Fatalf("new active grant request: %d", w.Code)
	}
	req = f.assertion(t, "bob", "cancel_request", nil)
	req.RequestId = &r.Id
	req.IdempotencyKey = ptr("short")
	if w := f.post(t, "/federation/v1/access-requests/"+r.Id+"/cancel", req, f.caller); w.Code != 400 {
		t.Fatalf("cancel key bounds: %d", w.Code)
	}
	req = f.assertion(t, "bob", "cancel_request", nil)
	req.RequestId = &r.Id
	req.IdempotencyKey = ptr(strings.Repeat("c", 16))
	var cancelled contracts.AccessRequest
	f.reply(t, f.post(t, "/federation/v1/access-requests/"+r.Id+"/cancel", req, f.caller), req.Nonce, &cancelled)
	req = f.assertion(t, "unknown", "launch", nil)
	req.Confirmed = ptr(true)
	req.BrowserChallenge = ptr(challengeHash("secret"))
	if w := f.post(t, "/federation/v1/launch-intents", req, f.caller); w.Code != 403 {
		t.Fatalf("ungranted launch: %d", w.Code)
	}
}

func TestGatewayOutageAndInvalidResponsesBlockFederation(t *testing.T) {
	f := fixtureFor(t)
	for _, tc := range []struct {
		status int
		body   string
	}{
		{503, `{"active":true}`}, {200, `not-json`}, {200, `{"active":true,"subject":"private"}`}, {200, `{"active":true} {}`}, {200, strings.Repeat("x", 65537)},
	} {
		peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); w.Write([]byte(tc.body)) }))
		f.server.opts.GatewayURL = peer.URL
		req := f.assertion(t, "alice-secret", "status", nil)
		w := f.post(t, "/federation/v1/access-status:batch", req, f.caller)
		peer.Close()
		if w.Code != 503 || strings.Contains(w.Body.String(), "private") {
			t.Fatalf("invalid gateway reply admitted: %d %s", w.Code, w.Body)
		}
	}
	peer := httptest.NewServer(http.NotFoundHandler())
	peer.Close()
	f.server.opts.GatewayURL = peer.URL
	req := f.assertion(t, "alice-secret", "status", nil)
	if w := f.post(t, "/federation/v1/access-status:batch", req, f.caller); w.Code != 503 {
		t.Fatalf("gateway connection outage: %d", w.Code)
	}
}

func TestHealthAndStorageOutageRemainDistinctFromDenial(t *testing.T) {
	f := fixtureFor(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, httptest.NewRequest("GET", f.opts.PublicURL+path, nil))
		if w.Code != 200 {
			t.Fatalf("healthy %s: %d", path, w.Code)
		}
	}
	f.store.Close()
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, httptest.NewRequest("GET", f.opts.PublicURL+"/readyz", nil))
	if w.Code != 503 {
		t.Fatalf("DB failure readiness: %d", w.Code)
	}
	req := f.assertion(t, "alice-secret", "status", nil)
	var status contracts.ServiceStatus
	f.reply(t, f.post(t, "/federation/v1/access-status:batch", req, f.caller), req.Nonce, &status)
	if status.State != "unavailable" || status.Effect != "indeterminate" {
		t.Fatalf("outage shown as eligibility denial: %+v", status)
	}
	req = f.assertion(t, "unknown", "request_access", nil)
	req.Confirmed = ptr(true)
	req.IdempotencyKey = ptr(strings.Repeat("k", 16))
	if w = f.post(t, "/federation/v1/access-requests", req, f.caller); w.Code != 503 {
		t.Fatalf("DB mutation outage: %d", w.Code)
	}
}

func beginLaunch(t *testing.T, f *fixture) (*http.Cookie, federation.LaunchResult) {
	t.Helper()
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, httptest.NewRequest("GET", f.opts.PublicURL+"/launch/start?state="+randomToken(), nil))
	if w.Code != 302 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	target, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	req := f.assertion(t, "alice-secret", "launch", nil)
	req.Confirmed = ptr(true)
	req.BrowserChallenge = ptr(target.Query().Get("challenge"))
	var intent federation.LaunchResult
	f.reply(t, f.post(t, "/federation/v1/launch-intents", req, f.caller), req.Nonce, &intent)
	return w.Result().Cookies()[0], intent
}

func completeLaunch(f *fixture, cookie *http.Cookie, code string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", f.opts.PublicURL+"/launch/complete?code="+code, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}

func sessionFrom(t *testing.T, f *fixture, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	if w.Code != 302 {
		t.Fatalf("complete: %d %s", w.Code, w.Body)
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == f.server.sessionCookie {
			return cookie
		}
	}
	t.Fatal("missing session")
	return nil
}

func resource(f *fixture, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", f.opts.PublicURL+"/resource", nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}

func TestLaunchRejectsWrongChallengeExpiryAndLogout(t *testing.T) {
	f := fixtureFor(t)
	if w := resource(f, nil); w.Code != 403 {
		t.Fatalf("missing session: %d", w.Code)
	}
	if w := resource(f, &http.Cookie{Name: f.server.sessionCookie, Value: randomToken()}); w.Code != 403 {
		t.Fatalf("unknown session: %d", w.Code)
	}
	for _, state := range []string{"", strings.Repeat("x", 129), "//evil.example"} {
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, httptest.NewRequest("GET", f.opts.PublicURL+"/launch/start?state="+url.QueryEscape(state), nil))
		if w.Code != 400 {
			t.Fatalf("invalid launch state: %d", w.Code)
		}
	}
	firstCookie, firstIntent := beginLaunch(t, f)
	otherCookie, _ := beginLaunch(t, f)
	if w := completeLaunch(f, otherCookie, firstIntent.Intent); w.Code != 403 {
		t.Fatalf("wrong browser challenge: %d", w.Code)
	}
	wrong := *firstCookie
	wrong.Value = "malformed"
	if w := completeLaunch(f, &wrong, firstIntent.Intent); w.Code != 403 {
		t.Fatalf("malformed challenge cookie: %d", w.Code)
	}
	if w := completeLaunch(f, firstCookie, "short"); w.Code != 403 {
		t.Fatalf("malformed code: %d", w.Code)
	}
	f.clock.Add(30)
	if w := completeLaunch(f, firstCookie, firstIntent.Intent); w.Code != 403 {
		t.Fatalf("expired launch intent: %d", w.Code)
	}
	cookie, intent := beginLaunch(t, f)
	f.active.Store(false)
	if w := completeLaunch(f, cookie, intent.Intent); w.Code != 403 {
		t.Fatalf("logout between launch and redemption: %d", w.Code)
	}
}

func TestAgencySessionIdleAndAbsoluteExpiry(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		t.Run(fmt.Sprint(absolute), func(t *testing.T) {
			f := fixtureFor(t)
			challenge, intent := beginLaunch(t, f)
			session := sessionFrom(t, f, completeLaunch(f, challenge, intent.Intent))
			if absolute {
				for i := 0; i < 5; i++ {
					f.clock.Add(10 * 60)
					if w := resource(f, session); w.Code != 200 {
						t.Fatalf("valid session %d: %d", i, w.Code)
					}
				}
				f.clock.Add(10 * 60)
			} else {
				f.clock.Add(15 * 60)
			}
			if w := resource(f, session); w.Code != 403 {
				t.Fatalf("expired session admitted: %d", w.Code)
			}
		})
	}
}

// Real TLS handshakes must verify certificates, roles, and their assertion cnf.
func TestRealMutualTLSRolesAndGatewayIntrospection(t *testing.T) {
	f := fixtureFor(t)
	root := t.TempDir()
	if err := transport.Provision(root); err != nil {
		t.Fatal(err)
	}
	identities := map[string]transport.Identity{}
	for _, role := range []string{"cax", "gateway", "agency-a", "operator"} {
		identity, err := transport.LoadIdentity(root, role)
		if err != nil {
			t.Fatal(err)
		}
		identities[role] = identity
	}
	gatewayCalls := 0
	gateway := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := transport.Caller(r, "agency-a"); err != nil {
			t.Error("gateway introspection lacked agency client identity")
			w.WriteHeader(403)
			return
		}
		gatewayCalls++
		transport.JSON(w, 200, federation.ContextStatus{Active: true})
	}))
	gateway.TLS = identities["gateway"].ServerTLS()
	gateway.StartTLS()
	t.Cleanup(gateway.Close)
	opts := f.opts
	opts.GatewayURL = gateway.URL
	opts.GatewayClient = identities["agency-a"].Client("gateway")
	var err error
	f.server, err = New(opts)
	if err != nil {
		t.Fatal(err)
	}
	actual := httptest.NewUnstartedServer(f.server.Handler())
	actual.TLS = identities["agency-a"].ServerTLS()
	actual.StartTLS()
	t.Cleanup(actual.Close)
	f.caller = identities["cax"].Certificate.Leaf
	post := func(client *http.Client, req federation.AgencyRequest) int {
		data, _ := json.Marshal(req)
		r, err := http.NewRequest("POST", actual.URL+"/federation/v1/access-status:batch", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		return response.StatusCode
	}
	req := f.assertion(t, "alice-secret", "status", nil)
	if status := post(identities["gateway"].Client("agency-a"), req); status != 403 {
		t.Fatalf("wrong authenticated role: %d", status)
	}
	uncredentialed := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: identities["cax"].Roots, MinVersion: tls.VersionTLS13}}}
	if status := post(uncredentialed, req); status != 403 {
		t.Fatalf("missing client certificate: %d", status)
	}
	if status := post(identities["cax"].Client("agency-a"), req); status != 200 {
		t.Fatalf("valid mutual TLS request: %d", status)
	}
	if gatewayCalls != 1 {
		t.Fatalf("gateway introspection calls=%d", gatewayCalls)
	}
}

func TestTransientCapacityFailsClosedAndExpiryReclaimsReplaySpace(t *testing.T) {
	f := fixtureFor(t)
	f.server.replays = transient.New[bool](transient.Options{Capacity: 1, Lifetime: time.Minute, Now: f.opts.Now})
	req := f.assertion(t, "alice-secret", "status", nil)
	var status contracts.ServiceStatus
	f.reply(t, f.post(t, "/federation/v1/access-status:batch", req, f.caller), req.Nonce, &status)
	req = f.assertion(t, "alice-secret", "status", nil)
	if w := f.post(t, "/federation/v1/access-status:batch", req, f.caller); w.Code != 503 {
		t.Fatalf("full replay store admitted work: %d", w.Code)
	}
	f.clock.Add(60)
	req = f.assertion(t, "alice-secret", "status", nil)
	f.reply(t, f.post(t, "/federation/v1/access-status:batch", req, f.caller), req.Nonce, &status)
	f.server.challenges = transient.New[string](transient.Options{Capacity: 1, Lifetime: 30 * time.Second, Now: f.opts.Now})
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, httptest.NewRequest("GET", f.opts.PublicURL+"/launch/start?state="+randomToken(), nil))
		want := 302
		if i == 1 {
			want = 503
		}
		if w.Code != want {
			t.Fatalf("challenge capacity attempt%d: %d", i, w.Code)
		}
	}
}

func TestFederationV2StatusSupportsSignedDecision(t *testing.T) {
	f := fixtureFor(t)
	req := f.assertion(t, "alice-secret", "status", nil)
	var status contracts.ServiceStatus
	f.reply(t, f.post(t, "/federation/v2/access-status:batch", req, f.caller), req.Nonce, &status)
	if status.Effect != contracts.EffectAllow {
		t.Fatalf("unexpected decision: %+v", status)
	}
}

func TestFederationAssuranceResultIsVersionedAndSanitized(t *testing.T) {
	f := fixtureFor(t, agency.Options{MinAAL: 2})
	for _, tc := range []struct {
		path     string
		enriched bool
	}{{"/federation/v1/access-status:batch", false}, {"/federation/v2/access-status:batch", true}} {
		req := f.assertion(t, "alice-secret", "status", nil)
		var status contracts.ServiceStatus
		f.reply(t, f.post(t, tc.path, req, f.caller), req.Nonce, &status)
		if status.Effect != contracts.EffectAssuranceRequired || (status.NextSteps != nil) != tc.enriched || (status.VerificationRequirements != nil) != tc.enriched {
			t.Fatalf("%s: %+v", tc.path, status)
		}
		body, _ := json.Marshal(status)
		if bytes.Contains(body, []byte("alice-secret")) || bytes.Contains(body, []byte("provenance")) {
			t.Fatalf("private evidence leaked: %s", body)
		}
	}
}

func TestInformationHandoffStartsWithDistinctBrowserChallenge(t *testing.T) {
	f := fixtureFor(t)
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, httptest.NewRequest("GET", f.opts.PublicURL+"/information/start?state="+strings.Repeat("s", 43), nil))
	if w.Code != http.StatusFound {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Path != "/information/complete" || loc.Host != "portal.example" {
		t.Fatalf("location: %s %v", w.Header().Get("Location"), err)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Name == f.server.challengeCookie {
		t.Fatalf("challenge cookie: %+v", cookies)
	}
}

func TestInformationIntentRequiresCurrentOwnedRequest(t *testing.T) {
	f := fixtureFor(t)
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = f.store.TransitionRequest(context.Background(), p, req.Id, 1, "review", agency.ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	in := f.assertion(t, "carol-secret", "information_handoff", nil)
	in.RequestId = &req.Id
	v := int64(2)
	in.ExpectedVersion = &v
	challenge := challengeHash(randomToken())
	in.BrowserChallenge = &challenge
	in.Confirmed = ptr(true)
	w := f.post(t, "/federation/v2/information-intents", in, f.caller)
	if w.Code != 200 {
		t.Fatalf("intent: %d %s", w.Code, w.Body)
	}
	var result federation.LaunchResult
	f.reply(t, w, in.Nonce, &result)
	if !opaqueText(result.Intent, 32, 128) {
		t.Fatalf("intent %+v", result)
	}
	in = f.assertion(t, "bob-secret", "information_handoff", nil)
	in.RequestId = &req.Id
	in.ExpectedVersion = &v
	in.BrowserChallenge = &challenge
	in.Confirmed = ptr(true)
	if w = f.post(t, "/federation/v2/information-intents", in, f.caller); w.Code != 404 {
		t.Fatalf("cross owner: %d %s", w.Code, w.Body)
	}
}

func TestInformationCompletionIsBrowserBoundAndResponseOwned(t *testing.T) {
	f := fixtureFor(t)
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = f.store.TransitionRequest(context.Background(), p, req.Id, 1, "review", agency.ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	start := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(start, httptest.NewRequest("GET", f.opts.PublicURL+"/information/start?state="+strings.Repeat("s", 43), nil))
	loc, _ := url.Parse(start.Header().Get("Location"))
	challenge := loc.Query().Get("challenge")
	in := f.assertion(t, "carol-secret", "information_handoff", nil)
	in.RequestId = &req.Id
	v := int64(2)
	in.ExpectedVersion = &v
	in.BrowserChallenge = &challenge
	in.Confirmed = ptr(true)
	w := f.post(t, "/federation/v2/information-intents", in, f.caller)
	var intent federation.LaunchResult
	f.reply(t, w, in.Nonce, &intent)
	path := f.opts.PublicURL + "/information/complete?code=" + url.QueryEscape(intent.Intent)
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if w.Code != 403 {
		t.Fatalf("cross browser: %d", w.Code)
	}
	complete := httptest.NewRequest("GET", path, nil)
	complete.AddCookie(start.Result().Cookies()[0])
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, complete)
	if w.Code != 303 {
		t.Fatalf("completion: %d %s", w.Code, w.Body)
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if strings.HasSuffix(c.Name, "_information_session") {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly {
		t.Fatalf("session: %+v", w.Result().Cookies())
	}
	session, ok := f.server.informationSessions.Get(cookie.Value)
	if !ok {
		t.Fatal("missing response session")
	}
	page := httptest.NewRequest("GET", f.opts.PublicURL+"/information", nil)
	page.AddCookie(cookie)
	pageResult := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(pageResult, page)
	if pageResult.Code != 200 || !strings.Contains(pageResult.Body.String(), `src="/information/lifecycle.js"`) {
		t.Fatalf("response page missing lifecycle protection: %d", pageResult.Code)
	}
	script := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(script, httptest.NewRequest("GET", f.opts.PublicURL+"/information/lifecycle.js", nil))
	if script.Code != 200 || !strings.Contains(script.Body.String(), "pagehide") || !strings.Contains(script.Body.String(), "pageshow") {
		t.Fatalf("response lifecycle unavailable: %d", script.Code)
	}
	post := httptest.NewRequest("POST", f.opts.PublicURL+"/information", strings.NewReader(url.Values{"csrf": {session.CSRF}, "answer": {"yes"}, "key": {"response-key-123456"}}.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Origin", f.opts.PublicURL)
	post.AddCookie(cookie)
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, post)
	if w.Code != 200 {
		t.Fatalf("response: %d %s", w.Code, w.Body)
	}
	got, err := f.store.GetVersionedRequest(context.Background(), "carol-secret", req.Id)
	if err != nil || got.State != "pending" || got.Version != 3 {
		t.Fatalf("state: %+v %v", got, err)
	}
	retry := httptest.NewRequest("POST", f.opts.PublicURL+"/information", strings.NewReader(url.Values{"csrf": {session.CSRF}, "answer": {"yes"}, "key": {"response-key-123456"}}.Encode()))
	retry.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	retry.Header.Set("Origin", "null")
	retry.Header.Set("Sec-Fetch-Site", "same-origin")
	retry.Header.Set("Sec-Fetch-Mode", "navigate")
	retry.Header.Set("Sec-Fetch-Dest", "document")
	retry.AddCookie(cookie)
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, retry)
	if w.Code != 200 {
		t.Fatalf("exact response retry: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		name, site, csrf string
		withCookie       bool
		want             int
	}{
		{"cross site", "cross-site", session.CSRF, true, 403},
		{"missing metadata", "", session.CSRF, true, 403},
		{"wrong csrf", "same-origin", "wrong", true, 400},
		{"missing cookie", "same-origin", session.CSRF, false, 403},
	} {
		r := httptest.NewRequest("POST", f.opts.PublicURL+"/information", strings.NewReader(url.Values{"csrf": {tc.csrf}, "answer": {"yes"}, "key": {"response-key-123456"}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "null")
		r.Header.Set("Sec-Fetch-Site", tc.site)
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		r.Header.Set("Sec-Fetch-Dest", "document")
		if tc.withCookie {
			r.AddCookie(cookie)
		}
		result := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(result, r)
		if result.Code != tc.want {
			t.Errorf("%s: %d", tc.name, result.Code)
		}
	}
	changed := httptest.NewRequest("POST", f.opts.PublicURL+"/information", strings.NewReader(url.Values{"csrf": {session.CSRF}, "answer": {"no"}, "key": {"response-key-123456"}}.Encode()))
	changed.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	changed.Header.Set("Origin", f.opts.PublicURL)
	changed.AddCookie(cookie)
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, changed)
	if w.Code != 409 {
		t.Fatalf("changed response retry: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, complete)
	if w.Code != 403 {
		t.Fatalf("replay: %d", w.Code)
	}
}

func TestFederationV2RequestReadReturnsOwnedVersion(t *testing.T) {
	f := fixtureFor(t)
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = f.store.TransitionRequest(context.Background(), p, req.Id, 1, "review", agency.ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	in := f.assertion(t, "carol-secret", "read_request", nil)
	in.RequestId = &req.Id
	w := f.post(t, "/federation/v2/access-requests/"+req.Id, in, f.caller)
	var got agency.VersionedRequest
	f.reply(t, w, in.Nonce, &got)
	if got.State != "information_required" || got.Version != 2 {
		t.Fatalf("v2 request: %+v", got)
	}
}

func TestFederationV2CancellationUsesVersionAndKey(t *testing.T) {
	f := fixtureFor(t)
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	in := f.assertion(t, "carol-secret", "cancel_request", nil)
	in.RequestId = &req.Id
	v := int64(1)
	in.ExpectedVersion = &v
	key := "cancellation-" + strings.Repeat("x", 12)
	in.IdempotencyKey = &key
	w := f.post(t, "/federation/v2/access-requests/"+req.Id+"/cancel", in, f.caller)
	var got agency.VersionedRequest
	f.reply(t, w, in.Nonce, &got)
	if got.State != "cancelled" || got.Version != 2 {
		t.Fatalf("cancel: %+v", got)
	}
}

func TestFederationV2StatusRediscoverTerminalRequest(t *testing.T) {
	f := fixtureFor(t)
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = f.store.TransitionRequest(context.Background(), p, req.Id, 1, "review", agency.ReviewDecision{Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	in := f.assertion(t, "carol-secret", "status", nil)
	w := f.post(t, "/federation/v2/access-status:batch", in, f.caller)
	var got contracts.ServiceStatus
	f.reply(t, w, in.Nonce, &got)
	if got.RequestRef == nil || *got.RequestRef != req.Id {
		t.Fatalf("terminal request not rediscovered: %+v", got)
	}
}

func TestTerminalRediscoveryRespectsAssuranceAndOwnership(t *testing.T) {
	f := fixtureFor(t, agency.Options{MaxAuthAge: 5 * time.Minute})
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = f.store.TransitionRequest(context.Background(), p, req.Id, 1, "review", agency.ReviewDecision{Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	stale := f.opts.Now().Add(-6 * time.Minute)
	in := f.assertion(t, "carol-secret", "status", func(a *trust.Assertion) { a.Assurance.AuthTime = &stale })
	w := f.post(t, "/federation/v2/access-status:batch", in, f.caller)
	var got contracts.ServiceStatus
	f.reply(t, w, in.Nonce, &got)
	if got.Effect != contracts.EffectAssuranceRequired || got.RequestRef != nil || len(got.AllowedActions) != 0 {
		t.Fatalf("stale disclosure: %+v", got)
	}
	in = f.assertion(t, "other-secret", "status", nil)
	w = f.post(t, "/federation/v2/access-status:batch", in, f.caller)
	f.reply(t, w, in.Nonce, &got)
	if got.RequestRef != nil {
		t.Fatalf("other owner disclosure: %+v", got)
	}
}

func TestInformationPageRejectsMalformedAndExpiredOperations(t *testing.T) {
	f := fixtureFor(t)
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = f.store.TransitionRequest(context.Background(), p, req.Id, 1, "review", agency.ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	token := randomToken()
	csrf := randomToken()
	if err = f.server.informationSessions.Put(token, informationSession{Subject: "carol-secret", SessionID: "session-opaque", RequestID: req.Id, CSRF: csrf, Version: 2, PromptVersion: 1}); err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: "cax_agency-a_information_session", Value: token}
	get := httptest.NewRequest("GET", f.opts.PublicURL+"/information", nil)
	get.AddCookie(cookie)
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, get)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Confirm synthetic eligibility") {
		t.Fatalf("page: %d", w.Code)
	}
	for _, body := range []string{"csrf=" + csrf + "&answer=yes&key=valid-key-xxxxxxxxxxxx&extra=secret", "csrf=" + csrf + "&answer=" + strings.Repeat("x", 4096) + "&key=valid-key-xxxxxxxxxxxx", "csrf=" + csrf + "&answer=yes&answer=no&key=valid-key-xxxxxxxxxxxx"} {
		r := httptest.NewRequest("POST", f.opts.PublicURL+"/information", strings.NewReader(body))
		r.AddCookie(cookie)
		r.Header.Set("Origin", f.opts.PublicURL)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		result := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(result, r)
		if result.Code != 400 {
			t.Errorf("malformed form: %d", result.Code)
		}
	}
	f.active.Store(false)
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, get)
	if w.Code != 403 {
		t.Fatalf("logged-out context: %d", w.Code)
	}
	f.active.Store(true)
	f.clock.Add(301)
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, get)
	if w.Code != 403 {
		t.Fatalf("expired session: %d", w.Code)
	}
}

func TestInformationIntentExpiryDoesNotOutliveDecision(t *testing.T) {
	f := fixtureFor(t, agency.Options{DecisionTTL: 5 * time.Second})
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = f.store.TransitionRequest(context.Background(), p, req.Id, 1, "review", agency.ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	in := f.assertion(t, "carol-secret", "information_handoff", nil)
	in.RequestId = &req.Id
	v := int64(2)
	in.ExpectedVersion = &v
	challenge := challengeHash(randomToken())
	in.BrowserChallenge = &challenge
	in.Confirmed = ptr(true)
	w := f.post(t, "/federation/v2/information-intents", in, f.caller)
	var result federation.LaunchResult
	f.reply(t, w, in.Nonce, &result)
	if result.ExpiresAt.After(time.Now().Add(6 * time.Second)) {
		t.Fatalf("intent outlives decision: %v", result.ExpiresAt)
	}
}

func TestInformationPageRechecksCurrentAssurance(t *testing.T) {
	f := fixtureFor(t, agency.Options{MaxAuthAge: time.Minute, AllowSyntheticEvidence: true})
	f.opts.InformationResponse = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	req, err := f.store.CreateRequest(context.Background(), "carol-secret", "first")
	if err != nil {
		t.Fatal(err)
	}
	p := agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}
	if _, err = f.store.TransitionRequest(context.Background(), p, req.Id, 1, "review", agency.ReviewDecision{Action: "request_information", Prompt: "confirm_synthetic_eligibility"}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Minute)
	token := randomToken()
	csrf := randomToken()
	proof := federation.Assurance{AuthTime: &old, VerifiedAt: &old, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1"}
	if err = f.server.informationSessions.Put(token, informationSession{Subject: "carol-secret", SessionID: "session-opaque", RequestID: req.Id, CSRF: csrf, Version: 2, PromptVersion: 1, Proof: proof}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", f.opts.PublicURL+"/information", nil)
	r.AddCookie(&http.Cookie{Name: "cax_agency-a_information_session", Value: token})
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("stale assurance: %d", w.Code)
	}
}

func TestTimedGrantStatusRequiresSignedCapabilityAndV2(t *testing.T) {
	f := fixtureFor(t)
	for _, enabled := range []bool{false, true} {
		f.opts.TimedGrants = enabled
		var err error
		f.server, err = New(f.opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, version := range []string{"v1", "v2"} {
			req := f.assertion(t, "alice-secret", "status", nil)
			var status contracts.ServiceStatus
			f.reply(t, f.post(t, "/federation/"+version+"/access-status:batch", req, f.caller), req.Nonce, &status)
			want := enabled && version == "v2"
			if (status.GrantDeadline != nil) != want || (status.GrantNextAction != nil) != want {
				t.Fatalf("feature=%t %s: %+v", enabled, version, status)
			}
			b, _ := json.Marshal(status)
			if strings.Contains(string(b), "account_id") || strings.Contains(string(b), "review_id") || strings.Contains(string(b), "review_due_at") {
				t.Fatal("private grant details leaked")
			}
		}
	}
}
