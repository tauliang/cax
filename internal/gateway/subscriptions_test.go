package gateway

import (
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
	"testing"
	"time"
)

func TestPrivateSubscriptionLeaseTrustedBoundsAndRetirement(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	a := f.g.opts.Agencies["agency-a"]
	a.LifecycleEvents = true
	f.g.opts.Agencies["agency-a"] = a
	f.g.opts.MetadataExpiresAt = f.now.Add(7 * time.Minute)
	request := requestFor(t, f, session, "agency-a")
	var manifest federation.ConsentManifest
	check(t, trust.Verify(request.ConsentManifest, &f.signing.PublicKey, "cax-consent+jws", &manifest))
	manifest.Action = "subscribe"
	manifest.Purpose = "subscribe"
	request.Action = "subscribe"
	request.Purpose = "subscribe"
	request.ConsentManifest, _ = trust.Sign(manifest, f.signing, "cax-consent+jws")
	w := f.call(t, "cax", "POST", "/internal/v1/assertions", request)
	wantStatus(t, w, 200)
	var envelope federation.Envelope
	decode(t, w, &envelope)
	claims, err := trust.Open(envelope.Payload, f.agencyA.Encryption, &f.g.opts.Keys.Signing.PublicKey, trust.Expect{CSPID: f.g.opts.CSPID, Issuer: federation.GatewayIssuer, Audience: "agency-a", ServiceID: "demo-a", Action: "subscribe", Purpose: "subscribe", Nonce: request.Nonce, CallerThumbprint: trust.Thumbprint(f.caller), Now: f.now})
	check(t, err)
	if claims.SubscriptionLease == nil || !claims.SubscriptionLease.ExpiresAt.Equal(f.g.opts.MetadataExpiresAt) || claims.Expiry.Time().Sub(f.now) > time.Minute {
		t.Fatalf("wrong private lease: %+v", claims.SubscriptionLease)
	}
	f.g.opts.MetadataExpiresAt = f.now
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", request), 400)
	f.g.opts.MetadataExpiresAt = f.now.Add(time.Hour)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/consents", updateConsent(t, f, session, "agency-a", 2, false)), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", request), 400)
	if status(t, f, "agency-a", claims.SessionID) {
		t.Fatal("retired subscription session active")
	}
}
