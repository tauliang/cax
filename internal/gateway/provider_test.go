package gateway

import (
	"github.com/tauliang/cax/internal/trust"
	"net/url"
	"testing"
)

func TestProviderCallbackCannotMixTransactions(t *testing.T) {
	f := setup(t)
	opts := f.g.opts
	opts.CSPID = "logingov"
	var err error
	f.g, err = New(opts)
	check(t, err)
	_, cookie := begin(t, f, "portal-state", "browser-binding")
	query := "?state=" + url.QueryEscape(f.p.state) + "&code=provider-code"
	wantStatus(t, f.call(t, "", "GET", "/auth/idme/callback"+query, nil, cookie), 404)
	wantStatus(t, f.call(t, "", "GET", "/auth/logingov/callback"+query, nil, cookie), 303)
	if f.p.calls != 1 {
		t.Fatal("inactive callback consumed or redeemed transaction")
	}
	opts.CSPID = "untrusted"
	if _, err = New(opts); err == nil {
		t.Fatal("unknown provider enabled")
	}
}

func TestProviderBoundSubjectsPreserveLegacyAndSeparateLoginGov(t *testing.T) {
	f := setup(t)
	old := issue(t, f, login(t, f), "agency-a")
	expected, err := trust.DeriveSubject(f.agencyA.Derivation, f.p.identity.Issuer, f.p.identity.Subject, "idme", "agency-a")
	check(t, err)
	if old.Subject != expected || old.CSPID != "idme" {
		t.Fatal("legacy subject changed")
	}
	f.g.opts.CSPID = "logingov"
	// Direct authenticated context uses the same upstream identifier to prove
	// provider scoping, independently of issuer differences.
	fresh := issue(t, f, login(t, f), "agency-a")
	if fresh.Subject == old.Subject || fresh.CSPID != "logingov" {
		t.Fatal("providers shared identity")
	}
}
