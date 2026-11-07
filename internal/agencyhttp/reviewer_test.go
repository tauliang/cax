package agencyhttp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/federation"
)

type reviewerTestStore struct{}

func (reviewerTestStore) ConfigureReviewer(context.Context, agency.ReviewerPrincipal, agency.ReviewerPrincipal, string) error {
	return nil
}

func (reviewerTestStore) AuthenticateReviewer(_ context.Context, id, password string, _ bool) (agency.ReviewerPrincipal, error) {
	if (id != "reviewer" && id != "viewer" && id != "admin") || password != "secret" {
		return agency.ReviewerPrincipal{}, agency.ErrDenied
	}
	role := id
	if id == "admin" {
		role = "agency-admin"
	}
	return agency.ReviewerPrincipal{ID: id, AgencyID: "agency-a", Roles: []string{role}}, nil
}
func (reviewerTestStore) ListReviewRequests(context.Context, agency.ReviewerPrincipal, string, string, int) (agency.ReviewPage, error) {
	return agency.ReviewPage{Items: []agency.ReviewSummary{}}, nil
}
func (reviewerTestStore) ReviewRequest(_ context.Context, p agency.ReviewerPrincipal, _, _ string) error {
	if !p.Can("review") {
		return agency.ErrDenied
	}
	return nil
}
func (reviewerTestStore) SecurityAudit(context.Context, string, string, string) {}
func TestCopiedCitizenCookieRejected(t *testing.T) {
	h := NewReviewerHandler(reviewerTestStore{}, "http://review-agency-a.localhost", false, time.Now)
	r := httptest.NewRequest("GET", "http://review-agency-a.localhost/api/reviewer/requests", nil)
	r.AddCookie(&http.Cookie{Name: "cax_session", Value: "citizen"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("copied citizen cookie: %d", w.Code)
	}
}
func TestReviewerSessionCSRFLogoutAndExpiry(t *testing.T) {
	now := time.Now()
	h := NewReviewerHandler(reviewerTestStore{}, "http://review-agency-a.localhost", false, func() time.Time { return now })
	login := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	login.Header.Set("Origin", "http://review-agency-a.localhost")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	if w.Code != 200 {
		t.Fatalf("login %d %s", w.Code, w.Body.String())
	}
	wBody := append([]byte(nil), w.Body.Bytes()...)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Domain != "" {
		t.Fatalf("cookie %+v", cookies)
	}
	r := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/requests/r/decision", strings.NewReader(`{"decision":"approve"}`))
	r.AddCookie(cookies[0])
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("missing csrf %d", w.Code)
	}

	var body struct {
		CSRF string `json:"csrf"`
	}
	if err := json.Unmarshal(wBody, &body); err != nil || body.CSRF == "" {
		t.Fatalf("session body %s %v", wBody, err)
	}
	r = httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/requests/r/decision", strings.NewReader(`{"decision":"approve"}`))
	r.AddCookie(cookies[0])
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	r.Header.Set("X-CSRF-Token", body.CSRF)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("decision %d", w.Code)
	}
	now = now.Add(16 * time.Minute)
	r = httptest.NewRequest("GET", "http://review-agency-a.localhost/api/reviewer/requests", nil)
	r.AddCookie(cookies[0])
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("expiry %d", w.Code)
	}
}

func TestReviewerLogout(t *testing.T) {
	h := NewReviewerHandler(reviewerTestStore{}, "http://review-agency-a.localhost", false, time.Now)
	r := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var session struct {
		CSRF string `json:"csrf"`
	}
	if json.Unmarshal(w.Body.Bytes(), &session) != nil {
		t.Fatal("session")
	}
	cookie := w.Result().Cookies()[0]
	r = httptest.NewRequest("DELETE", "http://review-agency-a.localhost/api/reviewer/session", nil)
	r.AddCookie(cookie)
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	r.Header.Set("X-CSRF-Token", session.CSRF)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("logout %d", w.Code)
	}
	r = httptest.NewRequest("GET", "http://review-agency-a.localhost/api/reviewer/session", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("replay %d", w.Code)
	}
}

func TestReviewerAdminConfigurationRequiresAdmin(t *testing.T) {
	h := NewReviewerHandler(reviewerTestStore{}, "http://review-agency-a.localhost", false, time.Now)
	r := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var session struct {
		CSRF string `json:"csrf"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	cookie := w.Result().Cookies()[0]
	r = httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/identities", strings.NewReader(`{"id":"new-viewer","password":"a sufficiently long password","roles":["viewer"]}`))
	r.AddCookie(cookie)
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	r.Header.Set("X-CSRF-Token", session.CSRF)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("reviewer configured identities: %d", w.Code)
	}
}

func TestReviewerCitizenNegativeRouteMatrix(t *testing.T) {
	h := NewReviewerHandler(reviewerTestStore{}, "http://review-agency-a.localhost", false, time.Now)
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/reviewer/session", ""}, {"DELETE", "/api/reviewer/session", ""},
		{"GET", "/api/reviewer/requests", ""}, {"POST", "/api/reviewer/requests/unknown/decision", `{"decision":"approve"}`},
		{"POST", "/api/reviewer/identities", `{"id":"forged","password":"a sufficiently long password","roles":["agency-admin"]}`},
	} {
		r := httptest.NewRequest(tc.method, "http://review-agency-a.localhost"+tc.path, strings.NewReader(tc.body))
		r.AddCookie(&http.Cookie{Name: "cax_session", Value: "citizen"})
		r.Header.Set("X-Role", "agency-admin")
		r.Header.Set("X-Agency-ID", "agency-a")
		r.Header.Set("Origin", "http://review-agency-a.localhost")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Errorf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
	for _, id := range []string{"viewer", "admin"} {
		login := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/session", strings.NewReader(`{"id":"`+id+`","password":"secret"}`))
		login.Header.Set("Origin", "http://review-agency-a.localhost")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, login)
		var session struct {
			CSRF string `json:"csrf"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &session)
		cookie := w.Result().Cookies()[0]
		for _, tc := range []struct{ path, body string }{{"/api/reviewer/requests/x/decision", `{"decision":"approve"}`}, {"/api/reviewer/identities", `{"id":"new","password":"a sufficiently long password","roles":["viewer"]}`}} {
			r := httptest.NewRequest("POST", "http://review-agency-a.localhost"+tc.path, strings.NewReader(tc.body))
			r.AddCookie(cookie)
			r.Header.Set("Origin", "http://review-agency-a.localhost")
			r.Header.Set("X-CSRF-Token", session.CSRF)
			r.Header.Set("X-Role", "agency-admin")
			r.Header.Set("X-Agency-ID", "agency-b")
			w = httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if strings.Contains(tc.path, "/decision") {
				if w.Code != http.StatusPreconditionRequired {
					t.Errorf("%s %s: %d", id, tc.path, w.Code)
				}
				continue
			}
			if id == "viewer" && w.Code != 403 {
				t.Errorf("viewer %s: %d", tc.path, w.Code)
			}
			if id == "admin" && w.Code != 204 {
				t.Errorf("admin %s: %d", tc.path, w.Code)
			}
		}
	}
}

func TestReviewerAbsoluteExpiryDespiteActivity(t *testing.T) {
	const ttlHeader = "X-CAX-Reviewer-Session-TTL-Ms"
	now := time.Now()
	h := NewReviewerHandler(reviewerTestStore{}, "http://review-agency-a.localhost", false, func() time.Time { return now })
	r := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if got := w.Header().Get(ttlHeader); got != "900000" {
		t.Fatalf("login TTL = %q, want 900000", got)
	}
	cookie := w.Result().Cookies()[0]
	for i := 0; i < 4; i++ {
		now = now.Add(14 * time.Minute)
		r = httptest.NewRequest("GET", "http://review-agency-a.localhost/api/reviewer/session", nil)
		r.AddCookie(cookie)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("activity %d: %d", i, w.Code)
		}
		want := "900000"
		if i == 3 {
			want = "240000"
		}
		if got := w.Header().Get(ttlHeader); got != want {
			t.Fatalf("activity %d TTL = %q, want %s", i, got, want)
		}
	}
	now = now.Add(4 * time.Minute)
	r = httptest.NewRequest("GET", "http://review-agency-a.localhost/api/reviewer/session", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("absolute expiry: %d", w.Code)
	}
	if got := w.Header().Get(ttlHeader); got != "" {
		t.Fatalf("expired session sent TTL %q", got)
	}
}

func TestReviewerAnonymousDenialsPersistWithoutUntrustedData(t *testing.T) {
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	db := fmt.Sprintf("reviewer_audit_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{db}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)")
	u, err := url.Parse(testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + db
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	store, err := agency.NewStore(ctx, u.String(), "demo-a")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	h := NewReviewerHandler(store, "http://review-agency-a.localhost", false, func() time.Time { return now })
	if err = store.ProvisionReviewer(ctx, agency.ReviewerPrincipal{ID: "reviewer", AgencyID: "demo-a", Roles: []string{"reviewer"}}, "long synthetic reviewer password", false); err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"long synthetic reviewer password"}`))
	login.Header.Set("Origin", "http://review-agency-a.localhost")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	cookie := w.Result().Cookies()[0]
	for _, tc := range []struct {
		path, cookieName, cookieValue string
		advance                       time.Duration
	}{
		{"/api/reviewer/requests", "cax_session", "citizen-secret", 0},
		{"/api/reviewer/requests/secret-id/decision", "reviewer_session", "forged-secret", 0},
		{"/api/reviewer/identities", "reviewer_session", cookie.Value, 16 * time.Minute},
	} {
		now = now.Add(tc.advance)
		r := httptest.NewRequest("POST", "http://review-agency-a.localhost"+tc.path, strings.NewReader(`{"password":"body-secret"}`))
		r.AddCookie(&http.Cookie{Name: tc.cookieName, Value: tc.cookieValue})
		r.Header.Set("X-Role", "secret-header")
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("denial %s: %d", tc.path, w.Code)
		}
	}
	rows, err := conn.Query(ctx, `SELECT principal,operation,outcome FROM reviewer_security_audit WHERE outcome='denied' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var p, op, outcome string
		if err = rows.Scan(&p, &op, &outcome); err != nil {
			t.Fatal(err)
		}
		count++
		if p != "anonymous" || strings.Contains(op, "secret") || outcome != "denied" {
			t.Fatalf("unsafe audit %q %q %q", p, op, outcome)
		}
	}
	if count != 3 {
		t.Fatalf("expected 3 durable denials, got %d", count)
	}
}

func TestReviewerConfigurationAuditFailureReturnsUnavailableWithoutIdentity(t *testing.T) {
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	db := fmt.Sprintf("reviewer_atomic_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{db}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)")
	u, err := url.Parse(testAdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + db
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	s, err := agency.NewStore(ctx, u.String(), "demo-a")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := agency.ReviewerPrincipal{ID: "admin", AgencyID: "demo-a", Roles: []string{"agency-admin"}}
	if err = s.ProvisionReviewer(ctx, p, "long synthetic admin password", false); err != nil {
		t.Fatal(err)
	}
	h := NewReviewerHandler(s, "http://review-agency-a.localhost", false, time.Now)
	r := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/session", strings.NewReader(`{"id":"admin","password":"long synthetic admin password"}`))
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var session struct {
		CSRF string `json:"csrf"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	cookie := w.Result().Cookies()[0]
	if _, err = conn.Exec(ctx, "DROP TABLE reviewer_security_audit"); err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/identities", strings.NewReader(`{"id":"new-admin","password":"another long synthetic password","roles":["agency-admin"]}`))
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	r.Header.Set("X-CSRF-Token", session.CSRF)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 503 {
		t.Fatalf("audit failure status: %d", w.Code)
	}
	var count int
	if err = conn.QueryRow(ctx, "SELECT count(*) FROM reviewer_identities WHERE id='new-admin'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("unaudited identity: %d %v", count, err)
	}
}

type versionedReviewerTestStore struct{ reviewerTestStore }

func (versionedReviewerTestStore) TransitionRequest(_ context.Context, p agency.ReviewerPrincipal, id string, version int64, key string, decision agency.ReviewDecision) (agency.VersionedRequest, error) {
	if !p.Can("review") {
		return agency.VersionedRequest{}, agency.ErrDenied
	}
	if version != 1 || key != "test-key" || decision.Action != "request_information" || decision.Prompt != "confirm_synthetic_eligibility" {
		return agency.VersionedRequest{}, agency.ErrConflict
	}
	return agency.VersionedRequest{ID: id, State: "information_required", Version: 2, PromptVersion: 1}, nil
}
func TestReviewerVersionedDecision(t *testing.T) {
	origin := "http://review-agency-a.localhost"
	h := NewReviewerHandler(versionedReviewerTestStore{}, origin, false, time.Now, true)
	login := httptest.NewRequest("POST", origin+"/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	login.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	var session struct {
		CSRF string `json:"csrf"`
	}
	if json.Unmarshal(w.Body.Bytes(), &session) != nil {
		t.Fatal("session")
	}
	req := httptest.NewRequest("POST", origin+"/api/reviewer/v2/requests/req/decision", strings.NewReader(`{"decision":"request_information","prompt":"confirm_synthetic_eligibility","expected_version":1,"idempotency_key":"test-key"}`))
	req.AddCookie(w.Result().Cookies()[0])
	req.Header.Set("Origin", origin)
	req.Header.Set("X-CSRF-Token", session.CSRF)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("decision: %d %s", w.Code, w.Body.String())
	}
}

func TestUnversionedReviewerDecisionRequiresUpgrade(t *testing.T) {
	origin := "http://review-agency-a.localhost"
	h := NewReviewerHandler(reviewerTestStore{}, origin, false, time.Now)
	login := httptest.NewRequest("POST", origin+"/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	login.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	var session struct {
		CSRF string `json:"csrf"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	req := httptest.NewRequest("POST", origin+"/api/reviewer/requests/req/decision", strings.NewReader(`{"decision":"approve"}`))
	req.AddCookie(w.Result().Cookies()[0])
	req.Header.Set("Origin", origin)
	req.Header.Set("X-CSRF-Token", session.CSRF)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("unversioned decision: %d", w.Code)
	}
}

func TestReviewerInformationActionRequiresSignedFeature(t *testing.T) {
	origin := "http://review-agency-a.localhost"
	h := NewReviewerHandler(versionedReviewerTestStore{}, origin, false, time.Now)
	login := httptest.NewRequest("POST", origin+"/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	login.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	var session struct {
		CSRF string `json:"csrf"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	req := httptest.NewRequest("POST", origin+"/api/reviewer/v2/requests/req/decision", strings.NewReader(`{"decision":"request_information","prompt":"confirm_synthetic_eligibility","expected_version":1,"idempotency_key":"test-key"}`))
	req.AddCookie(w.Result().Cookies()[0])
	req.Header.Set("Origin", origin)
	req.Header.Set("X-CSRF-Token", session.CSRF)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("unadvertised feature: %d", w.Code)
	}
}

type detailReviewerTestStore struct{ reviewerTestStore }

func (detailReviewerTestStore) GetReviewDetail(_ context.Context, p agency.ReviewerPrincipal, id string) (agency.ReviewDetail, error) {
	if !p.Can("review") {
		return agency.ReviewDetail{}, agency.ErrDenied
	}
	if id != "owned" {
		return agency.ReviewDetail{}, agency.ErrNotFound
	}
	return agency.ReviewDetail{ID: id, State: "pending", Version: 3, PromptVersion: 1, Prompt: "confirm_synthetic_eligibility", Response: "yes"}, nil
}
func TestReviewerDetailRouteRequiresReviewerSession(t *testing.T) {
	origin := "http://review-agency-a.localhost"
	h := NewReviewerHandler(detailReviewerTestStore{}, origin, false, time.Now, true)
	request := httptest.NewRequest("GET", origin+"/api/reviewer/v2/requests/owned", nil)
	request.AddCookie(&http.Cookie{Name: "cax_session", Value: "citizen"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request)
	if w.Code != 401 {
		t.Fatalf("citizen: %d", w.Code)
	}
	for _, tc := range []struct {
		id   string
		want int
	}{{"viewer", 403}, {"reviewer", 200}, {"admin", 200}} {
		login := httptest.NewRequest("POST", origin+"/api/reviewer/session", strings.NewReader(`{"id":"`+tc.id+`","password":"secret"}`))
		login.Header.Set("Origin", origin)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, login)
		var authenticated struct {
			CSRF string `json:"csrf"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &authenticated); err != nil {
			t.Fatal(err)
		}
		request = httptest.NewRequest("GET", origin+"/api/reviewer/v2/requests/owned", nil)
		request.AddCookie(w.Result().Cookies()[0])
		request.Header.Set("X-CSRF-Token", authenticated.CSRF)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, request)
		if w.Code != tc.want {
			t.Fatalf("%s: %d %s", tc.id, w.Code, w.Body)
		}
		if tc.want == 200 && (!strings.Contains(w.Body.String(), `"response":"yes"`) || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("detail: %s", w.Body)
		}
		if tc.id == "reviewer" {
			other := NewReviewerHandler(detailReviewerTestStore{}, "http://review-agency-b.localhost", false, time.Now, true)
			cross := httptest.NewRequest("GET", "http://review-agency-b.localhost/api/reviewer/v2/requests/owned", nil)
			cross.AddCookie(request.Cookies()[0])
			denied := httptest.NewRecorder()
			other.ServeHTTP(denied, cross)
			if denied.Code != 401 {
				t.Fatalf("cross-agency cookie: %d", denied.Code)
			}
			missing := httptest.NewRequest("GET", origin+"/api/reviewer/v2/requests/unknown", nil)
			missing.AddCookie(request.Cookies()[0])
			missing.Header.Set("X-CSRF-Token", authenticated.CSRF)
			denied = httptest.NewRecorder()
			h.ServeHTTP(denied, missing)
			if denied.Code != 404 {
				t.Fatalf("missing request: %d", denied.Code)
			}
		}
	}
}

type blockedReviewerDetailStore struct {
	detailReviewerTestStore
	entered chan struct{}
	release chan struct{}
}

func (s blockedReviewerDetailStore) GetReviewDetail(ctx context.Context, p agency.ReviewerPrincipal, id string) (agency.ReviewDetail, error) {
	close(s.entered)
	select {
	case <-s.release:
	case <-ctx.Done():
		return agency.ReviewDetail{}, agency.ErrUnavailable
	}
	return s.detailReviewerTestStore.GetReviewDetail(ctx, p, id)
}
func TestReviewerDetailFinishingAfterLogoutIsNotDelivered(t *testing.T) {
	origin := "http://review-agency-a.localhost"
	store := blockedReviewerDetailStore{entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(store.release) })
	defer release()
	h := NewReviewerHandler(store, origin, false, time.Now, true)
	login := httptest.NewRequest("POST", origin+"/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	login.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	var session struct {
		CSRF string `json:"csrf"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	cookie := w.Result().Cookies()[0]
	get := httptest.NewRequest("GET", origin+"/api/reviewer/v2/requests/owned", nil)
	get.AddCookie(cookie)
	get.Header.Set("X-CSRF-Token", session.CSRF)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { result := httptest.NewRecorder(); h.ServeHTTP(result, get); done <- result }()
	select {
	case <-store.entered:
	case <-time.After(time.Second):
		t.Fatal("detail not entered")
	}
	logout := httptest.NewRequest("DELETE", origin+"/api/reviewer/session", nil)
	logout.AddCookie(cookie)
	logout.Header.Set("Origin", origin)
	logout.Header.Set("X-CSRF-Token", session.CSRF)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, logout)
	if w.Code != 204 {
		t.Fatalf("logout: %d", w.Code)
	}
	release()
	result := <-done
	if result.Code != 401 || strings.Contains(result.Body.String(), "yes") {
		t.Fatalf("late detail: %d %s", result.Code, result.Body)
	}
}

func TestReviewerGrantAPIUsesRealStoreAndPreconditions(t *testing.T) {
	f := fixtureFor(t)
	ctx := context.Background()
	origin := "http://review-agency-a.localhost"
	p := agency.ReviewerPrincipal{ID: "grant-reviewer", AgencyID: "retirement", Roles: []string{"reviewer"}}
	// setup's store is permanently scoped to its service.
	i, err := f.store.Inspect(ctx, "alice-secret")
	if err != nil {
		t.Fatal(err)
	}
	p.AgencyID = i.ServiceID
	if err = f.store.ProvisionReviewer(ctx, p, "long synthetic grant password", false); err != nil {
		t.Fatal(err)
	}
	h := NewReviewerHandler(f.store, origin, false, time.Now)
	login := httptest.NewRequest("POST", origin+"/api/reviewer/session", strings.NewReader(`{"id":"grant-reviewer","password":"long synthetic grant password"}`))
	login.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	var session struct {
		CSRF string `json:"csrf"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	cookie := w.Result().Cookies()[0]
	invoke := func(method, path, body, csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.AddCookie(cookie)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/reviewer/v2/grants?limit=bad", "/api/reviewer/v2/grants?limit=101"} {
		if w = invoke("GET", path, "", session.CSRF); w.Code != 400 {
			t.Fatal(path, w.Code)
		}
	}
	if w = invoke("GET", "/api/reviewer/v2/grants?limit=1", "", session.CSRF); w.Code != 200 || !strings.Contains(w.Body.String(), i.AccountID) {
		t.Fatal("queue", w.Code, w.Body)
	}
	path := "/api/reviewer/v2/grants/" + i.AccountID + "/decision"
	body := fmt.Sprintf(`{"decision":"suspend","expected_version":%d,"idempotency_key":"suspend-key"}`, i.Grant.Version)
	if w = invoke("POST", path, body, "forged"); w.Code != 401 {
		t.Fatal("csrf", w.Code)
	}
	if w = invoke("POST", path, body, session.CSRF); w.Code != 200 {
		t.Fatal("suspend", w.Code, w.Body)
	}
	if w = invoke("POST", path, body, session.CSRF); w.Code != 200 {
		t.Fatal("retry", w.Code)
	}
	// Reusing the same actor/key for another account returns that account's
	// committed state, never a speculative mutation represented as HTTP 409.
	if err = f.store.Enroll(ctx, "grant-key-other", "active"); err != nil {
		t.Fatal(err)
	}
	other, err := f.store.Inspect(ctx, "grant-key-other")
	if err != nil {
		t.Fatal(err)
	}
	otherPath := "/api/reviewer/v2/grants/" + other.AccountID + "/decision"
	if w = invoke("POST", otherPath, body, session.CSRF); w.Code != 409 {
		t.Fatal("cross-account key conflict", w.Code, w.Body)
	}
	var actual agency.ReviewedGrant
	if err = json.Unmarshal(w.Body.Bytes(), &actual); err != nil || actual.AccountID != other.AccountID || actual.State != "active" || actual.Version != other.Grant.Version {
		t.Fatal("non-authoritative HTTP conflict", actual, err)
	}
	body = strings.Replace(body, "suspend-key", "stale-key", 1)
	if w = invoke("POST", path, body, session.CSRF); w.Code != 409 || !strings.Contains(w.Body.String(), `"state":"suspended"`) {
		t.Fatal("stale", w.Code, w.Body)
	}
	if w = invoke("POST", path, `{"decision":"resume","expected_version":0,"idempotency_key":"x"}`, session.CSRF); w.Code != 400 {
		t.Fatal("prevalidation", w.Code)
	}
	if w = invoke("POST", path, `{"decision":"resume","schedule":{}}`, session.CSRF); w.Code != 400 {
		t.Fatal("extension accepted", w.Code)
	}
	status, err := f.store.Authorize(ctx, "alice-secret", "view_resource", federation.Assurance{})
	if err != nil || status.Effect != "deny" {
		t.Fatal("suspension ineffective", status, err)
	}
}

func TestReviewerAdmissionReclaimsExpiredSessionsAndNeverEvictsLive(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := NewReviewerHandler(reviewerTestStore{}, "http://review-agency-a.localhost", false, func() time.Time { return now }).(*reviewerHandler)
	for i := 0; i < 10000; i++ {
		h.sessions[fmt.Sprintf("live-%d", i)] = reviewerSession{created: now, last: now}
	}
	login := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
		r.Header.Set("Origin", "http://review-agency-a.localhost")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := login(); w.Code != 503 || len(h.sessions) != 10000 {
		t.Fatalf("full admission: status=%d sessions=%d", w.Code, len(h.sessions))
	}
	now = now.Add(15 * time.Minute)
	if w := login(); w.Code != 200 || len(h.sessions) != 1 {
		t.Fatalf("expired cleanup: status=%d sessions=%d", w.Code, len(h.sessions))
	}
}

func TestConcurrentReviewerAdmissionAndLogoutPreservesOtherSession(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const origin = "http://review-agency-a.localhost"
	h := NewReviewerHandler(reviewerTestStore{}, origin, false, func() time.Time { return now }).(*reviewerHandler)
	for i := 0; i < 9999; i++ {
		h.sessions[fmt.Sprintf("live-%d", i)] = reviewerSession{created: now, last: now}
	}
	login := func(ip string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
		r.Header.Set("Origin", origin)
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, ip := range []string{"127.0.0.1", "127.0.0.2"} {
		go func(ip string) { results <- login(ip) }(ip)
	}
	a, b := <-results, <-results
	if a.Code != 200 {
		a, b = b, a
	}
	if a.Code != 200 || b.Code != 503 || len(h.sessions) != 10000 {
		t.Fatalf("concurrent capacity: %d %d %d", a.Code, b.Code, len(h.sessions))
	}
	var session struct {
		CSRF string `json:"csrf"`
	}
	if err := json.Unmarshal(a.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("DELETE", "/api/reviewer/session", nil)
	r.AddCookie(a.Result().Cookies()[0])
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", session.CSRF)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("logout %d", w.Code)
	}
	if w = login("127.0.0.3"); w.Code != 200 {
		t.Fatalf("admission after logout %d", w.Code)
	}
	if _, ok := h.sessions["live-0"]; !ok {
		t.Fatal("admission evicted other live session")
	}
	now = now.Add(16 * time.Minute)
	for i := 0; i < 3; i++ {
		w = login(fmt.Sprintf("127.0.1.%d", i))
		if w.Code != 200 {
			t.Fatalf("renewed login %d", w.Code)
		}
		now = now.Add(16 * time.Minute)
		if len(h.sessions) != 1 {
			t.Fatalf("expired sessions accumulated: %d", len(h.sessions))
		}
	}
}

func TestReviewerBindingRejectsStaleCookieAcrossTabsWithoutTouchingIdle(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const origin = "http://review-agency-a.localhost"
	h := NewReviewerHandler(reviewerTestStore{}, origin, false, func() time.Time { return now })
	login := func(id string) (*http.Cookie, string) {
		r := httptest.NewRequest("POST", origin+"/api/reviewer/session", strings.NewReader(`{"id":"`+id+`","password":"secret"}`))
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("login %s: %d", id, w.Code)
		}
		var s struct {
			CSRF string `json:"csrf"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return w.Result().Cookies()[0], s.CSRF
	}
	_, a := login("reviewer")
	cookie, b := login("viewer")
	call := func(method, path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, nil)
		r.AddCookie(cookie)
		r.Header.Set("X-CSRF-Token", token)
		if method != "GET" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/reviewer/requests", "/api/reviewer/v2/requests/owned", "/api/reviewer/v2/grants"} {
		w := call("GET", path, a)
		if w.Code != 401 || len(w.Result().Cookies()) != 0 {
			t.Fatalf("stale read %s: %d cookie=%v", path, w.Code, w.Result().Cookies())
		}
	}
	if w := call("POST", "/api/reviewer/v2/requests/owned/decision", a); w.Code != 401 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("stale mutation %d", w.Code)
	}
	if w := call("DELETE", "/api/reviewer/session", a); w.Code != 401 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("stale logout altered active session: %d", w.Code)
	}
	if w := call("GET", "/api/reviewer/requests", ""); w.Code != 401 {
		t.Fatalf("missing binding: %d", w.Code)
	}
	if w := call("GET", "/api/reviewer/session", ""); w.Code != 200 {
		t.Fatalf("bootstrap session: %d", w.Code)
	}
	wrongOrigin := httptest.NewRequest("DELETE", origin+"/api/reviewer/session", nil)
	wrongOrigin.AddCookie(cookie)
	wrongOrigin.Header.Set("Origin", "http://other.example")
	wrongOrigin.Header.Set("X-CSRF-Token", b)
	denied := httptest.NewRecorder()
	h.ServeHTTP(denied, wrongOrigin)
	if denied.Code != 403 {
		t.Fatalf("wrong origin: %d", denied.Code)
	}
	if w := call("GET", "/api/reviewer/requests", b); w.Code != 200 {
		t.Fatalf("valid B unavailable: %d", w.Code)
	}
	now = now.Add(14 * time.Minute)
	if w := call("GET", "/api/reviewer/requests", a); w.Code != 401 {
		t.Fatalf("stale late request %d", w.Code)
	}
	now = now.Add(time.Minute)
	if w := call("GET", "/api/reviewer/requests", b); w.Code != 401 {
		t.Fatalf("mismatch extended idle: %d", w.Code)
	}
}
