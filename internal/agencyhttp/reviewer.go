package agencyhttp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tauliang/cax/internal/agency"
)

type ReviewerStore interface {
	AuthenticateReviewer(context.Context, string, string, bool) (agency.ReviewerPrincipal, error)
	ConfigureReviewer(context.Context, agency.ReviewerPrincipal, agency.ReviewerPrincipal, string) error
	ListReviewRequests(context.Context, agency.ReviewerPrincipal, string, string, int) (agency.ReviewPage, error)
	SecurityAudit(context.Context, string, string, string)
}
type versionedReviewerStore interface {
	TransitionRequest(context.Context, agency.ReviewerPrincipal, string, int64, string, agency.ReviewDecision) (agency.VersionedRequest, error)
}
type grantReviewerStore interface {
	ListReviewGrants(context.Context, agency.ReviewerPrincipal, string, int) ([]agency.ReviewedGrant, error)
	ReviewGrant(context.Context, agency.ReviewerPrincipal, string, int64, string, agency.GrantDecision) (agency.ReviewedGrant, error)
}
type reviewerDetailStore interface {
	GetReviewDetail(context.Context, agency.ReviewerPrincipal, string) (agency.ReviewDetail, error)
}

// Match the bounded capacity of the other in-memory browser session stores.
const reviewerSessionCapacity = 10000
const reviewerIdleLifetime = 15 * time.Minute
const reviewerAbsoluteLifetime = time.Hour
const reviewerSessionTTLHeader = "X-CAX-Reviewer-Session-TTL-Ms"

type reviewerSession struct {
	principal     agency.ReviewerPrincipal
	csrf          string
	created, last time.Time
}

func (s reviewerSession) expiresAt() time.Time {
	idle := s.last.Add(reviewerIdleLifetime)
	absolute := s.created.Add(reviewerAbsoluteLifetime)
	if idle.Before(absolute) {
		return idle
	}
	return absolute
}

func (s reviewerSession) expired(now time.Time) bool {
	return now.Before(s.last) || !now.Before(s.expiresAt())
}

func (s reviewerSession) writeLifetime(w http.ResponseWriter, now time.Time) {
	w.Header().Set(reviewerSessionTTLHeader, strconv.FormatInt(s.expiresAt().Sub(now).Milliseconds(), 10))
}

type reviewerHandler struct {
	store               ReviewerStore
	origin              string
	staging             bool
	informationResponse bool
	now                 func() time.Time
	mu                  sync.Mutex
	sessions            map[string]reviewerSession
	attempts            map[string][]time.Time
}

func NewReviewerHandler(s ReviewerStore, origin string, staging bool, now func() time.Time, information ...bool) http.Handler {
	enabled := len(information) == 1 && information[0]
	return &reviewerHandler{store: s, origin: origin, staging: staging, informationResponse: enabled, now: now, sessions: map[string]reviewerSession{}, attempts: map[string][]time.Time{}}
}
func reviewerToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func (h *reviewerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/api/reviewer/session" && r.Method == http.MethodPost {
		h.login(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/reviewer/") {
		http.NotFound(w, r)
		return
	}
	cookie, err := r.Cookie("reviewer_session")
	if err != nil {
		h.store.SecurityAudit(r.Context(), "anonymous", "reviewer_access", "denied")
		http.Error(w, "Unauthorized", 401)
		return
	}
	h.mu.Lock()
	now := h.now()
	session, ok := h.sessions[cookie.Value]
	if ok && session.expired(now) {
		delete(h.sessions, cookie.Value)
		ok = false
	}
	// Session GET is the only bootstrap read. Every other operation binds the
	// caller's session value to the browser cookie before recording activity.
	bootstrap := r.URL.Path == "/api/reviewer/session" && r.Method == http.MethodGet
	bound := ok && (bootstrap || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(session.csrf)) == 1)
	originOK := r.Method == http.MethodGet || r.Header.Get("Origin") == h.origin
	if ok && bound && originOK {
		session.last = now
		h.sessions[cookie.Value] = session
	}
	h.mu.Unlock()
	if !ok || !bound {
		h.store.SecurityAudit(r.Context(), "anonymous", "reviewer_access", "denied")
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if !originOK {
		h.store.SecurityAudit(r.Context(), session.principal.ID, "csrf", "denied")
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/api/reviewer/session" {
		if r.Method == http.MethodDelete {
			h.mu.Lock()
			delete(h.sessions, cookie.Value)
			h.mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "reviewer_session", Value: "", Path: "/", HttpOnly: true, Secure: strings.HasPrefix(h.origin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: -1})
			w.WriteHeader(204)
			return
		}
		if r.Method == http.MethodGet {
			session.writeLifetime(w, now)
			writeReviewerJSON(w, map[string]any{"id": session.principal.ID, "roles": session.principal.Roles, "csrf": session.csrf})
			return
		}
	}
	session.writeLifetime(w, now)
	if r.URL.Path == "/api/reviewer/identities" && r.Method == http.MethodPost {
		if !session.principal.Can("configure") {
			h.store.SecurityAudit(r.Context(), session.principal.ID, "configure", "denied")
			http.Error(w, "Forbidden", 403)
			return
		}
		var in struct {
			ID                 string   `json:"id"`
			Password           string   `json:"password"`
			Roles              []string `json:"roles"`
			ApplicantAccountID string   `json:"applicant_account_id"`
		}
		if !reviewerDecode(w, r, &in) {
			return
		}
		p := agency.ReviewerPrincipal{ID: in.ID, AgencyID: session.principal.AgencyID, Roles: in.Roles, ApplicantAccountID: in.ApplicantAccountID}
		if err := h.store.ConfigureReviewer(r.Context(), session.principal, p, in.Password); err != nil {
			h.replyError(w, r, session.principal.ID, "configure", err)
			return
		}
		w.WriteHeader(204)
		return
	}
	if r.URL.Path == "/api/reviewer/v2/grants" && r.Method == http.MethodGet {
		store, ok := h.store.(grantReviewerStore)
		if !ok {
			http.Error(w, "Unavailable", 503)
			return
		}
		limit := 25
		if raw := r.URL.Query().Get("limit"); raw != "" {
			limit, err = strconv.Atoi(raw)
			if err != nil {
				http.Error(w, "Bad request", 400)
				return
			}
		}
		page, err := store.ListReviewGrants(r.Context(), session.principal, r.URL.Query().Get("cursor"), limit)
		if err != nil {
			h.replyError(w, r, session.principal.ID, "grants", err)
			return
		}
		next := ""
		if len(page) == limit {
			next = page[len(page)-1].AccountID
		}
		writeReviewerJSON(w, map[string]any{"items": page, "next_cursor": next})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/reviewer/v2/grants/") && strings.HasSuffix(r.URL.Path, "/decision") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/reviewer/v2/grants/"), "/decision")
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Decision        string `json:"decision"`
			ExpectedVersion int64  `json:"expected_version"`
			IdempotencyKey  string `json:"idempotency_key"`
		}
		if !reviewerDecode(w, r, &in) {
			return
		}
		store, ok := h.store.(grantReviewerStore)
		if !ok {
			http.Error(w, "Unavailable", 503)
			return
		}
		result, err := store.ReviewGrant(r.Context(), session.principal, id, in.ExpectedVersion, in.IdempotencyKey, agency.GrantDecision{Action: in.Decision})
		if errors.Is(err, agency.ErrConflict) && result.AccountID != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(409)
			writeReviewerJSON(w, result)
			return
		}
		if err != nil {
			h.replyError(w, r, session.principal.ID, "grant_review", err)
			return
		}
		writeReviewerJSON(w, result)
		return
	}
	if r.URL.Path == "/api/reviewer/requests" && r.Method == http.MethodGet {
		limit := 25
		if v := r.URL.Query().Get("limit"); v != "" {
			limit, err = strconv.Atoi(v)
			if err != nil {
				http.Error(w, "Bad request", 400)
				return
			}
		}
		page, err := h.store.ListReviewRequests(r.Context(), session.principal, r.URL.Query().Get("cursor"), r.URL.Query().Get("status"), limit)
		if err != nil {
			h.replyError(w, r, session.principal.ID, "list", err)
			return
		}
		if !h.informationResponse {
			for i := range page.Items {
				actions := page.Items[i].Actions[:0]
				for _, action := range page.Items[i].Actions {
					if action != "request_information" {
						actions = append(actions, action)
					}
				}
				page.Items[i].Actions = actions
			}
		}
		writeReviewerJSON(w, page)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/reviewer/v2/requests/") && r.Method == http.MethodGet {
		id := strings.TrimPrefix(r.URL.Path, "/api/reviewer/v2/requests/")
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		if !session.principal.Can("review") {
			h.replyError(w, r, session.principal.ID, "detail", agency.ErrDenied)
			return
		}
		store, ok := h.store.(reviewerDetailStore)
		if !ok {
			http.Error(w, "Unavailable", 503)
			return
		}
		detail, err := store.GetReviewDetail(r.Context(), session.principal, id)
		if err != nil {
			h.replyError(w, r, session.principal.ID, "detail", err)
			return
		}
		// Serialize delivery with logout so a completed revocation cannot release
		// a previously in-flight private response.
		h.mu.Lock()
		current, ok := h.sessions[cookie.Value]
		now = h.now()
		if !ok || now.Before(current.last) || now.Sub(current.last) >= 15*time.Minute || now.Sub(current.created) >= time.Hour {
			h.mu.Unlock()
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		writeReviewerJSON(w, detail)
		h.mu.Unlock()
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/reviewer/v2/requests/") && strings.HasSuffix(r.URL.Path, "/decision") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/reviewer/v2/requests/"), "/decision")
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Schedule        *agency.GrantSchedule `json:"schedule,omitempty"`
			Decision        string                `json:"decision"`
			Prompt          string                `json:"prompt"`
			ExpectedVersion int64                 `json:"expected_version"`
			IdempotencyKey  string                `json:"idempotency_key"`
		}
		if !reviewerDecode(w, r, &in) {
			return
		}
		if in.Decision == "request_information" && !h.informationResponse {
			http.NotFound(w, r)
			return
		}
		store, ok := h.store.(versionedReviewerStore)
		if !ok {
			http.Error(w, "Unavailable", 503)
			return
		}
		result, err := store.TransitionRequest(r.Context(), session.principal, id, in.ExpectedVersion, in.IdempotencyKey, agency.ReviewDecision{Action: in.Decision, Prompt: in.Prompt, Schedule: in.Schedule})
		if errors.Is(err, agency.ErrConflict) && result.ID != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			writeReviewerJSON(w, result)
			return
		}
		if err != nil {
			h.replyError(w, r, session.principal.ID, "review", err)
			return
		}
		h.store.SecurityAudit(r.Context(), session.principal.ID, "review", "success")
		writeReviewerJSON(w, result)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/reviewer/requests/") && strings.HasSuffix(r.URL.Path, "/decision") && r.Method == http.MethodPost {
		http.Error(w, "Use the versioned decision API with expected version and idempotency key.", http.StatusPreconditionRequired)
		return
	}

	http.NotFound(w, r)
}
func (h *reviewerHandler) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != h.origin {
		http.Error(w, "Forbidden", 403)
		return
	}
	now := h.now()
	ip := r.RemoteAddr
	if i := strings.LastIndex(ip, ":"); i >= 0 {
		ip = ip[:i]
	}
	h.mu.Lock()
	recent := h.attempts[ip][:0]
	for _, t := range h.attempts[ip] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	if len(h.attempts) > 10000 {
		h.attempts = map[string][]time.Time{}
	}
	if len(recent) >= 10 {
		h.mu.Unlock()
		http.Error(w, "Too many attempts", 429)
		return
	}
	h.attempts[ip] = append(recent, now)
	h.mu.Unlock()
	var in struct {
		ID       string `json:"id"`
		Password string `json:"password"`
	}
	if !reviewerDecode(w, r, &in) {
		return
	}
	p, err := h.store.AuthenticateReviewer(r.Context(), in.ID, in.Password, h.staging)
	if err != nil {
		http.Error(w, "Unauthorized", 401)
		return
	}
	token, csrf := reviewerToken(), reviewerToken()
	if token == "" || csrf == "" {
		http.Error(w, "Unavailable", 503)
		return
	}
	h.mu.Lock()
	now = h.now()
	for key, session := range h.sessions {
		if session.expired(now) {
			delete(h.sessions, key)
		}
	}
	if _, exists := h.sessions[token]; exists || len(h.sessions) >= reviewerSessionCapacity {
		h.mu.Unlock()
		http.Error(w, "Unavailable", http.StatusServiceUnavailable)
		return
	}
	session := reviewerSession{p, csrf, now, now}
	h.sessions[token] = session
	h.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "reviewer_session", Value: token, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(h.origin, "https:"), SameSite: http.SameSiteStrictMode})
	session.writeLifetime(w, now)
	writeReviewerJSON(w, map[string]any{"id": p.ID, "roles": p.Roles, "csrf": csrf})
}
func reviewerDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "Bad request", 400)
		return false
	}
	return true
}
func writeReviewerJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func (h *reviewerHandler) replyError(w http.ResponseWriter, r *http.Request, id, op string, err error) {
	h.store.SecurityAudit(r.Context(), id, op, "denied")
	status := 503
	if errors.Is(err, agency.ErrDenied) {
		status = 403
	}
	if errors.Is(err, agency.ErrNotFound) {
		status = 404
	}
	if errors.Is(err, agency.ErrConflict) {
		status = 400
	}
	http.Error(w, http.StatusText(status), status)
}
