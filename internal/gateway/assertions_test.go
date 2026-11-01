package gateway

import (
	"strings"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
)

func requestFor(t *testing.T, f *fixture, session federation.GatewaySession, agency string) federation.AssertionRequest {
	t.Helper()
	service := "demo-a"
	if agency == "agency-b" {
		service = "demo-b"
	}
	if ctx, ok := f.g.contexts.Peek(session.ContextHandle); ok {
		if _, exists := ctx.Consents[service]; !exists {
			wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, session, agency, 1, true)), 204)
		}
	}
	manifest := federation.ConsentManifest{ContextHandle: session.ContextHandle, AgencyID: agency, ServiceID: service, Action: "status", Purpose: "service-status", ConsentID: "explicit-consent", Generation: 1, IssuedAt: f.now, ExpiresAt: f.now.Add(time.Minute)}
	signed, err := trust.Sign(manifest, f.signing, "cax-consent+jws")
	check(t, err)
	return federation.AssertionRequest{ContextHandle: session.ContextHandle, AgencyId: agency, ServiceId: service, Action: "status", Purpose: "service-status", Nonce: "request-nonce", ConsentManifest: signed}
}

func issue(t *testing.T, f *fixture, session federation.GatewaySession, agency string) trust.Assertion {
	t.Helper()
	request := requestFor(t, f, session, agency)
	w := f.call(t, "cax", "POST", "/internal/v1/assertions", request)
	wantStatus(t, w, 200)
	var envelope federation.Envelope
	decode(t, w, &envelope)
	key := f.agencyA.Encryption
	if agency == "agency-b" {
		key = f.agencyB.Encryption
	}
	assertion, err := trust.Open(envelope.Payload, key, &f.g.opts.Keys.Signing.PublicKey, trust.Expect{CSPID: f.g.opts.CSPID, Issuer: federation.GatewayIssuer, Audience: agency, ServiceID: request.ServiceId, Action: "status", Purpose: "service-status", Nonce: "request-nonce", CallerThumbprint: trust.Thumbprint(f.caller), Now: f.now})
	check(t, err)
	if assertion.SessionID == session.ContextHandle || assertion.Subject == f.p.identity.Subject || strings.Contains(envelope.Payload, f.p.identity.Subject) {
		t.Fatal("upstream or root identity leaked outside gateway")
	}
	return assertion
}

func status(t *testing.T, f *fixture, role, sid string) bool {
	t.Helper()
	w := f.call(t, role, "POST", "/internal/v1/context-status", federation.AgencySessionRequest{SessionID: sid})
	wantStatus(t, w, 200)
	var result federation.ContextStatus
	decode(t, w, &result)
	if strings.Contains(w.Body.String(), "subject") || strings.Contains(w.Body.String(), "assurance") {
		t.Fatal("introspection released identity")
	}
	return result.Active
}

func TestAssertionsAreScopedStableAndLogoutRevokesIntrospection(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	a := issue(t, f, session, "agency-a")
	aAgain := issue(t, f, session, "agency-a")
	b := issue(t, f, session, "agency-b")
	if a.Subject != aAgain.Subject || a.SessionID != aAgain.SessionID || a.ID == aAgain.ID || a.Subject == b.Subject || a.SessionID == b.SessionID {
		t.Fatal("subject/session scoping or assertion nonce uniqueness failed")
	}
	if !status(t, f, "agency-a", a.SessionID) || !status(t, f, "agency-b", b.SessionID) || status(t, f, "agency-a", b.SessionID) || status(t, f, "agency-b", a.SessionID) || status(t, f, "agency-a", "unknown") {
		t.Fatal("agency introspection scope failed")
	}
	second := login(t, f)
	fresh := issue(t, f, second, "agency-a")
	if fresh.Subject != a.Subject || fresh.SessionID == a.SessionID {
		t.Fatal("fresh login changed account subject or reused session")
	}
	w := f.call(t, "cax", "POST", "/internal/v1/logout", federation.ContextRequest{ContextHandle: session.ContextHandle})
	wantStatus(t, w, 204)
	if status(t, f, "agency-a", a.SessionID) || status(t, f, "agency-b", b.SessionID) || !status(t, f, "agency-a", fresh.SessionID) {
		t.Fatal("logout failed to revoke exactly the linked context")
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", requestFor(t, f, session, "agency-a")), 401)
}

func TestAssertionRequiresValidSignedConsentForExactScope(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	good := requestFor(t, f, session, "agency-a")
	cases := []struct {
		name   string
		change func(*federation.AssertionRequest, *federation.ConsentManifest)
	}{
		{"wrong request agency", func(r *federation.AssertionRequest, _ *federation.ConsentManifest) { r.AgencyId = "agency-b" }},
		{"unknown agency", func(r *federation.AssertionRequest, _ *federation.ConsentManifest) { r.AgencyId = "attacker" }},
		{"wrong service", func(r *federation.AssertionRequest, _ *federation.ConsentManifest) { r.ServiceId = "demo-b" }},
		{"operator action", func(r *federation.AssertionRequest, _ *federation.ConsentManifest) { r.Action = "approve" }},
		{"empty nonce", func(r *federation.AssertionRequest, _ *federation.ConsentManifest) { r.Nonce = "" }},
		{"empty purpose", func(r *federation.AssertionRequest, _ *federation.ConsentManifest) { r.Purpose = "" }},
		{"wrong context", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) { m.ContextHandle = "other" }},
		{"wrong manifest agency", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) { m.AgencyID = "agency-b" }},
		{"wrong manifest service", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) { m.ServiceID = "demo-b" }},
		{"wrong manifest action", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) { m.Action = "launch" }},
		{"wrong manifest purpose", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) { m.Purpose = "transaction" }},
		{"empty consent", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) { m.ConsentID = "" }},
		{"expired", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) { m.ExpiresAt = f.now }},
		{"future issued", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) {
			m.IssuedAt = f.now.Add(time.Second)
		}},
		{"overlong lifetime", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) {
			m.ExpiresAt = f.now.Add(61 * time.Second)
		}},
		{"missing issued", func(_ *federation.AssertionRequest, m *federation.ConsentManifest) { m.IssuedAt = time.Time{} }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			r := good
			var manifest federation.ConsentManifest
			check(t, trust.Verify(good.ConsentManifest, &f.signing.PublicKey, "cax-consent+jws", &manifest))
			tt.change(&r, &manifest)
			var err error
			r.ConsentManifest, err = trust.Sign(manifest, f.signing, "cax-consent+jws")
			check(t, err)
			wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", r), 400)
		})
	}
	for _, bad := range []string{"invalid", rawConsent(t, f, "cax-config+jws"), rawConsentOtherKey(t, f)} {
		r := good
		r.ConsentManifest = bad
		wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", r), 400)
	}
}

func TestContextIdleAndAbsoluteExpiryAreIndependent(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	a := issue(t, f, session, "agency-a")
	f.now = f.now.Add(15 * time.Minute)
	if status(t, f, "agency-a", a.SessionID) {
		t.Fatal("context survived idle expiry")
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", requestFor(t, f, session, "agency-a")), 401)
	f = setup(t)
	session = login(t, f)
	a = issue(t, f, session, "agency-a")
	for range 4 {
		f.now = f.now.Add(14 * time.Minute)
		// Current CAX work can renew idle activity; agency introspection cannot.
		_ = issue(t, f, session, "agency-a")
		if !status(t, f, "agency-a", a.SessionID) {
			t.Fatal("active context expired early")
		}
	}
	f.now = f.now.Add(4 * time.Minute)
	if status(t, f, "agency-a", a.SessionID) {
		t.Fatal("idle activity extended absolute lifetime")
	}
}

func TestAssertionExpiryCannotExceedRootContext(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	for range 4 {
		f.now = f.now.Add(14 * time.Minute)
		_ = issue(t, f, session, "agency-a")
	}
	f.now = f.now.Add(3*time.Minute + 30*time.Second)
	a := issue(t, f, session, "agency-a")
	if a.Expiry.Time().After(session.ExpiresAt) || a.Expiry.Time().Sub(a.IssuedAt.Time()) != 30*time.Second {
		t.Fatal("assertion outlived supporting context")
	}
}

func TestAgencyIntrospectionCannotExtendGatewayIdleLifetime(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	a := issue(t, f, session, "agency-a")
	f.now = f.now.Add(14 * time.Minute)
	if !status(t, f, "agency-a", a.SessionID) {
		t.Fatal("root expired before its idle boundary")
	}
	f.now = f.now.Add(time.Minute)
	if status(t, f, "agency-a", a.SessionID) {
		t.Fatal("agency polling extended a gateway session after CAX became idle")
	}
}

func rawConsent(t *testing.T, f *fixture, typ string) string {
	t.Helper()
	token, err := trust.Sign(federation.ConsentManifest{}, f.signing, typ)
	check(t, err)
	return token
}
func rawConsentOtherKey(t *testing.T, f *fixture) string {
	t.Helper()
	token, err := trust.Sign(federation.ConsentManifest{}, f.g.opts.Keys.Signing, "cax-consent+jws")
	check(t, err)
	return token
}

func TestInformationHandoffHasFiniteAssertionAction(t *testing.T) {
	if !allowedAction("information_handoff") || allowedAction("information_handoff_arbitrary") {
		t.Fatal("information handoff action allowlist")
	}
}

func TestInformationAssertionRequiresSignedCapability(t *testing.T) {
	if agencyAllowsAction(Agency{}, "information_handoff") {
		t.Fatal("legacy agency permitted information action")
	}
	if !agencyAllowsAction(Agency{InformationResponse: true}, "information_handoff") {
		t.Fatal("capable agency denied information action")
	}
}
