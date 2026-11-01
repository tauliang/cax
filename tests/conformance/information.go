package conformance

import (
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
)

func (r *runner) information() {
	r.test("owned-information-challenge", func() error {
		subject := token()
		request, e := r.create(subject, token())
		if e != nil {
			return e
		}
		if _, e = r.control(Control{Operation: "request-information", RequestID: request.Id, Version: 1, Key: token()}); e != nil {
			return e
		}
		edit := func(in *federation.AgencyRequest) { in.RequestId = &request.Id }
		code, b, e := r.request("/federation/v2/access-requests/"+request.Id, subject, "read_request", edit, nil)
		var v2 agency.VersionedRequest
		if expect(code, 200, e) != nil || strict(b, &v2) != nil || v2.State != "information_required" || v2.Version != 2 {
			return errCase
		}
		code, b, e = r.request("/federation/v1/access-requests/"+request.Id, subject, "read_request", edit, nil)
		var v1 contracts.AccessRequest
		if expect(code, 200, e) != nil || strict(b, &v1) != nil || v1.State != "pending" {
			return errCase
		}
		code, h, e := r.browserGet("/information/start?state=" + token())
		if expect(code, 302, e) != nil {
			return errCase
		}
		q, e := parseLocation(h)
		if e != nil {
			return e
		}
		challenge := q.Get("challenge")
		edit = func(in *federation.AgencyRequest) {
			in.RequestId = &request.Id
			in.ExpectedVersion = ptr(int64(2))
			in.Confirmed = ptr(true)
			in.BrowserChallenge = &challenge
		}
		code, _, e = r.request("/federation/v2/information-intents", token(), "information_handoff", edit, nil)
		if expect(code, 404, e) != nil {
			return errCase
		}
		code, b, e = r.request("/federation/v2/information-intents", subject, "information_handoff", edit, nil)
		var intent federation.LaunchResult
		if expect(code, 200, e) != nil || strict(b, &intent) != nil {
			return errCase
		}
		code, _, e = r.raw(r.client, "GET", r.c.Endpoint+"/information/complete?code="+intent.Intent, nil, false)
		if expect(code, 403, e) != nil {
			return errCase
		}
		code, _, e = r.browserGet("/information/complete?code=" + intent.Intent)
		if expect(code, 303, e) != nil {
			return errCase
		}
		code, _, e = r.browserGet("/information/complete?code=" + intent.Intent)
		if expect(code, 403, e) != nil {
			return errCase
		}
		code, b, e = r.raw(r.browser, "GET", r.c.Endpoint+"/information", nil, false)
		if expect(code, 200, e) != nil {
			return errCase
		}
		csrf := regexp.MustCompile(`name="csrf" value="([A-Za-z0-9_-]+)"`).FindSubmatch(b)
		key := regexp.MustCompile(`name="key" value="([A-Za-z0-9_-]+)"`).FindSubmatch(b)
		if len(csrf) != 2 || len(key) != 2 {
			return errCase
		}
		form := url.Values{"csrf": {string(csrf[1])}, "key": {string(key[1])}, "answer": {"yes"}}
		for range 2 {
			req, e := http.NewRequestWithContext(r.ctx, "POST", r.c.Endpoint+"/information", strings.NewReader(form.Encode()))
			if e != nil {
				return e
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", r.c.Endpoint)
			res, e := r.browser.Do(req)
			if e != nil {
				return e
			}
			io.Copy(io.Discard, io.LimitReader(res.Body, 65537))
			res.Body.Close()
			if res.StatusCode != 200 {
				return errCase
			}
		}
		code, b, e = r.request("/federation/v2/access-requests/"+request.Id, subject, "read_request", func(in *federation.AgencyRequest) { in.RequestId = &request.Id }, nil)
		if expect(code, 200, e) != nil || strict(b, &v2) != nil || v2.State != "pending" || v2.Version != 3 {
			return errCase
		}
		return nil
	})
}
