package agencyhttp

import (
	"crypto/subtle"
	"fmt"
	"io"
	"net/http"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/contracts"
	"net/url"
	"time"
)

func (s *Server) informationStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	state := r.URL.Query().Get("state")
	if !opaqueText(state, 32, 128) {
		invalid(w)
		return
	}
	secret := randomToken()
	challenge := challengeHash(secret)
	if err := s.informationChallenges.Put(secret, challenge); err != nil {
		unavailable(w)
		return
	}
	http.SetCookie(w, s.cookie("cax_"+s.opts.ID+"_information_challenge", secret, 30*time.Second))
	target := s.opts.PortalURL + "/information/complete?" + url.Values{"service_id": {s.opts.ServiceID}, "state": {state}, "challenge": {challenge}}.Encode()
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) informationComplete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	code := r.URL.Query().Get("code")
	cookie, err := r.Cookie("cax_" + s.opts.ID + "_information_challenge")
	if err != nil || !opaqueText(code, 32, 128) || !opaqueText(cookie.Value, 43, 43) {
		denied(w)
		return
	}
	intent, ok := s.informationIntents.Get(code)
	if !ok || !s.opts.Now().Before(intent.ExpiresAt) {
		denied(w)
		return
	}
	challenge, ok := s.informationChallenges.Get(cookie.Value)
	if !ok || subtle.ConstantTimeCompare([]byte(challenge), []byte(intent.Challenge)) != 1 || subtle.ConstantTimeCompare([]byte(challengeHash(cookie.Value)), []byte(intent.Challenge)) != 1 {
		denied(w)
		return
	}
	if _, ok = s.informationIntents.Take(code); !ok {
		denied(w)
		return
	}
	if _, ok = s.informationChallenges.Take(cookie.Value); !ok {
		denied(w)
		return
	}
	active, err := s.contextActive(r.Context(), intent.SessionID)
	if err != nil {
		unavailable(w)
		return
	}
	if !active {
		denied(w)
		return
	}
	current, err := s.opts.Store.GetVersionedRequest(r.Context(), intent.Subject, intent.RequestID)
	if err != nil {
		operationError(w, err)
		return
	}
	if current.State != "information_required" || current.Version != intent.Version || current.PromptVersion != intent.PromptVersion {
		operationError(w, agency.ErrConflict)
		return
	}
	token, csrf := randomToken(), randomToken()
	if err = s.informationSessions.Put(token, informationSession{Subject: intent.Subject, SessionID: intent.SessionID, RequestID: intent.RequestID, CSRF: csrf, Version: intent.Version, PromptVersion: intent.PromptVersion, Proof: intent.Proof}); err != nil {
		unavailable(w)
		return
	}
	http.SetCookie(w, s.cookie("cax_"+s.opts.ID+"_information_session", token, 5*time.Minute))
	http.SetCookie(w, s.cookie("cax_"+s.opts.ID+"_information_challenge", "", -time.Second))
	http.Redirect(w, r, "/information", http.StatusSeeOther)
}

// informationLifecycle clears the response document before a BFCache snapshot and
// reloads it on restoration so the server checks current authority again.
func (s *Server) informationLifecycle(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	io.WriteString(w, `window.addEventListener('pagehide', function(event) { if (event.persisted) { document.querySelector('main').textContent = 'Checking your session when you return.'; } }); window.addEventListener('pageshow', function(event) { if (event.persisted) location.reload(); });`)
}

func (s *Server) informationPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cookie, err := r.Cookie("cax_" + s.opts.ID + "_information_session")
	if err != nil {
		denied(w)
		return
	}
	session, ok := s.informationSessions.Get(cookie.Value)
	if !ok {
		denied(w)
		return
	}
	active, err := s.contextActive(r.Context(), session.SessionID)
	if err != nil {
		unavailable(w)
		return
	}
	if !active {
		denied(w)
		return
	}
	decision, err := s.opts.Store.Authorize(r.Context(), session.Subject, "information_handoff", session.Proof)
	if err != nil {
		unavailable(w)
		return
	}
	if decision.Effect != contracts.EffectAllow || !s.opts.Now().Before(decision.ValidUntil) {
		denied(w)
		return
	}
	if r.Method == http.MethodPost {
		origin := r.Header.Get("Origin")
		if origin != s.opts.PublicURL && !(origin == "null" && r.Header.Get("Sec-Fetch-Site") == "same-origin" && r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document") {
			denied(w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		if err = r.ParseForm(); err != nil || len(r.PostForm) != 3 || len(r.PostForm["csrf"]) != 1 || len(r.PostForm["key"]) != 1 || len(r.PostForm["answer"]) != 1 || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(session.CSRF)) != 1 {
			invalid(w)
			return
		}
		_, err = s.opts.Store.RespondToInformation(r.Context(), session.Subject, session.RequestID, session.PromptVersion, session.Version, r.PostForm.Get("key"), r.PostForm.Get("answer"))
		if err != nil {
			operationError(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<!doctype html><html lang=\"en\"><title>Response received</title><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><script src=\"/information/lifecycle.js\" defer></script><main><h1>Response received</h1><p>Your synthetic response was submitted to the agency.</p></main></html>")
		return
	}
	current, err := s.opts.Store.GetVersionedRequest(r.Context(), session.Subject, session.RequestID)
	if err != nil {
		operationError(w, err)
		return
	}
	if current.State != "information_required" || current.Version != session.Version || current.PromptVersion != session.PromptVersion {
		operationError(w, agency.ErrConflict)
		return
	}
	key := randomToken()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!doctype html><html lang="en"><title>Agency information request</title><meta name="viewport" content="width=device-width, initial-scale=1"><script src="/information/lifecycle.js" defer></script><main><h1>Agency information request</h1><p>This synthetic demo asks you to confirm eligibility. Do not submit real confidential information.</p><form method="post" action="/information"><input type="hidden" name="csrf" value="%s"><input type="hidden" name="key" value="%s"><fieldset><legend>Confirm synthetic eligibility</legend><label><input type="radio" name="answer" value="yes" required>Yes</label><label><input type="radio" name="answer" value="no">No</label></fieldset><button type="submit">Submit response</button></form></main></html>`, session.CSRF, key)
}
