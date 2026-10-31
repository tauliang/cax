package agency

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/open-policy-agent/opa/v1/rego"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
)

// Options are agency-owned policy settings, never citizen input. A nonzero
// assurance minimum requires verified provenance and a versioned mapping.
type Options struct {
	PolicyVersion          string
	AgencyID               string
	MinIAL, MinAAL, MinFAL int
	MaxAuthAge             time.Duration
	DecisionTTL            time.Duration
	PolicyModule           string
}

var (
	ErrNotFound    = errors.New("agency record not found")
	ErrConflict    = errors.New("agency operation conflict")
	ErrDenied      = errors.New("agency operation denied")
	ErrUnavailable = errors.New("agency unavailable")
)

//go:embed policy.rego
var defaultPolicy string

type policyInput struct {
	Subject, ServiceID, Resource, Action, Grant string
	Proof                                       federation.Assurance
	Now, GrantExpires                           time.Time
}
type policyDecision struct {
	Effect contracts.Effect
	Reason string
}
type policy struct {
	query rego.PreparedEvalQuery
	opts  Options
}

func newPolicy(ctx context.Context, opts Options) (*policy, error) {
	if opts.MinIAL < 0 || opts.MinIAL > 3 || opts.MinAAL < 0 || opts.MinAAL > 3 || opts.MinFAL < 0 || opts.MinFAL > 3 || opts.MaxAuthAge < 0 {
		return nil, ErrUnavailable
	}
	module := opts.PolicyModule
	if module == "" {
		module = defaultPolicy
	}
	q, err := rego.New(rego.Query("data.agency.decision"), rego.Module("agency.rego", module)).PrepareForEval(ctx)
	if err != nil {
		return nil, ErrUnavailable
	}
	return &policy{query: q, opts: opts}, nil
}

func (p *policy) evaluate(ctx context.Context, in policyInput) (policyDecision, error) {
	if ctx.Err() != nil {
		return policyDecision{}, ErrUnavailable
	}
	expires := int64(0)
	if !in.GrantExpires.IsZero() {
		expires = in.GrantExpires.Unix()
	}
	age := float64(0)
	if in.Proof.AuthTime != nil {
		age = in.Now.Sub(*in.Proof.AuthTime).Seconds()
	}
	v := map[string]any{
		"subject": in.Subject, "service_id": in.ServiceID, "resource": in.Resource, "action": in.Action, "grant": in.Grant,
		"now": in.Now.Unix(), "expires_at": expires,
		"proof":    map[string]any{"ial": in.Proof.IAL, "aal": in.Proof.AAL, "fal": in.Proof.FAL, "provenance": in.Proof.Provenance, "mapping_version": in.Proof.MappingVersion, "has_auth_time": in.Proof.AuthTime != nil, "age": age},
		"required": map[string]any{"ial": p.opts.MinIAL, "aal": p.opts.MinAAL, "fal": p.opts.MinFAL, "max_age": p.opts.MaxAuthAge.Seconds()},
	}
	results, err := p.query.Eval(ctx, rego.EvalInput(v))
	if err != nil || len(results) != 1 || len(results[0].Expressions) != 1 {
		return policyDecision{}, ErrUnavailable
	}
	obj, ok := results[0].Expressions[0].Value.(map[string]any)
	if !ok || len(obj) != 2 {
		return policyDecision{}, ErrUnavailable
	}
	effect, _ := obj["effect"].(string)
	reason, _ := obj["reason"].(string)
	result := policyDecision{Effect: contracts.Effect(effect), Reason: reason}
	safeReasons := map[string]contracts.Effect{
		"principal_required": contracts.EffectDeny, "wrong_resource": contracts.EffectDeny, "unsupported_action": contracts.EffectDeny,
		"assurance_required": contracts.EffectAssuranceRequired, "owner_operation": contracts.EffectAllow, "request_permitted": contracts.EffectAllow,
		"grant_expired": contracts.EffectDeny, "grant_suspended": contracts.EffectDeny, "grant_revoked": contracts.EffectDeny,
		"request_denied": contracts.EffectDeny, "grant_active": contracts.EffectAllow, "request_pending": contracts.EffectActionRequired,
		"request_access": contracts.EffectActionRequired, "grant_required": contracts.EffectDeny,
	}
	if !result.Effect.Valid() || safeReasons[reason] != result.Effect {
		return policyDecision{}, ErrUnavailable
	}
	return result, nil
}
