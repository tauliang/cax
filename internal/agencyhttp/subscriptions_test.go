package agencyhttp

import (
	"encoding/json"
	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
	"strings"
	"testing"
	"time"
)

func TestSubscriptionRequiresLeaseAndCAX(t *testing.T) {
	f := fixtureFor(t, agency.Options{AgencyID: "agency-a"})
	f.opts.LifecycleEvents = true
	var err error
	f.server, err = New(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	sub := federation.Subscription{Handle: strings.Repeat("s", 43), Generation: 1, ExpiresAt: f.opts.Now().Add(10 * time.Minute)}
	in := f.assertion(t, "private-subject", "subscribe", func(a *trust.Assertion) {
		a.SubscriptionLease = &trust.SubscriptionLease{ConsentID: "private-consent", Generation: 1, ExpiresAt: sub.ExpiresAt}
	})
	value := federation.SubscribeRequest{AgencyRequest: in, Subscription: sub}
	if w := f.post(t, "/federation/v2/subscriptions", value, nil); w.Code != 403 {
		t.Fatalf("no caller: %d", w.Code)
	}
	if w := f.post(t, "/federation/v2/subscriptions", value, f.caller); w.Code != 200 {
		t.Fatalf("subscribe: %d %s", w.Code, w.Body)
	}
}

func TestSubscriptionHTTPRejectsUntrustedShapeLeaseAndRetiredContext(t *testing.T) {
	f := fixtureFor(t, agency.Options{AgencyID: "agency-a"})
	f.opts.LifecycleEvents = true
	f.server, _ = New(f.opts)
	good := federation.Subscription{Handle: strings.Repeat("z", 43), Generation: 1, ExpiresAt: f.opts.Now().Add(10 * time.Minute)}
	for _, name := range []string{"missing-lease", "expiry", "generation", "retired", "wrong-caller", "subject-field", "unsubscribe", "noncanonical-handle"} {
		t.Run(name, func(t *testing.T) {
			sub := good
			in := f.assertion(t, "private-canary", "subscribe", func(a *trust.Assertion) {
				if name != "missing-lease" {
					a.SubscriptionLease = &trust.SubscriptionLease{ConsentID: "consent", Generation: 1, ExpiresAt: good.ExpiresAt}
				}
			})
			if name == "expiry" {
				sub.ExpiresAt = sub.ExpiresAt.Add(time.Second)
			}
			if name == "generation" {
				sub.Generation = 2
			}
			f.active.Store(name != "retired")
			if name == "noncanonical-handle" {
				sub.Handle = strings.Repeat(".", 43)
			}
			value := federation.SubscribeRequest{AgencyRequest: in, Subscription: sub}
			caller := f.caller
			if name == "wrong-caller" {
				caller = verifiedCert(t, "operator")
			}
			if name == "noncanonical-handle" {
				if w := f.post(t, "/federation/v2/subscriptions", value, caller); w.Code != 400 {
					t.Fatalf("event-incompatible handle admitted: %d", w.Code)
				}
				return
			}
			if name == "subject-field" {
				b, _ := json.Marshal(value)
				var raw map[string]any
				json.Unmarshal(b, &raw)
				raw["subject"] = "canary"
				if w := f.post(t, "/federation/v2/subscriptions", raw, caller); w.Code != 400 {
					t.Fatal(w.Code)
				}
				return
			}
			if name == "unsubscribe" {
				if w := f.post(t, "/federation/v2/subscriptions/unsubscribe", sub, caller); w.Code != 204 {
					t.Fatal(w.Code)
				}
				if w := f.post(t, "/federation/v2/subscriptions", value, caller); w.Code != 409 {
					t.Fatal(w.Code)
				}
				return
			}
			if w := f.post(t, "/federation/v2/subscriptions", value, caller); w.Code != 403 {
				t.Fatalf("negative accepted: %d", w.Code)
			}
		})
	}
}
