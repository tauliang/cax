package conformance

import (
	"encoding/json"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
)

func (r *runner) events() {
	r.test("signed-change-invalidations-and-withdrawal", func() error {
		subject := token()
		expiry := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
		sub := federation.Subscription{Handle: token(), Generation: 1, ExpiresAt: expiry}
		lease := trust.SubscriptionLease{ConsentID: token(), Generation: 1, ExpiresAt: expiry}
		makeInput := func() (federation.SubscribeRequest, error) {
			in, e := r.input(subject, "subscribe", func(a *trust.Assertion) { a.SubscriptionLease = &lease })
			return federation.SubscribeRequest{AgencyRequest: in, Subscription: sub}, e
		}
		in, e := makeInput()
		if e != nil {
			return e
		}
		code, _, e := r.send(r.client, "/federation/v2/subscriptions", in)
		if expect(code, 200, e) != nil {
			return errCase
		}
		a, e := r.create(subject, token())
		if e != nil {
			return e
		}
		code, _, e = r.review(a.Id, "approve", token(), 1, nil)
		if expect(code, 200, e) != nil {
			return errCase
		}
		b, e := r.control(Control{Operation: "events"})
		if e != nil {
			return e
		}
		var tokens []string
		if json.Unmarshal(b, &tokens) != nil || len(tokens) < 2 {
			return errCase
		}
		seen := map[string]bool{}
		request, grant := false, false
		for _, signed := range tokens {
			event, e := trust.VerifyLifecycle(signed, r.signing, r.c.Agency, r.c.Service, time.Now())
			if e != nil || seen[event.Id] || event.SubscriptionHandle != sub.Handle || event.ConsentGeneration != 1 || event.ExpiresAt.After(expiry) || event.AggregateVersion < 1 {
				return errCase
			}
			seen[event.Id] = true
			request = request || event.Type == "request-changed"
			grant = grant || event.Type == "grant-changed"
		}
		if !request || !grant {
			return errCase
		}
		code, _, e = r.send(r.client, "/federation/v2/subscriptions/unsubscribe", sub)
		if expect(code, 204, e) != nil {
			return errCase
		}
		in, e = makeInput()
		if e != nil {
			return e
		}
		code, _, e = r.send(r.client, "/federation/v2/subscriptions", in)
		if expect(code, 409, e) != nil {
			return errCase
		}
		b, e = r.control(Control{Operation: "events"})
		if e != nil || json.Unmarshal(b, &tokens) != nil || len(tokens) != 0 {
			return errCase
		}
		return nil
	})
	r.test("subscription-rejects-untrusted-expiry", func() error {
		expiry := time.Now().UTC().Add(time.Minute)
		in, e := r.input(token(), "subscribe", func(a *trust.Assertion) {
			a.SubscriptionLease = &trust.SubscriptionLease{ConsentID: token(), Generation: 1, ExpiresAt: expiry}
		})
		if e != nil {
			return e
		}
		code, _, e := r.send(r.client, "/federation/v2/subscriptions", federation.SubscribeRequest{AgencyRequest: in, Subscription: federation.Subscription{Handle: token(), Generation: 1, ExpiresAt: expiry.Add(time.Minute)}})
		return expect(code, 403, e)
	})
}
