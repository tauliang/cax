package config

import (
	"strings"
	"testing"
)

func sandbox() Config {
	return Config{Mode: "staging", PublicURL: "https://portal.example.test", GatewayURL: "https://auth.example.test", Issuer: "https://api.idmelabs.com/oidc", ClientID: "client", ClientSecret: "sensitive-example", Scope: "openid approved-policy"}
}

func TestStagingRejectsUnsafeAuthenticationProfiles(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Config)
	}{
		{"production issuer", func(c *Config) { c.Issuer = "https://api.id.me/oidc" }},
		{"fixture issuer", func(c *Config) { c.Issuer = "http://127.0.0.1:8089" }},
		{"fixture flag", func(c *Config) { c.AllowFixture = true }},
		{"missing client", func(c *Config) { c.ClientID = "" }},
		{"missing secret", func(c *Config) { c.ClientSecret = "" }},
		{"missing scope", func(c *Config) { c.Scope = "" }},
		{"missing openid", func(c *Config) { c.Scope = "military" }},
		{"http portal", func(c *Config) { c.PublicURL = "http://portal.example.test" }},
		{"http gateway", func(c *Config) { c.GatewayURL = "http://auth.example.test" }},
		{"userinfo URL", func(c *Config) { c.PublicURL = "https://user:password@portal.example.test" }},
		{"callback injection", func(c *Config) { c.GatewayURL = "https://auth.example.test/?next=https://evil.test" }},
		{"unknown mode", func(c *Config) { c.Mode = "production" }},
		{"same origin", func(c *Config) { c.GatewayURL = c.PublicURL }},
		{"bad URL", func(c *Config) { c.PublicURL = "https://[" }},
		{"empty URL", func(c *Config) { c.PublicURL = "" }},
		{"fragment URL", func(c *Config) { c.PublicURL = "https://portal.example.test/#secret" }},
		{"path origin", func(c *Config) { c.PublicURL = "https://portal.example.test/unsafe" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := sandbox()
			tt.change(&c)
			if err := Validate(c); err == nil {
				t.Fatal("unsafe configuration was accepted")
			} else if strings.Contains(err.Error(), "sensitive-example") {
				t.Fatal("configuration error leaked secret")
			}
		})
	}
}

func TestApprovedSandboxProfileAndExplicitLocalFixture(t *testing.T) {
	if err := Validate(sandbox()); err != nil {
		t.Fatal(err)
	}
	c := sandbox()
	c.Mode = "local"
	c.PublicURL = "http://127.0.0.1:8080"
	c.GatewayURL = "http://localhost:8081"
	c.Issuer = "http://127.0.0.1:8089"
	c.AllowFixture = true
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
	c.AllowFixture = false
	if err := Validate(c); err == nil {
		t.Fatal("fixture issuer accepted without explicit opt-in")
	}
	c.AllowFixture = true
	c.Issuer = "http://evil.test:8089"
	if err := Validate(c); err == nil {
		t.Fatal("non-loopback fixture issuer accepted")
	}
	c.Issuer = "http://localhost:8089"
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
	c.Issuer = "https://api.idmelabs.com/oidc"
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
}

func TestLocalApplicationOriginsAreCookieIsolated(t *testing.T) {
	c := sandbox()
	c.Mode = "local"
	c.PublicURL = "http://cax.localhost:8080"
	c.GatewayURL = "http://gateway.localhost:8081"
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
	c.PublicURL = "http://cax.localhost.evil.test:8080"
	if err := Validate(c); err == nil {
		t.Fatal("external lookalike accepted as local")
	}
}
