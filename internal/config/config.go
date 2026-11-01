package config

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// Config is the deployment's upstream authentication configuration.
type Config struct {
	SyntheticProfile string
	Mode             string
	PublicURL        string
	GatewayURL       string
	Issuer           string
	ClientID         string
	ClientSecret     string
	Scope            string
	AllowFixture     bool
}

func Validate(c Config) error {
	if c.Mode != "local" && c.Mode != "staging" {
		return errors.New("mode must be local or staging")
	}
	for _, field := range []struct{ name, value string }{{"client ID", c.ClientID}, {"client secret", c.ClientSecret}} {
		if strings.TrimSpace(field.value) == "" {
			return errors.New(field.name + " is required")
		}
	}
	hasOpenID := false
	for _, scope := range strings.Fields(c.Scope) {
		if scope == "openid" {
			hasOpenID = true
		}
	}
	if !hasOpenID {
		return errors.New("scope must contain openid and the approved provider policy")
	}
	for _, origin := range []string{c.PublicURL, c.GatewayURL} {
		u, err := safeURL(origin)
		if err != nil || (u.Path != "" && u.Path != "/") {
			return errors.New("portal and gateway must be valid origins without credentials, query, or fragment")
		}
		if u.Scheme != "https" && !(c.Mode == "local" && u.Scheme == "http" && loopback(u.Hostname())) {
			return errors.New("HTTPS is required outside loopback local development")
		}
	}
	if strings.TrimRight(c.PublicURL, "/") == strings.TrimRight(c.GatewayURL, "/") {
		return errors.New("portal and gateway must have separate origins")
	}
	if c.SyntheticProfile != "" && !ValidSynthetic(c.Mode, c.Issuer, c.SyntheticProfile, c.AllowFixture) {
		return errors.New("synthetic profile requires explicit local fixture issuer")
	}
	if c.Mode == "staging" && c.AllowFixture {
		return errors.New("fixture mode is forbidden in staging")
	}
	if c.Issuer == "https://api.idmelabs.com/oidc" && !c.AllowFixture {
		return nil
	}
	if c.Mode == "local" && c.AllowFixture {
		u, err := safeURL(c.Issuer)
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") && loopback(u.Hostname()) {
			return nil
		}
	}
	return errors.New("issuer must be the approved ID.me sandbox or an explicitly enabled loopback local fixture")
}

func safeURL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid URL")
	}
	return u, nil
}

func loopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	return net.ParseIP(host).IsLoopback()
}

// ValidSynthetic pins the separate synthetic issuer namespace and mapping version.
func ValidSynthetic(mode, issuer, profile string, allow bool) bool {
	u, err := safeURL(issuer)
	return mode == "local" && allow && profile == "synthetic-validated-v1" && err == nil && u.Scheme == "http" && loopback(u.Hostname()) && u.Path == "/synthetic" && u.RawPath == "" && !u.ForceQuery
}
