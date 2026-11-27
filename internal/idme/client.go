// Package idme validates the ID.me-compatible OIDC protocol. The explicitly local
// synthetic adapter reuses this validation without claiming ID.me assurance.
package idme

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/identity"
	"golang.org/x/oauth2"
)

type Identity = identity.Identity

type Client struct {
	oauth     oauth2.Config
	verifier  *oidc.IDTokenVerifier
	http      *http.Client
	issuer    string
	synthetic bool
}

// Bound every upstream response before the OIDC/OAuth libraries decode it.
// Content-Length is not trusted: chunked responses have the same memory bound.
type providerTransport struct{}

func (providerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := http.DefaultTransport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	const limit = 65536
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, errors.New("provider response unavailable or oversized")
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	response.ContentLength = int64(len(body))
	return response, nil
}

func New(ctx context.Context, c config.Config) (*Client, error) {
	if err := config.Validate(c); err != nil {
		return nil, err
	}
	base, _ := url.Parse(c.Issuer)
	httpClient := &http.Client{Transport: providerTransport{}, Timeout: 5 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Host != base.Host || req.URL.Scheme != base.Scheme || c.SyntheticProfile != "" {
			return errors.New("provider redirect rejected")
		}
		return nil
	}}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, httpClient), c.Issuer)
	if err != nil {
		return nil, errors.New("provider discovery failed")
	}
	var metadata struct {
		Keys string `json:"jwks_uri"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return nil, errors.New("invalid provider metadata")
	}
	endpoints := provider.Endpoint()
	for index, raw := range []string{endpoints.AuthURL, endpoints.TokenURL, metadata.Keys} {
		u, err := url.Parse(raw)
		if err != nil || u.Host != base.Host || u.Scheme != base.Scheme || u.User != nil || u.Fragment != "" {
			return nil, errors.New("untrusted provider endpoint")
		}
		if c.SyntheticProfile != "" && raw != c.Issuer+[]string{"/authorize", "/token", "/keys"}[index] {
			return nil, errors.New("untrusted synthetic endpoint")
		}
	}
	endpoints.AuthStyle = oauth2.AuthStyleInParams
	callback := "/auth/idme/callback"
	if c.SyntheticProfile != "" {
		callback = "/auth/synthetic/callback"
	}
	return &Client{synthetic: c.SyntheticProfile != "", http: httpClient, issuer: c.Issuer, verifier: provider.Verifier(&oidc.Config{ClientID: c.ClientID, SupportedSigningAlgs: []string{oidc.RS256}}), oauth: oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: strings.TrimRight(c.GatewayURL, "/") + callback, Scopes: strings.Fields(c.Scope), Endpoint: endpoints}}, nil
}

func (c *Client) AuthURL(state, nonce, verifier string) string {
	return c.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce))
}

func (c *Client) Complete(ctx context.Context, code, nonce, verifier string) (Identity, error) {
	var zero Identity
	if code == "" || nonce == "" || len(verifier) < 43 || len(verifier) > 128 {
		return zero, errors.New("invalid authentication transaction")
	}
	ctx = oidc.ClientContext(ctx, c.http)
	tokens, err := c.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return zero, errors.New("provider exchange failed")
	}
	raw, ok := tokens.Extra("id_token").(string)
	if !ok || len(raw) > 65536 {
		return zero, errors.New("missing identity token")
	}
	token, err := c.verifier.Verify(ctx, raw)
	if err != nil {
		return zero, errors.New("identity token validation failed")
	}
	if token.IssuedAt.Unix() <= 0 || token.IssuedAt.After(time.Now().Add(30*time.Second)) {
		return zero, errors.New("invalid identity issuance time")
	}
	if token.Subject == "" || len(token.Subject) > 512 || subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(nonce)) != 1 {
		return zero, errors.New("identity binding failed")
	}
	var claims struct {
		SyntheticScenario string `json:"fixture_scenario"`
		SyntheticProfile  string `json:"fixture_profile"`
		AuthorizedParty   string `json:"azp"`
		AuthTime          *int64 `json:"auth_time"`
	}
	if err := token.Claims(&claims); err != nil {
		return zero, errors.New("invalid identity claims")
	}
	if (len(token.Audience) > 1 && claims.AuthorizedParty != c.oauth.ClientID) || (claims.AuthorizedParty != "" && claims.AuthorizedParty != c.oauth.ClientID) {
		return zero, errors.New("authorized party mismatch")
	}
	proof := federation.Assurance{Provenance: "idme:" + c.issuer, MappingVersion: "unknown"}
	if claims.AuthTime != nil {
		authTime := time.Unix(*claims.AuthTime, 0)
		if *claims.AuthTime <= 0 || authTime.After(time.Now().Add(30*time.Second)) {
			return zero, errors.New("invalid authentication freshness")
		}
		proof.AuthTime = &authTime
	}
	scenario := ""
	if c.synthetic {
		if claims.SyntheticProfile != "synthetic-validated-v1" {
			return zero, errors.New("invalid synthetic profile")
		}
		scenario = claims.SyntheticScenario
	}
	return Identity{SyntheticScenario: scenario, Issuer: token.Issuer, Subject: token.Subject, Assurance: proof}, nil
}
