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
	"testing"
	"time"

	"github.com/tauliang/cax/internal/agency"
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
	if w.Code != 403 {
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
	if w.Code != 204 {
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
	now := time.Now()
	h := NewReviewerHandler(reviewerTestStore{}, "http://review-agency-a.localhost", false, func() time.Time { return now })
	r := httptest.NewRequest("POST", "http://review-agency-a.localhost/api/reviewer/session", strings.NewReader(`{"id":"reviewer","password":"secret"}`))
	r.Header.Set("Origin", "http://review-agency-a.localhost")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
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
	}
	now = now.Add(4 * time.Minute)
	r = httptest.NewRequest("GET", "http://review-agency-a.localhost/api/reviewer/session", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("absolute expiry: %d", w.Code)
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
