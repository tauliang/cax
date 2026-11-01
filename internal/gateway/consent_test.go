package gateway

import (
	"fmt"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
	"testing"
	"time"
)

func updateConsent(t *testing.T, f *fixture, session federation.GatewaySession, agency string, generation uint64, active bool) *federation.Envelope {
	t.Helper()
	service := "demo-a"
	if agency == "agency-b" {
		service = "demo-b"
	}
	signed, err := trust.Sign(map[string]any{"context_handle": session.ContextHandle, "agency_id": agency, "service_id": service, "consent_id": "explicit-consent", "generation": generation, "active": active, "issued_at": f.now, "expires_at": session.ExpiresAt}, f.signing, "cax-consent-update+jws")
	check(t, err)
	return &federation.Envelope{Payload: signed}
}
func TestServiceRetirementPreventsAssertionAndSessionResurrection(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	a := issue(t, f, session, "agency-a")
	b := issue(t, f, session, "agency-b")
	stale := requestFor(t, f, session, "agency-a")
	retirement := updateConsent(t, f, session, "agency-a", 2, false)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", retirement), 204)
	if status(t, f, "agency-a", a.SessionID) || !status(t, f, "agency-b", b.SessionID) {
		t.Fatal("retirement did not isolate agency session authority")
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", stale), 400)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", retirement), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, session, "agency-a", 1, true)), 409)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, session, "agency-a", 3, true)), 204)
	var manifest federation.ConsentManifest
	check(t, trust.Verify(stale.ConsentManifest, &f.signing.PublicKey, "cax-consent+jws", &manifest))
	manifest.Generation = 3
	var err error
	stale.ConsentManifest, err = trust.Sign(manifest, f.signing, "cax-consent+jws")
	check(t, err)
	w := f.call(t, "cax", "POST", "/internal/v1/assertions", stale)
	wantStatus(t, w, 200)
	var envelope federation.Envelope
	decode(t, w, &envelope)
	fresh, err := trust.Open(envelope.Payload, f.agencyA.Encryption, &f.g.opts.Keys.Signing.PublicKey, trust.Expect{CSPID: f.g.opts.CSPID, Issuer: federation.GatewayIssuer, Audience: "agency-a", ServiceID: "demo-a", Action: "status", Purpose: "service-status", Nonce: "request-nonce", CallerThumbprint: trust.Thumbprint(f.caller), Now: f.now})
	check(t, err)
	if fresh.Subject != a.Subject || fresh.SessionID == a.SessionID || status(t, f, "agency-a", a.SessionID) || !status(t, f, "agency-a", fresh.SessionID) {
		t.Fatal("reconnection resurrected retired authority or changed account")
	}
	f.now = f.now.Add(time.Hour)
	if status(t, f, "agency-a", fresh.SessionID) {
		t.Fatal("consent survived parent expiry")
	}
}

func TestConsentUpdateRejectsConflictsAndInvalidAuthority(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	envelope := updateConsent(t, f, session, "agency-a", 1, true)
	wantStatus(t, f.call(t, "agency-a", "POST", "/internal/v1/consents", envelope), 403)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", envelope), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", envelope), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, session, "agency-a", 1, false)), 409)
	var valid federation.ConsentUpdate
	check(t, trust.Verify(envelope.Payload, &f.signing.PublicKey, "cax-consent-update+jws", &valid))
	cases := []struct {
		name   string
		change func(*federation.ConsentUpdate)
		code   int
	}{
		{"binding", func(c *federation.ConsentUpdate) { c.ConsentID = "different-consent" }, 409},
		{"expiry-conflict", func(c *federation.ConsentUpdate) { c.ExpiresAt = c.ExpiresAt.Add(-time.Second) }, 409},
		{"service", func(c *federation.ConsentUpdate) { c.ServiceID = "demo-b" }, 400},
		{"agency", func(c *federation.ConsentUpdate) { c.AgencyID = "unknown" }, 400},
		{"generation", func(c *federation.ConsentUpdate) { c.Generation = 0 }, 400},
		{"issued", func(c *federation.ConsentUpdate) { c.IssuedAt = f.now.Add(time.Second) }, 400},
		{"stale-update", func(c *federation.ConsentUpdate) { c.IssuedAt = f.now.Add(-time.Minute) }, 400},
		{"expired", func(c *federation.ConsentUpdate) { c.ExpiresAt = f.now }, 400},
		{"lifetime", func(c *federation.ConsentUpdate) { c.ExpiresAt = f.now.Add(2 * time.Hour) }, 400},
		{"context", func(c *federation.ConsentUpdate) { c.ContextHandle = "unknown-context" }, 401},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := valid
			tc.change(&v)
			signed, err := trust.Sign(v, f.signing, "cax-consent-update+jws")
			check(t, err)
			wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", federation.Envelope{Payload: signed}), tc.code)
		})
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", federation.Envelope{Payload: "invalid"}), 400)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", map[string]string{"unknown": "field"}), 400)
}

func TestConsentUpdateRequiresCompleteStrictSignedSchema(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	var valid map[string]any
	check(t, trust.Verify(updateConsent(t, f, session, "agency-a", 1, true).Payload, &f.signing.PublicKey, "cax-consent-update+jws", &valid))
	for _, key := range []string{"active", "unknown"} {
		t.Run(key, func(t *testing.T) {
			payload := map[string]any{}
			for k, v := range valid {
				payload[k] = v
			}
			if key == "unknown" {
				payload[key] = "extra"
			} else {
				delete(payload, key)
			}
			signed, err := trust.Sign(payload, f.signing, "cax-consent-update+jws")
			check(t, err)
			wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", federation.Envelope{Payload: signed}), 400)
		})
	}
}

func TestConsentMutationRejectsAbsentOrIdleExpiredParent(t *testing.T) {
	for _, expired := range []bool{false, true} {
		for _, active := range []bool{false, true} {
			t.Run(fmt.Sprintf("expired=%t/active=%t", expired, active), func(t *testing.T) {
				f := setup(t)
				session := login(t, f)
				issue(t, f, session, "agency-a")
				if expired {
					f.now = f.now.Add(16 * time.Minute)
				} else {
					f.g.contexts.Delete(session.ContextHandle)
				}
				wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, session, "agency-a", 2, active)), 401)
			})
		}
	}
}
