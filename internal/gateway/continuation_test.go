package gateway

import (
	"fmt"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/identity"
	"github.com/tauliang/cax/internal/idme"
	"github.com/tauliang/cax/internal/logingov"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestVerificationRequiresNegotiatedCapabilityBeforeUpstream(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	before := f.p.calls
	w := f.call(t, "cax", "POST", "/internal/v2/verifications", map[string]any{"context_handle": session.ContextHandle, "agency_id": "agency-a", "service_id": "demo-a", "action": "launch", "state": "state", "binding": "browser", "consent_id": "consent", "generation": 1, "intent": "operation", "expires_at": f.now.Add(loginLifetime)})
	wantStatus(t, w, 403)
	if f.p.calls != before {
		t.Fatal("unsupported verification reached provider")
	}
	f.g.opts.VerificationContinuation = true
	a := f.g.opts.Agencies["agency-a"]
	a.ActionRequirements = []federation.ActionRequirement{{Version: "2.0.0", Action: "launch", AcceptedCSPs: []string{"idme"}, AAL: 2, VerificationCapability: "provider_continuation"}}
	f.g.opts.Agencies["agency-a"] = a
	w = f.call(t, "cax", "POST", "/internal/v2/verifications", map[string]any{"context_handle": session.ContextHandle, "agency_id": "agency-a", "service_id": "demo-a", "action": "launch", "state": "state", "binding": "browser", "consent_id": "consent", "generation": 1, "intent": "operation", "expires_at": f.now.Add(loginLifetime)})
	wantStatus(t, w, 403)
	if f.p.calls != before {
		t.Fatal("unregistered provider capability reached upstream")
	}
	if _, ok := any((*logingov.Client)(nil)).(VerificationClient); ok {
		t.Fatal("basic Login.gov claims continuation capability")
	}
	if _, ok := any((*idme.Client)(nil)).(VerificationClient); ok {
		t.Fatal("basic ID.me claims continuation capability")
	}
}

func TestAuthOnlyLoginGovDeniesContinuationWithoutStartingTransaction(t *testing.T) {
	f := setup(t)
	f.g.opts.CSPID = "logingov"
	session := login(t, f)
	f.g.opts.Client = new(logingov.Client)
	f.g.opts.VerificationContinuation = true
	agency := f.g.opts.Agencies["agency-a"]
	agency.ActionRequirements = []federation.ActionRequirement{{Version: "2.0.0", Action: "launch", AcceptedCSPs: []string{"logingov"}, AAL: 2, VerificationCapability: "provider_continuation"}}
	f.g.opts.Agencies["agency-a"] = agency
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, session, "agency-a", 1, true)), 204)
	input := federation.VerificationBinding{
		ContextHandle: session.ContextHandle, AgencyID: "agency-a", ServiceID: "demo-a", Action: "launch",
		ConsentID: "explicit-consent", Generation: 1, Intent: "operation", State: "state", Binding: "browser",
		ExpiresAt: f.now.Add(time.Minute),
	}
	before := f.g.transactions.Len()
	w := f.call(t, "cax", "POST", "/internal/v2/verifications", input)
	wantStatus(t, w, 403)
	var result map[string]any
	decode(t, w, &result)
	if result["code"] != "verification_unsupported" || result["url"] != nil || w.Header().Get("Location") != "" {
		t.Fatal("unsupported Login.gov continuation offered a redirect")
	}
	context, ok := f.g.contexts.Peek(session.ContextHandle)
	if !ok || context.Verification != "" || f.g.verifications.Len() != 0 || f.g.transactions.Len() != before {
		t.Fatal("unsupported Login.gov continuation modified the session or started a transaction")
	}
}

type verificationProvider struct{ *provider }

func (p verificationProvider) SupportsVerification(r federation.ActionRequirement) bool {
	return r.AAL <= 2 && r.IAL == 0 && r.FAL == 0
}
func (p verificationProvider) VerifiedEvidence(i identity.Identity, r federation.ActionRequirement, now time.Time) bool {
	a := i.Assurance
	return a.Provenance == "synthetic:fixture" && a.MappingVersion == "synthetic-validated-v1" && a.AAL >= r.AAL && a.AuthTime != nil && a.VerifiedAt != nil && !a.VerifiedAt.After(now) && !a.AuthTime.After(*a.VerifiedAt) && (r.MaxAuthAgeSeconds == 0 || now.Before(a.AuthTime.Add(time.Duration(r.MaxAuthAgeSeconds)*time.Second)))
}
func verificationSetup(t *testing.T) (*fixture, federation.GatewaySession, federation.VerificationBinding) {
	f := setup(t)
	session := login(t, f)
	f.g.opts.VerificationContinuation = true
	f.g.opts.Client = verificationProvider{f.p}
	a := f.g.opts.Agencies["agency-a"]
	a.ActionRequirements = []federation.ActionRequirement{{Version: "2.0.0", Action: "launch", AcceptedCSPs: []string{"idme"}, AAL: 2, MaxAuthAgeSeconds: 60, VerificationCapability: "provider_continuation"}}
	f.g.opts.Agencies["agency-a"] = a
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, session, "agency-a", 1, true)), 204)
	return f, session, federation.VerificationBinding{ContextHandle: session.ContextHandle, AgencyID: "agency-a", ServiceID: "demo-a", Action: "launch", ConsentID: "explicit-consent", Generation: 1, Intent: "original-operation", State: "verification-state", Binding: "browser-binding", ExpiresAt: f.now.Add(5 * time.Minute)}
}
func startVerification(t *testing.T, f *fixture, input federation.VerificationBinding) (federation.VerificationStart, *http.Cookie) {
	w := f.call(t, "cax", "POST", "/internal/v2/verifications", input)
	wantStatus(t, w, 200)
	var start federation.VerificationStart
	decode(t, w, &start)
	w = f.call(t, "", "GET", "/auth/start?transaction="+start.Transaction, nil)
	wantStatus(t, w, 303)
	return start, w.Result().Cookies()[0]
}
func finishVerification(t *testing.T, f *fixture, start federation.VerificationStart, cookie *http.Cookie) federation.VerificationComplete {
	f.p.identity.Assurance = federation.Assurance{AAL: 2, AuthTime: &f.now, VerifiedAt: &f.now, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1"}
	w := f.call(t, "", "GET", "/auth/idme/callback?state="+f.p.state+"&code=provider-code", nil, cookie)
	wantStatus(t, w, 303)
	u, err := url.Parse(w.Header().Get("Location"))
	check(t, err)
	if u.Path != "/verification/complete" {
		t.Fatal("wrong return path")
	}
	return federation.VerificationComplete{Handle: start.Handle, Code: u.Query().Get("code"), State: "verification-state", Binding: "browser-binding"}
}
func TestVerificationSameAccountReplacementPreservesBoundsAndRecovery(t *testing.T) {
	f, old, input := verificationSetup(t)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, old, "agency-b", 1, true)), 204)
	start, cookie := startVerification(t, f, input)
	completed := finishVerification(t, f, start, cookie)
	w := f.call(t, "cax", "POST", "/internal/v2/verifications/complete", completed)
	wantStatus(t, w, 200)
	var next federation.GatewaySession
	decode(t, w, &next)
	if next.ContextHandle == old.ContextHandle || !next.ExpiresAt.Equal(old.ExpiresAt) {
		t.Fatal("replacement renewed parent")
	}
	c, ok := f.g.contexts.Peek(next.ContextHandle)
	if !ok || len(c.Consents) != 2 || !c.Consents["demo-a"].ExpiresAt.Equal(old.ExpiresAt) {
		t.Fatal("valid consent lost or renewed")
	}
	if strings.Contains(w.Body.String(), "synthetic") || strings.Contains(w.Body.String(), "subject") {
		t.Fatal("private evidence escaped")
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications/complete", completed), 400)
	w = f.call(t, "cax", "POST", "/internal/v2/verifications/recover", completed)
	wantStatus(t, w, 200)
	var recovered federation.GatewaySession
	decode(t, w, &recovered)
	if recovered != next {
		t.Fatal("recovery changed result")
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/logout", federation.ContextRequest{ContextHandle: old.ContextHandle}), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications/recover", completed), 400)
	if _, ok := f.g.contexts.Peek(next.ContextHandle); ok {
		t.Fatal("old logout failed to revoke replacement")
	}
}
func TestVerificationBindingAndRetirementMatrix(t *testing.T) {
	for _, kind := range []string{"user", "issuer", "evidence", "withdrawal", "logout", "restart", "expiry", "browser", "action", "audience", "consent", "generation", "context"} {
		t.Run(kind, func(t *testing.T) {
			f, old, in := verificationSetup(t)
			switch kind {
			case "action":
				in.Action = "request_access"
			case "audience":
				in.AgencyID = "agency-b"
			case "consent":
				in.ConsentID = "other"
			case "generation":
				in.Generation++
			case "context":
				in.ContextHandle = "other"
			}
			if kind == "action" || kind == "audience" || kind == "consent" || kind == "generation" || kind == "context" {
				w := f.call(t, "cax", "POST", "/internal/v2/verifications", in)
				if w.Code != 400 && w.Code != 403 {
					t.Fatal(w.Code)
				}
				return
			}
			start, cookie := startVerification(t, f, in)
			if kind == "browser" {
				wantStatus(t, f.call(t, "", "GET", "/auth/idme/callback?state="+f.p.state+"&code=provider-code", nil, &http.Cookie{Name: "gw_login", Value: "wrong"}), 400)
				return
			}
			if kind == "user" {
				f.p.identity.Subject = "other-user"
			}
			if kind == "issuer" {
				f.p.identity.Issuer = "other-issuer"
			}
			completed := finishVerification(t, f, start, cookie)
			switch kind {
			case "evidence":
				v, _ := f.g.completions.Take(completed.Code)
				v.Identity.Assurance.MappingVersion = "unknown"
				check(t, f.g.completions.Put(completed.Code, v))
			case "withdrawal":
				wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, old, "agency-a", 2, false)), 204)
			case "logout":
				wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/logout", federation.ContextRequest{ContextHandle: old.ContextHandle}), 204)
			case "restart":
				f.g.epoch.Add(1)
			case "expiry":
				f.now = f.now.Add(5 * time.Minute)
			}
			wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications/complete", completed), 400)
		})
	}
}

func TestVerificationCapacityTTLAndConcurrentConsume(t *testing.T) {
	t.Run("capacity", func(t *testing.T) {
		f, _, input := verificationSetup(t)
		for i := 0; i < 10000; i++ {
			check(t, f.g.verifications.Put(fmt.Sprint(i), verification{}))
		}
		wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications", input), 503)
		f.now = f.now.Add(5 * time.Minute)
		if f.g.verifications.Len() != 0 {
			t.Fatal("continuation capacity not reclaimed at exclusive TTL")
		}
	})
	t.Run("parent-consent-cap", func(t *testing.T) {
		f, old, input := verificationSetup(t)
		f.g.contexts.Update(old.ContextHandle, func(c privateContext) privateContext {
			c.Consents["demo-a"] = federation.ConsentUpdate{ContextHandle: old.ContextHandle, AgencyID: "agency-a", ServiceID: "demo-a", ConsentID: input.ConsentID, Generation: 1, Active: true, ExpiresAt: f.now.Add(30 * time.Second)}
			return c
		})
		start, cookie := startVerification(t, f, input)
		if !start.ExpiresAt.Equal(f.now.Add(30 * time.Second)) {
			t.Fatal("supporting consent did not bound continuation")
		}
		completed := finishVerification(t, f, start, cookie)
		f.now = f.now.Add(30 * time.Second)
		wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications/complete", completed), 400)
	})
	t.Run("one-winner", func(t *testing.T) {
		f, _, input := verificationSetup(t)
		start, cookie := startVerification(t, f, input)
		completed := finishVerification(t, f, start, cookie)
		var wg sync.WaitGroup
		var winners atomic.Int32
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				w := f.call(t, "cax", "POST", "/internal/v2/verifications/complete", completed)
				if w.Code == 200 {
					winners.Add(1)
				} else if w.Code != 400 {
					t.Errorf("unexpected consume status %d", w.Code)
				}
			}()
		}
		wg.Wait()
		if winners.Load() != 1 {
			t.Fatal("completion was not single-use")
		}
	})
}
func TestVerificationOldHandleWithdrawsOnlyAndResultIsBound(t *testing.T) {
	f, old, input := verificationSetup(t)
	start, cookie := startVerification(t, f, input)
	completed := finishVerification(t, f, start, cookie)
	w := f.call(t, "cax", "POST", "/internal/v2/verifications/complete", completed)
	wantStatus(t, w, 200)
	var next federation.GatewaySession
	decode(t, w, &next)
	for _, change := range []func(*federation.VerificationComplete){func(r *federation.VerificationComplete) { r.Binding = "wrong-browser" }, func(r *federation.VerificationComplete) { r.State = "wrong-flow" }, func(r *federation.VerificationComplete) { r.Code = "wrong-code" }} {
		bad := completed
		change(&bad)
		wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications/recover", bad), 400)
	}
	wantStatus(t, f.call(t, "agency-a", "POST", "/internal/v2/verifications/recover", completed), 403)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, old, "agency-a", 2, true)), 401)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, old, "agency-a", 2, false)), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications/recover", completed), 400)
	c, _ := f.g.contexts.Peek(next.ContextHandle)
	if c.Consents["demo-a"].Active {
		t.Fatal("withdrawal did not revoke replacement")
	}
}
func TestVerificationLostBrowserRedirectAndProviderCancellationKeepOldContext(t *testing.T) {
	for _, kind := range []string{"lost-redirect", "cancel", "provider-failure"} {
		t.Run(kind, func(t *testing.T) {
			f, old, input := verificationSetup(t)
			start, cookie := startVerification(t, f, input)
			query := "&code=provider-code"
			if kind == "cancel" {
				query = "&error=access_denied"
			}
			if kind == "provider-failure" {
				query = "&error=server_error"
			}
			path := "/auth/idme/callback?state=" + f.p.state + query
			wantStatus(t, f.call(t, "", "GET", path, nil, cookie), 303)
			wantStatus(t, f.call(t, "", "GET", path, nil, cookie), 400)
			c, ok := f.g.contexts.Peek(old.ContextHandle)
			if !ok || c.Replacement != "" || !c.Consents["demo-a"].Active {
				t.Fatal("provider callback changed old authority before CAX redemption")
			}
			if !f.g.liveVerification(start.Handle) {
				t.Fatal("valid precommit context lost")
			}
		})
	}
}
func TestVerificationUsesGlobalMinimaAndImmutableNegotiatedRules(t *testing.T) {
	f, _, in := verificationSetup(t)
	a := f.g.opts.Agencies["agency-a"]
	a.MinAAL = 3
	f.g.opts.Agencies["agency-a"] = a
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications", in), 403)
	opts := f.g.opts
	opts.VerificationContinuation = false
	if _, err := New(opts); err == nil {
		t.Fatal("new rule admitted without negotiation")
	}
	opts.VerificationContinuation = true
	g, err := New(opts)
	check(t, err)
	a.ActionRequirements[0].AcceptedCSPs[0] = "logingov"
	if g.opts.Agencies["agency-a"].ActionRequirements[0].AcceptedCSPs[0] != "idme" {
		t.Fatal("mutable caller configuration changed bound rule")
	}
}
func TestVerificationNewFlowInvalidatesPriorUnconsumedReturn(t *testing.T) {
	f, _, in := verificationSetup(t)
	first, cookie := startVerification(t, f, in)
	completed := finishVerification(t, f, first, cookie)
	in.State = "new-explicit-flow"
	w := f.call(t, "cax", "POST", "/internal/v2/verifications", in)
	wantStatus(t, w, 200)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v2/verifications/complete", completed), 400)
}
func TestVerificationRevocationLinkIsBoundToOriginalAuthenticatedCaller(t *testing.T) {
	f, old, in := verificationSetup(t)
	start, cookie := startVerification(t, f, in)
	completed := finishVerification(t, f, start, cookie)
	w := f.call(t, "cax", "POST", "/internal/v2/verifications/complete", completed)
	wantStatus(t, w, 200)
	var next federation.GatewaySession
	decode(t, w, &next)
	f.caller.Raw = []byte("different-CAX-certificate")
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/logout", federation.ContextRequest{ContextHandle: old.ContextHandle}), 403)
	if _, ok := f.g.contexts.Peek(next.ContextHandle); !ok {
		t.Fatal("different caller followed revocation link")
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, old, "agency-a", 2, false)), 401)
}
