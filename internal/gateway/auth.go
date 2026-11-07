package gateway

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
)

func (g *Gateway) startTransaction(w http.ResponseWriter, r *http.Request) {
	caller, ok := caxCaller(w, r)
	if !ok {
		return
	}
	var request federation.LoginRequest
	if !transport.Decode(w, r, &request) {
		return
	}
	if !bounded(request.State) || !bounded(request.Binding) || request.ReturnURL != g.opts.PortalURL+"/auth/complete" {
		invalidLogin(w)
		return
	}
	token := opaque()
	g.resetMu.Lock()
	err := g.transactions.Put(token, loginTransaction{State: request.State, Binding: binding(request.Binding), Caller: caller, ExpiresAt: g.opts.Now().Add(loginLifetime), Epoch: g.epoch.Load()})
	g.resetMu.Unlock()
	if err != nil {
		unavailable(w)
		return
	}
	transport.JSON(w, 200, federation.LoginStart{Transaction: token})
}

func (g *Gateway) flowCookie(value string, clear bool) *http.Cookie {
	cookie := &http.Cookie{Name: "gw_login", Value: value, Path: "/auth", HttpOnly: true, Secure: strings.HasPrefix(g.opts.PublicURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: int(loginLifetime / time.Second)}
	if clear {
		cookie.MaxAge = -1
		cookie.Expires = time.Unix(1, 0)
	}
	return cookie
}

func (g *Gateway) startAuthentication(w http.ResponseWriter, r *http.Request) {
	if g.opts.Client == nil {
		unavailable(w)
		return
	}
	transaction := r.URL.Query().Get("transaction")
	if !bounded(transaction) {
		invalidLogin(w)
		return
	}
	original, ok := g.transactions.Take(transaction)
	if !ok || (original.Verification != "" && !g.liveVerification(original.Verification)) || original.Epoch != g.epoch.Load() || !g.opts.Now().Before(original.ExpiresAt) {
		invalidLogin(w)
		return
	}
	state, nonce, verifier, cookie := opaque(), opaque(), opaque(), opaque()
	if err := g.providerTransactions.Put(state, providerTransaction{Original: original, CookieBinding: binding(cookie), Nonce: nonce, Verifier: verifier}); err != nil {
		unavailable(w)
		return
	}
	http.SetCookie(w, g.flowCookie(cookie, false))
	http.Redirect(w, r, g.opts.Client.AuthURL(state, nonce, verifier), http.StatusSeeOther)
}

func (g *Gateway) callback(w http.ResponseWriter, r *http.Request) {
	if g.opts.Client == nil {
		unavailable(w)
		return
	}
	state := r.URL.Query().Get("state")
	cookie, err := r.Cookie("gw_login")
	if err != nil || !bounded(state) || !bounded(cookie.Value) {
		invalidLogin(w)
		return
	}
	transaction, ok := g.providerTransactions.Get(state)
	if !ok || transaction.Original.Epoch != g.epoch.Load() || !g.opts.Now().Before(transaction.Original.ExpiresAt) || !equal(transaction.CookieBinding, binding(cookie.Value)) {
		invalidLogin(w)
		return
	}
	transaction, ok = g.providerTransactions.Take(state)
	if !ok {
		invalidLogin(w)
		return
	}
	http.SetCookie(w, g.flowCookie("", true))
	if providerError := r.URL.Query().Get("error"); providerError != "" {
		code := "authentication_failed"
		if providerError == "access_denied" {
			code = "cancelled"
		}
		g.finish(w, r, transaction.Original, "", code)
		return
	}
	code := r.URL.Query().Get("code")
	if !bounded(code) {
		g.finish(w, r, transaction.Original, "", "authentication_failed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	identity, err := g.opts.Client.Complete(ctx, code, transaction.Nonce, transaction.Verifier)
	g.resetMu.Lock()
	if err != nil || transaction.Original.Epoch != g.epoch.Load() || !bounded(identity.Issuer) || !bounded(identity.Subject) || !g.opts.Now().Before(transaction.Original.ExpiresAt) {
		g.resetMu.Unlock()
		g.finish(w, r, transaction.Original, "", "authentication_failed")
		return
	}
	completionCode := opaque()
	err = g.completions.Put(completionCode, completion{Original: transaction.Original, Identity: identity})
	g.resetMu.Unlock()
	if err != nil {
		unavailable(w)
		return
	}
	g.finish(w, r, transaction.Original, completionCode, "")
}

func (g *Gateway) finish(w http.ResponseWriter, r *http.Request, transaction loginTransaction, code, reason string) {
	query := url.Values{"state": {transaction.State}}
	path := "/auth/complete"
	if transaction.Verification != "" {
		path = "/verification/complete"
	}
	if code != "" {
		query.Set("code", code)
	} else {
		query.Set("error", reason)
	}
	http.Redirect(w, r, g.opts.PortalURL+path+"?"+query.Encode(), http.StatusSeeOther)
}

func (g *Gateway) redeem(w http.ResponseWriter, r *http.Request) {
	caller, ok := caxCaller(w, r)
	if !ok {
		return
	}
	var request federation.RedeemRequest
	if !transport.Decode(w, r, &request) {
		return
	}
	if !bounded(request.Code) || !bounded(request.State) || !bounded(request.Binding) {
		invalidLogin(w)
		return
	}
	g.resetMu.Lock()
	defer g.resetMu.Unlock()
	completed, ok := g.completions.Get(request.Code)
	if !ok || completed.Original.Verification != "" || completed.Original.Epoch != g.epoch.Load() || !g.opts.Now().Before(completed.Original.ExpiresAt) || !equal(completed.Original.State, request.State) || !equal(completed.Original.Binding, binding(request.Binding)) || !equal(completed.Original.Caller, caller) {
		invalidLogin(w)
		return
	}
	completed, ok = g.completions.Take(request.Code)
	if !ok {
		invalidLogin(w)
		return
	}
	handle := opaque()
	ctx := privateContext{Identity: completed.Identity, ExpiresAt: g.opts.Now().Add(contextLifetime)}
	if err := g.contexts.Put(handle, ctx); err != nil {
		unavailable(w)
		return
	}
	transport.JSON(w, 200, sessionResponse(handle, ctx))
}
