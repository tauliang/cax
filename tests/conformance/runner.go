package conformance

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

func token() string { return rand.Text() + rand.Text() }

var errCase = errors.New("expected contract outcome not observed")

type runner struct {
	ctx                       context.Context
	c                         Config
	client, operator, browser *http.Client
	gateway                   trust.Keys
	signing                   *ecdsa.PublicKey
	encryption                *rsa.PublicKey
	thumb                     string
	report                    Report
}

func Run(ctx context.Context, c Config) Report {
	r := &runner{ctx: ctx, c: c, report: Report{Version: "1.0.0", Profile: c.Profile, Provider: c.Provider, StartedAt: time.Now().UTC(), Passed: true, Cases: []Case{}}}
	defer func() {
		for _, client := range []*http.Client{r.client, r.operator, r.browser} {
			if client != nil {
				client.CloseIdleConnections()
			}
		}
	}()
	r.test("configuration", func() error {
		b, e := json.Marshal(c)
		if e != nil {
			return e
		}
		if _, e = ReadConfig(bytes.NewReader(b)); e != nil {
			return e
		}
		id, e := transport.LoadIdentity(c.PKI, "cax")
		if e != nil {
			return e
		}
		r.client = id.Client(r.c.Agency)
		r.client.Timeout = 2 * time.Second
		r.thumb = trust.Thumbprint(id.Certificate.Leaf)
		op, e := transport.LoadIdentity(c.PKI, "operator")
		if e != nil {
			return e
		}
		r.operator = op.Client(r.c.Agency)
		r.operator.Timeout = 2 * time.Second
		r.browser = id.Client(r.c.Agency)
		r.browser.Jar, _ = cookiejar.New(nil)
		r.gateway, e = trust.LoadKeys(c.GatewayKeys)
		if e != nil {
			return e
		}
		var ok bool
		r.signing, ok = c.Signing.Key.(*ecdsa.PublicKey)
		if !ok {
			return errCase
		}
		r.encryption, ok = c.Encryption.Key.(*rsa.PublicKey)
		if !ok {
			return errCase
		}
		return nil
	})
	if !r.report.Passed {
		return r.report
	}
	r.test("signed-metadata-negotiation", func() error {
		code, b, e := r.raw(r.client, "GET", c.Endpoint+"/.well-known/cax-adapter", nil, false)
		if e != nil || code != 200 {
			return errCase
		}
		var env federation.Envelope
		var m Metadata
		var authenticated json.RawMessage
		if strict(b, &env) != nil || trust.Verify(env.Payload, r.signing, "cax-adapter-metadata+jws", &authenticated) != nil || strict(authenticated, &m) != nil {
			return errCase
		}
		if m.Version != "1.0.0" || m.Agency != c.Agency || m.Service != c.Service || m.Endpoint != c.Endpoint || !time.Now().Before(m.ExpiresAt) || m.ExpiresAt.After(time.Now().Add(120*time.Second)) {
			return errCase
		}
		// The mandatory floor is compiled in. Config cannot remove cases.
		required := slices.Clone(Required)
		for _, v := range c.Required {
			if !slices.Contains(required, v) {
				required = append(required, v)
			}
		}
		n := Negotiate(m.Versions, m.Capabilities, required, c.Optional)
		r.report.Cases = append(r.report.Cases, n.Cases...)
		if !n.Passed {
			return errCase
		}
		return nil
	})
	if !r.report.Passed {
		return r.report
	}
	r.providerBoundary()
	r.security()
	r.certificates()
	r.lifecycle()
	r.launch()
	r.information()
	r.events()
	return r.report
}
func (r *runner) test(name string, f func() error) {
	c := Case{Name: name, Required: true, Status: "pass"}
	if e := f(); e != nil {
		c.Status = "fail"
		c.Detail = "expected contract outcome not observed"
		r.report.Passed = false
	}
	r.report.Cases = append(r.report.Cases, c)
}
func (r *runner) raw(client *http.Client, method, target string, b []byte, operator bool) (int, []byte, error) {
	req, e := http.NewRequestWithContext(r.ctx, method, target, bytes.NewReader(b))
	if e != nil {
		return 0, nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	if operator {
		req.Header.Set("Authorization", "Bearer "+r.c.OperatorToken)
	}
	res, e := client.Do(req)
	if e != nil {
		return 0, nil, e
	}
	defer res.Body.Close()
	out, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	if len(out) > 65536 {
		return res.StatusCode, nil, errCase
	}
	return res.StatusCode, out, e
}
func (r *runner) proof() federation.Assurance {
	if r.c.Provider != "synthetic" {
		return federation.Assurance{Provenance: "fixture:auth-only", MappingVersion: "unknown"}
	}
	now := time.Now().UTC().Add(-time.Second)
	return federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &now, VerifiedAt: &now}
}
func (r *runner) input(subject, action string, alter func(*trust.Assertion)) (federation.AgencyRequest, error) {
	now := time.Now().UTC()
	nonce := token()
	purpose := action
	if action == "status" || action == "view_status" || action == "read_request" {
		purpose = "status"
	}
	a := trust.Assertion{Claims: jwt.Claims{Issuer: federation.GatewayIssuer, Subject: subject, Audience: jwt.Audience{r.c.Agency}, ID: token(), IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(60 * time.Second))}, CSPID: r.c.Provider, AgencyID: r.c.Agency, ServiceID: r.c.Service, Action: action, Purpose: purpose, Nonce: nonce, SessionID: token(), Assurance: r.proof(), Confirmation: trust.Confirmation{Thumbprint: r.thumb}}
	if alter != nil {
		alter(&a)
	}
	sealed, e := trust.Seal(a, r.gateway.Signing, r.encryption)
	return federation.AgencyRequest{ServiceId: r.c.Service, Action: action, Assertion: sealed, Nonce: nonce}, e
}
func (r *runner) send(client *http.Client, path string, in any) (int, []byte, error) {
	b, e := json.Marshal(in)
	if e != nil {
		return 0, nil, e
	}
	return r.raw(client, "POST", r.c.Endpoint+path, b, false)
}
func (r *runner) request(path, subject, action string, edit func(*federation.AgencyRequest), alter func(*trust.Assertion)) (int, []byte, error) {
	in, e := r.input(subject, action, alter)
	if e != nil {
		return 0, nil, e
	}
	if edit != nil {
		edit(&in)
	}
	code, b, e := r.send(r.client, path, in)
	if e == nil && code != 200 {
		var failure contracts.APIError
		if strict(b, &failure) != nil || bytes.Contains(b, []byte(subject)) || bytes.Contains(b, []byte(in.Assertion)) {
			return code, nil, errCase
		}
	}
	if e != nil || code != 200 {
		return code, b, e
	}
	var env federation.Envelope
	var response federation.Response
	var authenticated json.RawMessage
	if strict(b, &env) != nil || trust.Verify(env.Payload, r.signing, "cax-agency-response+jws", &authenticated) != nil || strict(authenticated, &response) != nil || response.Issuer != r.c.Agency || response.Audience != federation.PortalAudience || response.Nonce != in.Nonce || response.ServiceID != r.c.Service || response.IssuedAt.After(time.Now()) || !time.Now().Before(response.ExpiresAt) || response.ExpiresAt.Sub(response.IssuedAt) > 120*time.Second {
		return code, nil, errCase
	}
	if bytes.Contains(response.Data, []byte(subject)) || bytes.Contains(response.Data, []byte("synthetic:fixture")) {
		return code, nil, errCase
	}
	return code, response.Data, nil
}
func (r *runner) control(in Control) ([]byte, error) {
	b, _ := json.Marshal(in)
	code, out, e := r.raw(r.operator, "POST", r.c.ControlURL+"/control", b, true)
	if e != nil || code != 200 {
		return nil, errCase
	}
	return out, nil
}
func (r *runner) op(operation string, in any) (int, []byte, error) {
	b, _ := json.Marshal(in)
	return r.raw(r.operator, "POST", r.c.Endpoint+"/operator/"+operation, b, true)
}
func (r *runner) enroll(subject, state string) error {
	code, _, e := r.op("enroll", map[string]any{"subject": subject, "state": state})
	if e != nil || code != 200 {
		return errCase
	}
	return nil
}
func expect(code, want int, e error) error {
	if e != nil || code != want {
		return fmt.Errorf("%w: HTTP %d (expected %d)", errCase, code, want)
	}
	return nil
}
func (r *runner) security() {
	for _, tc := range []struct {
		name  string
		alter func(*trust.Assertion)
	}{
		{"wrong-audience", func(a *trust.Assertion) {
			other := "agency-b"
			if a.AgencyID == other {
				other = "agency-a"
			}
			a.AgencyID = other
			a.Audience = jwt.Audience{other}
		}},
		{"wrong-issuer", func(a *trust.Assertion) { a.Issuer = "urn:other" }},
		{"wrong-action", func(a *trust.Assertion) { a.Action = "launch" }},
		{"wrong-purpose", func(a *trust.Assertion) { a.Purpose = "launch" }},
		{"wrong-caller-binding", func(a *trust.Assertion) { a.Confirmation.Thumbprint = strings.Repeat("A", 43) }},
		{"wrong-nonce", func(a *trust.Assertion) { a.Nonce = token() }},
		{"wrong-service", func(a *trust.Assertion) { a.ServiceID = "unrelated" }},
		{"wrong-provider", func(a *trust.Assertion) {
			a.CSPID = "idme"
			if r.c.Provider == "idme" {
				a.CSPID = "logingov"
			}
		}},
		{"expired-assertion", func(a *trust.Assertion) {
			now := time.Now().Add(-time.Minute)
			a.IssuedAt = jwt.NewNumericDate(now.Add(-time.Second))
			a.NotBefore = a.IssuedAt
			a.Expiry = jwt.NewNumericDate(now)
		}},
		{"future-assertion", func(a *trust.Assertion) {
			now := time.Now().Add(time.Minute)
			a.IssuedAt = jwt.NewNumericDate(now)
			a.NotBefore = a.IssuedAt
			a.Expiry = jwt.NewNumericDate(now.Add(time.Minute))
		}},
	} {
		r.test(tc.name, func() error {
			code, _, e := r.request("/federation/v2/access-status:batch", token(), "status", nil, tc.alter)
			return expect(code, 403, e)
		})
	}
	r.test("wrong-agency-encryption-key", func() error {
		other, e := trust.NewKeys()
		if e != nil {
			return e
		}
		old := r.encryption
		r.encryption = &other.Encryption.PublicKey
		defer func() { r.encryption = old }()
		code, _, e := r.request("/federation/v2/access-status:batch", token(), "status", nil, nil)
		return expect(code, 403, e)
	})
	r.test("tampered-encrypted-assertion", func() error {
		code, _, e := r.request("/federation/v2/access-status:batch", token(), "status", func(in *federation.AgencyRequest) { in.Assertion += "x" }, nil)
		return expect(code, 403, e)
	})
	r.test("assertion-single-use", func() error {
		in, e := r.input(token(), "status", nil)
		if e != nil {
			return e
		}
		code, _, e := r.send(r.client, "/federation/v2/access-status:batch", in)
		if expect(code, 200, e) != nil {
			return errCase
		}
		code, _, e = r.send(r.client, "/federation/v2/access-status:batch", in)
		return expect(code, 403, e)
	})
	r.test("wrong-certificate-role", func() error {
		in, e := r.input(token(), "status", nil)
		if e != nil {
			return e
		}
		code, _, e := r.send(r.operator, "/federation/v2/access-status:batch", in)
		return expect(code, 403, e)
	})
	r.test("control-rejects-citizen-certificate", func() error {
		code, _, e := r.raw(r.client, "POST", r.c.ControlURL+"/control", []byte(`{"operation":"withdraw"}`), true)
		return expect(code, 403, e)
	})
	r.test("malformed-json", func() error {
		code, _, e := r.raw(r.client, "POST", r.c.Endpoint+"/federation/v2/authorize", []byte("{"), false)
		return expect(code, 400, e)
	})
	for _, name := range []string{"oversized-json", "unknown-field", "trailing-json"} {
		r.test(name, func() error {
			const path = "/federation/v2/authorize"
			subject := token()
			// Prove this exact action/subject baseline succeeds independently.
			// The mutation gets a fresh nonce/JTI/assertion, so replay or missing
			// required fields cannot masquerade as the targeted JSON rejection.
			code, _, e := r.request(path, subject, "status", nil, nil)
			if expect(code, 200, e) != nil {
				return errCase
			}
			in, e := r.input(subject, "status", nil)
			if e != nil {
				return e
			}
			body, e := json.Marshal(in)
			if e != nil {
				return e
			}
			switch name {
			case "oversized-json":
				// Legal leading whitespace forces the decoder to read beyond
				// the bound before it can reach the otherwise valid object.
				body = append(bytes.Repeat([]byte(" "), 65537), body...)
			case "unknown-field":
				var fields map[string]json.RawMessage
				if e = json.Unmarshal(body, &fields); e != nil {
					return e
				}
				fields["unexpected"] = json.RawMessage(`"confidential"`)
				body, e = json.Marshal(fields)
				if e != nil {
					return e
				}
			case "trailing-json":
				body = append(body, []byte(" {}")...)
			}
			code, _, e = r.raw(r.client, "POST", r.c.Endpoint+path, body, false)
			return expect(code, 400, e)
		})
	}

	r.test("upstream-id-token-is-not-agency-grant", func() error {
		in, e := r.input(token(), "status", nil)
		if e != nil {
			return e
		}
		in.Assertion = "eyJhbGciOiJSUzI1NiJ9.e30.invalid"
		code, _, e := r.send(r.client, "/federation/v2/access-status:batch", in)
		return expect(code, 403, e)
	})
	r.test("withdrawn-consent", func() error {
		if _, e := r.control(Control{Operation: "withdraw"}); e != nil {
			return e
		}
		defer r.control(Control{Operation: "restore"})
		code, _, e := r.request("/federation/v2/access-status:batch", token(), "status", nil, nil)
		return expect(code, 403, e)
	})
	r.test("timed-out-dependency", func() error {
		if _, e := r.control(Control{Operation: "timeout"}); e != nil {
			return e
		}
		defer r.control(Control{Operation: "restore"})
		start := time.Now()
		code, _, e := r.request("/federation/v2/access-status:batch", token(), "status", nil, nil)
		if time.Since(start) > 2*time.Second {
			return errCase
		}
		return expect(code, 503, e)
	})
	r.test("unsafe-endpoints-rejected-before-io", func() error {
		c := r.c
		c.Endpoint = "https://example.invalid:443"
		b, _ := json.Marshal(c)
		_, e := ReadConfig(bytes.NewReader(b))
		if e == nil {
			return errCase
		}
		return nil
	})
	r.test("signing-key-rollover-pinned", func() error {
		old := r.gateway
		next, e := trust.NewKeys()
		if e != nil {
			return e
		}
		defer func() {
			r.gateway = old
			key := r.c.Signing
			key.Key = &old.Signing.PublicKey
			r.control(Control{Operation: "gateway-key", Signing: &key})
		}()
		r.gateway = next
		code, _, e := r.request("/federation/v2/access-status:batch", token(), "status", nil, nil)
		if expect(code, 403, e) != nil {
			return errCase
		}
		key := r.c.Signing
		key.Key = &next.Signing.PublicKey
		if _, e = r.control(Control{Operation: "gateway-key", Signing: &key}); e != nil {
			return e
		}
		code, _, e = r.request("/federation/v2/access-status:batch", token(), "status", nil, nil)
		if expect(code, 200, e) != nil {
			return errCase
		}
		r.gateway = old
		code, _, e = r.request("/federation/v2/access-status:batch", token(), "status", nil, nil)
		if expect(code, 403, e) != nil {
			return errCase
		}
		key.Key = &old.Signing.PublicKey
		_, e = r.control(Control{Operation: "gateway-key", Signing: &key})
		return e
	})
}
func (r *runner) browserGet(path string) (int, http.Header, error) {
	req, e := http.NewRequestWithContext(r.ctx, "GET", r.c.Endpoint+path, nil)
	if e != nil {
		return 0, nil, e
	}
	res, e := r.browser.Do(req)
	if e != nil {
		return 0, nil, e
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 65537))
	return res.StatusCode, res.Header, nil
}
func parseLocation(h http.Header) (url.Values, error) {
	u, e := url.Parse(h.Get("Location"))
	if e != nil {
		return nil, e
	}
	return u.Query(), nil
}
