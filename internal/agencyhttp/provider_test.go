package agencyhttp

import (
	"github.com/tauliang/cax/internal/trust"
	"testing"
)

func TestAgencyPinsConfiguredProvider(t *testing.T) {
	f := fixtureFor(t)
	f.opts.CSPID = "logingov"
	var e error
	f.server, e = New(f.opts)
	if e != nil {
		t.Fatal(e)
	}
	for _, csp := range []string{"idme", "logingov"} {
		input := f.assertion(t, "person", "status", func(a *trust.Assertion) { a.CSPID = csp })
		w := f.post(t, "/federation/v1/access-status:batch", input, f.caller)
		want := 200
		if csp == "idme" {
			want = 403
		}
		if w.Code != want {
			t.Fatalf("CSP %s: status=%d want=%d", csp, w.Code, want)
		}
	}
	f.opts.CSPID = "other"
	if _, e = New(f.opts); e == nil {
		t.Fatal("untrusted provider configured")
	}
}
