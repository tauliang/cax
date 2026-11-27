// Package logingov implements sandbox-only OIDC private_key_jwt authentication.
package logingov

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

const SandboxIssuer = "https://idp.int.identitysandbox.gov/"
const AuthOnly = "urn:acr.login.gov:auth-only"

type Config struct {
	ObserveClaims                                         func(ClaimReport)
	ClientCertificate                                     string
	Mode, Issuer, ClientID, RedirectURI, Scope, ACRValues string
	AllowFixture                                          bool
}

func Validate(c Config) error {
	invalid := errors.New("logingov: invalid sandbox configuration")
	if (c.Mode != "local" && c.Mode != "staging") || len(c.ClientID) == 0 || len(c.ClientID) > 512 || strings.TrimSpace(c.ClientID) != c.ClientID || strings.ContainsAny(c.ClientID, "\r\n\t") || c.Scope != "openid" || c.ACRValues != AuthOnly || (c.AllowFixture && (c.Mode == "staging" || c.Issuer == SandboxIssuer)) {
		return invalid
	}
	issuer, e := url.Parse(c.Issuer)
	if e != nil || issuer.User != nil || issuer.RawQuery != "" || issuer.ForceQuery || issuer.Fragment != "" || issuer.Opaque != "" || (issuer.Path != "" && !(c.Issuer == SandboxIssuer && issuer.Path == "/")) {
		return invalid
	}
	local := func(u *url.URL) bool {
		return u.Hostname() == "localhost" || strings.HasSuffix(u.Hostname(), ".localhost") || net.ParseIP(u.Hostname()).IsLoopback()
	}
	if c.Issuer != SandboxIssuer && !(c.Mode == "local" && c.AllowFixture && issuer.Scheme == "http" && local(issuer)) {
		return invalid
	}
	callback, e := url.Parse(c.RedirectURI)
	if e != nil || callback.Hostname() == "" || callback.User != nil || callback.RawQuery != "" || callback.ForceQuery || callback.Fragment != "" || callback.Opaque != "" || callback.Path != "/auth/logingov/callback" {
		return invalid
	}
	if callback.Scheme != "https" && !(c.Mode == "local" && callback.Scheme == "http" && local(callback)) {
		return invalid
	}
	return nil
}
