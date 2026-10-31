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
	ReviewRequest(context.Context, agency.ReviewerPrincipal, string, string) error
	SecurityAudit(context.Context, string, string, string)
}
type reviewerSession struct {
	principal     agency.ReviewerPrincipal
	csrf          string
	created, last time.Time
}
type reviewerHandler struct {
	store    ReviewerStore
	origin   string
	staging  bool
	now      func() time.Time
	mu       sync.Mutex
	sessions map[string]reviewerSession
	attempts map[string][]time.Time
}

func NewReviewerHandler(s ReviewerStore, origin string, staging bool, now func() time.Time) http.Handler {
	return &reviewerHandler{store: s, origin: origin, staging: staging, now: now, sessions: map[string]reviewerSession{}, attempts: map[string][]time.Time{}}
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
	now := h.now()
	h.mu.Lock()
	session, ok := h.sessions[cookie.Value]
	if ok && (now.Sub(session.last) >= 15*time.Minute || now.Sub(session.created) >= time.Hour || now.Before(session.last)) {
		delete(h.sessions, cookie.Value)
		ok = false
	}
	if ok {
		session.last = now
		h.sessions[cookie.Value] = session
	}
	h.mu.Unlock()
	if !ok {
		h.store.SecurityAudit(r.Context(), "anonymous", "reviewer_access", "denied")
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "GET" && (r.Header.Get("Origin") != h.origin || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(session.csrf)) != 1) {
		h.store.SecurityAudit(r.Context(), session.principal.ID, "csrf", "denied")
		http.Error(w, "Forbidden", 403)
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
			writeReviewerJSON(w, map[string]any{"id": session.principal.ID, "roles": session.principal.Roles, "csrf": session.csrf})
			return
		}
	}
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
		writeReviewerJSON(w, page)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/reviewer/requests/") && strings.HasSuffix(r.URL.Path, "/decision") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/reviewer/requests/"), "/decision")
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Decision string `json:"decision"`
		}
		if !reviewerDecode(w, r, &in) {
			return
		}
		err := h.store.ReviewRequest(r.Context(), session.principal, id, in.Decision)
		if err != nil {
			h.replyError(w, r, session.principal.ID, "review", err)
			return
		}
		h.store.SecurityAudit(r.Context(), session.principal.ID, "review", "success")
		w.WriteHeader(204)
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
	h.sessions[token] = reviewerSession{p, csrf, now, now}
	h.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "reviewer_session", Value: token, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(h.origin, "https:"), SameSite: http.SameSiteStrictMode})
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
