package conformance

import (
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
)

func ptr[T any](v T) *T { return &v }
func (r *runner) create(subject, key string) (contracts.AccessRequest, error) {
	code, b, e := r.request("/federation/v1/access-requests", subject, "request_access", func(in *federation.AgencyRequest) { in.Confirmed = ptr(true); in.IdempotencyKey = &key }, nil)
	var out contracts.AccessRequest
	if expect(code, 200, e) != nil || strict(b, &out) != nil {
		return out, errCase
	}
	return out, nil
}
func (r *runner) cancel(subject, id, key string, version int64) (int, []byte, error) {
	return r.request("/federation/v2/access-requests/"+id+"/cancel", subject, "cancel_request", func(in *federation.AgencyRequest) {
		in.RequestId = &id
		in.IdempotencyKey = &key
		in.ExpectedVersion = &version
	}, nil)
}
func (r *runner) status(subject, action, version string, alter func(*trust.Assertion)) (contracts.ServiceStatus, error) {
	path := "/federation/" + version + "/authorize"
	if action == "status" {
		path = "/federation/" + version + "/access-status:batch"
	}
	code, b, e := r.request(path, subject, action, nil, alter)
	var out contracts.ServiceStatus
	if expect(code, 200, e) != nil || strict(b, &out) != nil || out.ServiceId != r.c.Service || !time.Now().Before(out.ValidUntil) || out.ValidUntil.Sub(out.CheckedAt) > 120*time.Second || out.CheckedAt.After(time.Now()) {
		return out, errCase
	}
	return out, nil
}
func (r *runner) review(id, decision, key string, version int, schedule *agency.GrantSchedule) (int, []byte, error) {
	return r.op("review", map[string]any{"request_id": id, "decision": decision, "operator": "conformance-synthetic", "expected_version": version, "idempotency_key": key, "schedule": schedule})
}
func (r *runner) lifecycle() {
	r.test("minimal-status-validity-v2", func() error {
		s, e := r.status(token(), "status", "v2", nil)
		if e != nil || s.State != "unconnected" || s.Effect != "action_required" {
			return errCase
		}
		return nil
	})
	r.test("strict-v1-projection", func() error {
		subject := token()
		if e := r.enroll(subject, "active"); e != nil {
			return e
		}
		s, e := r.status(subject, "status", "v1", nil)
		if e != nil || s.GrantDeadline != nil || s.GrantNextAction != nil || s.NextSteps != nil || s.VerificationRequirements != nil {
			return errCase
		}
		return nil
	})
	r.test("owned-create-idempotency", func() error {
		subject, key := token(), token()
		a, e := r.create(subject, key)
		if e != nil {
			return e
		}
		b, e := r.create(subject, key)
		if e != nil || a.Id != b.Id {
			return errCase
		}
		return nil
	})
	r.test("request-cross-owner-read-and-cancel", func() error {
		subject := token()
		a, e := r.create(subject, token())
		if e != nil {
			return e
		}
		code, _, e := r.request("/federation/v2/access-requests/"+a.Id, token(), "read_request", func(in *federation.AgencyRequest) { in.RequestId = &a.Id }, nil)
		if expect(code, 404, e) != nil {
			return errCase
		}
		code, _, e = r.cancel(token(), a.Id, token(), 1)
		if code != 403 && code != 404 {
			return errCase
		}
		return e
	})
	r.test("cancel-idempotency-conflict", func() error {
		subject := token()
		a, e := r.create(subject, token())
		if e != nil {
			return e
		}
		key := token()
		code, first, e := r.cancel(subject, a.Id, key, 1)
		if expect(code, 200, e) != nil {
			return errCase
		}
		code, second, e := r.cancel(subject, a.Id, key, 1)
		if expect(code, 200, e) != nil || string(first) != string(second) {
			return errCase
		}
		b, e := r.create(subject, token())
		if e != nil {
			return e
		}
		code, _, e = r.cancel(subject, b.Id, key, 1)
		return expect(code, 409, e)
	})
	r.test("review-idempotency-conflict", func() error {
		a, e := r.create(token(), token())
		if e != nil {
			return e
		}
		key := token()
		code, _, e := r.review(a.Id, "deny", key, 1, nil)
		if expect(code, 200, e) != nil {
			return errCase
		}
		code, _, e = r.review(a.Id, "approve", key, 1, nil)
		return expect(code, 409, e)
	})
	r.test("cancel-review-race-one-winner", func() error {
		subject := token()
		a, e := r.create(subject, token())
		if e != nil {
			return e
		}
		var codes [2]int
		var errs [2]error
		var wg sync.WaitGroup
		wg.Add(2)
		start := make(chan struct{})
		go func() { defer wg.Done(); <-start; codes[0], _, errs[0] = r.cancel(subject, a.Id, token(), 1) }()
		go func() { defer wg.Done(); <-start; codes[1], _, errs[1] = r.review(a.Id, "approve", token(), 1, nil) }()
		close(start)
		wg.Wait()
		if errs[0] != nil || errs[1] != nil || !((codes[0] == 200 && codes[1] == 409) || (codes[0] == 409 && codes[1] == 200)) {
			return errCase
		}
		code, b, e := r.request("/federation/v2/access-requests/"+a.Id, subject, "read_request", func(in *federation.AgencyRequest) { in.RequestId = &a.Id }, nil)
		var state agency.VersionedRequest
		if expect(code, 200, e) != nil || strict(b, &state) != nil || state.Version != 2 {
			return errCase
		}
		s, e := r.status(subject, "launch", "v2", nil)
		if e != nil {
			return e
		}
		if (state.State == "approved") != (s.Effect == "allow") {
			return errCase
		}
		return nil
	})
	r.test("create-race-single-open-request", func() error {
		subject := token()
		var ids [2]string
		var errors [2]error
		var wg sync.WaitGroup
		wg.Add(2)
		key := token()
		for i := range 2 {
			go func() { defer wg.Done(); a, e := r.create(subject, key); ids[i], errors[i] = a.Id, e }()
		}
		wg.Wait()
		if errors[0] != nil || errors[1] != nil || ids[0] != ids[1] {
			return errCase
		}
		return nil
	})
	r.test("grant-exclusive-expiry-business-clock", func() error {
		subject := token()
		a, e := r.create(subject, token())
		if e != nil {
			return e
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		schedule := &agency.GrantSchedule{StartsAt: now.Add(-time.Second), ExpiresAt: now.Add(10 * time.Second)}
		code, _, e := r.review(a.Id, "approve", token(), 1, schedule)
		if expect(code, 200, e) != nil {
			return errCase
		}
		s, e := r.status(subject, "launch", "v2", nil)
		if e != nil || s.Effect != "allow" || s.ValidUntil.After(schedule.ExpiresAt.Add(time.Second)) {
			return errCase
		}
		if _, e = r.control(Control{Operation: "business-offset", Seconds: 11}); e != nil {
			return e
		}
		defer r.control(Control{Operation: "restore"})
		s, e = r.status(subject, "launch", "v2", nil)
		if e != nil || s.Effect == "allow" || s.State != "expired" {
			return errCase
		}
		return nil
	})
	r.test("grant-revocation-current-authorization", func() error {
		subject := token()
		if e := r.enroll(subject, "active"); e != nil {
			return e
		}
		if _, e := r.status(subject, "status", "v2", nil); e != nil {
			return e
		}
		code, b, e := r.op("inspect", map[string]string{"subject": subject})
		var inspect agency.Inspection
		if expect(code, 200, e) != nil || strict(b, &inspect) != nil {
			return errCase
		}
		code, _, e = r.op("grant", map[string]any{"subject": subject, "decision": "revoke", "expected_version": inspect.Grant.Version, "idempotency_key": token()})
		if expect(code, 200, e) != nil {
			return errCase
		}
		s, e := r.status(subject, "launch", "v2", nil)
		if e != nil || s.Effect == "allow" {
			return errCase
		}
		return nil
	})
	r.test("assurance-no-inferred-proof", func() error {
		subject := token()
		if e := r.enroll(subject, "active"); e != nil {
			return e
		}
		s, e := r.status(subject, "launch", "v2", func(a *trust.Assertion) {
			a.Assurance = federation.Assurance{AAL: 2, MappingVersion: "unknown", Provenance: "requested-acr"}
		})
		if e != nil {
			return e
		}
		if r.c.Profile == "retirement" {
			if s.Effect != "assurance_required" || s.VerificationRequirements == nil {
				return errCase
			}
		} else if s.Effect != "allow" {
			return errCase
		}
		return nil
	})
	r.test("freshness-not-refreshed-by-iat", func() error {
		subject := token()
		if e := r.enroll(subject, "active"); e != nil {
			return e
		}
		s, e := r.status(subject, "launch", "v2", func(a *trust.Assertion) {
			old := time.Now().Add(-2 * time.Minute)
			a.Assurance.AuthTime = &old
			a.Assurance.VerifiedAt = &old
		})
		if e != nil {
			return e
		}
		if r.c.Profile == "retirement" && s.Effect != "assurance_required" {
			return errCase
		}
		return nil
	})
	r.test("business-clock-cannot-refresh-assertions", func() error {
		if _, e := r.control(Control{Operation: "business-offset", Seconds: 100}); e != nil {
			return e
		}
		defer r.control(Control{Operation: "restore"})
		code, _, e := r.request("/federation/v2/access-status:batch", token(), "status", nil, func(a *trust.Assertion) {
			now := time.Now().Add(-2 * time.Minute)
			a.IssuedAt = ptrDate(now)
			a.NotBefore = a.IssuedAt
			a.Expiry = ptrDate(now.Add(time.Minute))
		})
		return expect(code, 403, e)
	})
}
func (r *runner) launch() {
	r.test("browser-bound-single-use-launch", func() error {
		subject := token()
		if e := r.enroll(subject, "active"); e != nil {
			return e
		}
		code, h, e := r.browserGet("/launch/start?state=" + token())
		if expect(code, 302, e) != nil {
			return errCase
		}
		q, e := parseLocation(h)
		if e != nil || len(q.Get("challenge")) != 43 {
			return errCase
		}
		challenge := q.Get("challenge")
		code, b, e := r.request("/federation/v1/launch-intents", subject, "launch", func(in *federation.AgencyRequest) { in.Confirmed = ptr(true); in.BrowserChallenge = &challenge }, nil)
		var intent federation.LaunchResult
		if expect(code, 200, e) != nil || strict(b, &intent) != nil || !time.Now().Before(intent.ExpiresAt) || intent.ExpiresAt.After(time.Now().Add(30*time.Second)) {
			return errCase
		}
		code, _, e = r.raw(r.client, "GET", r.c.Endpoint+"/launch/complete?code="+intent.Intent, nil, false)
		if expect(code, 403, e) != nil {
			return errCase
		}
		code, _, e = r.browserGet("/launch/complete?code=" + intent.Intent)
		if expect(code, 302, e) != nil {
			return errCase
		}
		code, _, e = r.browserGet("/launch/complete?code=" + intent.Intent)
		if expect(code, 403, e) != nil {
			return errCase
		}
		code, _, e = r.browserGet("/resource")
		if expect(code, 200, e) != nil {
			return errCase
		}
		if _, e = r.control(Control{Operation: "withdraw"}); e != nil {
			return e
		}
		defer r.control(Control{Operation: "restore"})
		code, _, e = r.browserGet("/resource")
		return expect(code, 403, e)
	})
	r.test("launch-requires-confirmation-and-challenge", func() error {
		code, _, e := r.request("/federation/v1/launch-intents", token(), "launch", nil, nil)
		return expect(code, 400, e)
	})
}
func ptrDate(t time.Time) *jwt.NumericDate { return jwt.NewNumericDate(t) }
