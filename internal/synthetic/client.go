// Package synthetic maps explicitly local, signed fixture scenarios after normal
// OIDC validation. It is not an upstream identity or proofing provider.
package synthetic

import (
	"context"
	"errors"
	"github.com/tauliang/cax/internal/config"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/identity"
	"github.com/tauliang/cax/internal/idme"
	"time"
)

type Client struct {
	*idme.Client
	issuer string
}

func New(ctx context.Context, c config.Config) (*Client, error) {
	if !config.ValidSynthetic(c.Mode, c.Issuer, c.SyntheticProfile, c.AllowFixture) {
		return nil, errors.New("synthetic: explicit local profile required")
	}
	client, err := idme.New(ctx, c)
	if err != nil {
		return nil, err
	}
	return &Client{Client: client, issuer: c.Issuer}, nil
}
func (c *Client) Complete(ctx context.Context, code, nonce, verifier string) (identity.Identity, error) {
	i, err := c.Client.Complete(ctx, code, nonce, verifier)
	if err != nil {
		return identity.Identity{}, err
	}
	if i.Issuer != c.issuer || i.Assurance.AuthTime == nil {
		return identity.Identity{}, errors.New("synthetic: missing validated authentication")
	}
	scenario := i.SyntheticScenario
	i.SyntheticScenario = ""
	i.Assurance.Provenance = "synthetic:fixture"
	i.Assurance.MappingVersion = "unknown"
	switch scenario {
	case "unknown":
		i.Assurance.AuthTime = nil
	case "insufficient", "stale", "sufficient", "stepup":
		now := time.Now()
		i.Assurance.MappingVersion = "synthetic-validated-v1"
		i.Assurance.VerifiedAt = &now
		i.Assurance.AAL = 2
		if scenario == "insufficient" {
			i.Assurance.AAL = 1
		}
	default:
		return identity.Identity{}, errors.New("synthetic: invalid signed scenario")
	}
	return i, nil
}
func (c *Client) SupportsVerification(r federation.ActionRequirement) bool {
	if !r.Valid() || r.IAL != 0 || r.FAL != 0 || r.AAL > 2 {
		return false
	}
	for _, csp := range r.AcceptedCSPs {
		if csp == "synthetic" {
			return true
		}
	}
	return false
}
func (c *Client) VerifiedEvidence(i identity.Identity, r federation.ActionRequirement, now time.Time) bool {
	p := i.Assurance
	if !c.SupportsVerification(r) || i.Issuer != c.issuer || p.Provenance != "synthetic:fixture" || p.MappingVersion != "synthetic-validated-v1" || p.VerifiedAt == nil || p.VerifiedAt.After(now) || p.AuthTime == nil || p.AuthTime.After(*p.VerifiedAt) || p.AAL < r.AAL {
		return false
	}
	if r.MaxAuthAgeSeconds > 0 && !now.Before(p.AuthTime.Add(time.Duration(r.MaxAuthAgeSeconds)*time.Second)) {
		return false
	}
	for _, csp := range r.AcceptedCSPs {
		if csp == "synthetic" {
			return true
		}
	}
	return false
}
