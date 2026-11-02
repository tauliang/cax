package agencyhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/transport"
)

// ScenarioControl is constructed only from verified local routing and a
// purpose-separated signed project marker. It is never mounted on citizen CAX.
type ScenarioControl struct {
	project         deployment.LocalProject
	manifest        deployment.Manifest
	agencyID, token string
	store           *agency.Store
	offset          atomic.Int64
	eventMode       atomic.Int64
	unavailable     atomic.Bool
	held, replayed  atomic.Int64
}
type ScenarioInput struct {
	fields          map[string]bool
	Version         string                `json:"version"`
	Name            string                `json:"name"`
	Action          string                `json:"action"`
	Subject         string                `json:"subject,omitempty"`
	RequestID       string                `json:"request_id,omitempty"`
	ExpectedVersion int64                 `json:"expected_version,omitempty"`
	IdempotencyKey  string                `json:"idempotency_key,omitempty"`
	Schedule        *agency.GrantSchedule `json:"schedule,omitempty"`
	Seconds         int64                 `json:"seconds,omitempty"`
	FixtureIssuer   string                `json:"fixture_issuer,omitempty"`
}

func (in *ScenarioInput) UnmarshalJSON(data []byte) error {
	type wire ScenarioInput
	var decoded wire
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&decoded) != nil || d.Decode(new(any)) != io.EOF {
		return deployment.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return deployment.ErrInvalid
	}
	decoded.fields = map[string]bool{}
	for key := range fields {
		decoded.fields[key] = true
	}
	*in = ScenarioInput(decoded)
	return nil
}

type ScenarioPlan struct {
	Version    string   `json:"version"`
	Name       string   `json:"name"`
	Profile    string   `json:"profile"`
	Actions    []string `json:"actions"`
	Simulation string   `json:"simulation"`
}

var scenarioActions = map[string][]string{
	"five-bundle-consent@1": {"prepare-fixture"},
	"governance@1":          {"approve", "deny", "request_information"},
	"timed-grants@1":        {"advance"},
	"stronger-fixture@1":    {"select"},
	"events@1":              {"hold", "replay", "restore"},
	"partial-failure@1":     {"fail", "restore"},
}
var scenarioControls = map[string]string{
	"five-bundle-consent@1": "fixture-accounts", "governance@1": "agency-decisions",
	"timed-grants@1": "business-clock", "stronger-fixture@1": "fixture-assurance",
	"events@1": "agency-events", "partial-failure@1": "agency-failure",
}

func NewScenarioControl(m deployment.Manifest, p deployment.LocalProject, id, token string) (*ScenarioControl, error) {
	real := m.CSPID == "logingov" && m.Upstream != nil && m.Upstream.Issuer == logingov.SandboxIssuer
	if m.Mode != "local" || !p.Authorize(id, token) || !p.Allows("agency-decisions") || (p.Profile == "logingov-real") != real {
		return nil, deployment.ErrInvalid
	}
	fixture := (m.CSPID == "synthetic" && m.SyntheticProfile == "synthetic-validated-v1") || (m.CSPID == "idme" && strings.HasPrefix(m.IDMEIssuer, "http://127.0.0.1:")) || (m.CSPID == "logingov" && m.Upstream != nil && strings.HasPrefix(m.Upstream.Issuer, "http://127.0.0.1:"))
	if !real && !fixture {
		return nil, deployment.ErrInvalid
	}
	return &ScenarioControl{project: p, manifest: m, agencyID: id, token: token}, nil
}
func (c *ScenarioControl) BusinessNow() time.Time {
	return time.Now().UTC().Add(time.Duration(c.offset.Load()) * time.Second)
}
func (c *ScenarioControl) Fixture() bool { return c.project.Profile == "fixture" }
func (c *ScenarioControl) Plan(name string) (ScenarioPlan, error) {
	actions, ok := scenarioActions[name]
	if !ok || !c.project.Allows(scenarioControls[name]) || (name == "stronger-fixture@1" && c.manifest.CSPID != "synthetic") {
		return ScenarioPlan{}, deployment.ErrInvalid
	}
	return ScenarioPlan{Version: "1.0.0", Name: name, Profile: c.project.Profile, Actions: slices.Clone(actions), Simulation: "Local agency simulation; provider identities, trust and security time are unchanged."}, nil
}
func (c *ScenarioControl) Snapshot() map[string]any {
	return map[string]any{"version": "1.0.0", "profile": c.project.Profile, "agency": c.agencyID, "business_offset_seconds": c.offset.Load(), "delivery_fault": []string{"none", "hold", "replay"}[c.eventMode.Load()], "agency_unavailable": c.unavailable.Load(), "injected_held_attempts": c.held.Load(), "injected_replays": c.replayed.Load()}
}
func (c *ScenarioControl) apply(ctx context.Context, in ScenarioInput) error {
	plan, err := c.Plan(in.Name)
	if err != nil || in.Version != "1.0.0" || !slices.Contains(plan.Actions, in.Action) {
		return deployment.ErrInvalid
	}
	// Reject unused fields instead of silently accepting fixture/time/identity
	// input in a real-provider decision or event request.
	if in.Name != "timed-grants@1" && (in.Seconds != 0 || in.fields["seconds"]) || in.Name != "stronger-fixture@1" && (in.FixtureIssuer != "" || in.fields["fixture_issuer"]) || in.Name != "five-bundle-consent@1" && (in.Subject != "" || in.fields["subject"]) || in.Name != "governance@1" && (in.RequestID != "" || in.ExpectedVersion != 0 || in.IdempotencyKey != "" || in.Schedule != nil || in.fields["request_id"] || in.fields["expected_version"] || in.fields["idempotency_key"] || in.fields["schedule"]) {
		return deployment.ErrInvalid
	}
	switch in.Name {
	case "five-bundle-consent@1":
		if c.store == nil || !opaqueText(in.Subject, 1, 512) {
			return deployment.ErrInvalid
		}
		return c.store.Enroll(ctx, in.Subject, "unconnected")
	case "governance@1":
		if c.store == nil || !opaqueText(in.RequestID, 16, 128) || in.ExpectedVersion < 1 || !opaqueText(in.IdempotencyKey, 16, 128) {
			return deployment.ErrInvalid
		}
		principal, err := c.store.OperatorServicePrincipal(ctx)
		if err != nil {
			return err
		}
		decision := agency.ReviewDecision{Action: in.Action, Schedule: in.Schedule, AuditLabel: "scenario-governance-v1"}
		if in.Action == "request_information" {
			decision.Prompt = "confirm_synthetic_eligibility"
		}
		_, err = c.store.TransitionRequest(ctx, principal, in.RequestID, in.ExpectedVersion, in.IdempotencyKey, decision)
		return err
	case "timed-grants@1":
		if in.Seconds < 0 || in.Seconds > 86400 {
			return deployment.ErrInvalid
		}
		c.offset.Store(in.Seconds)
	case "stronger-fixture@1":
		if c.manifest.CSPID != "synthetic" || in.FixtureIssuer != c.manifest.SyntheticIssuer || !strings.HasPrefix(in.FixtureIssuer, "http://127.0.0.1:") {
			return deployment.ErrInvalid
		}
		// Selection is performed by the existing explicit synthetic issuer UI. This
		// acknowledgement cannot upgrade claims or alter a logged-in identity.
	case "events@1":
		c.eventMode.Store(map[string]int64{"restore": 0, "hold": 1, "replay": 2}[in.Action])
	case "partial-failure@1":
		c.unavailable.Store(in.Action == "fail")
	}
	return nil
}
func (c *ScenarioControl) Handler(store *agency.Store) http.Handler {
	c.store = store
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := transport.Caller(r, "operator"); err != nil || !c.project.Authorize(c.agencyID, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			denied(w)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case r.Method == "GET" && r.URL.Path == "/operator/scenarios/v1/inspect":
			transport.JSON(w, 200, c.Snapshot())
		case r.Method == "GET" && r.URL.Path == "/operator/scenarios/v1/plan":
			plan, err := c.Plan(r.URL.Query().Get("name"))
			if err != nil {
				transport.Error(w, 400, "invalid_scenario", "Unsupported local scenario.")
				return
			}
			transport.JSON(w, 200, plan)
		case r.Method == "POST" && r.URL.Path == "/operator/scenarios/v1/apply":
			var in ScenarioInput
			if !transport.Decode(w, r, &in) {
				return
			}
			if err := c.apply(r.Context(), in); err != nil {
				if errors.Is(err, deployment.ErrInvalid) {
					transport.Error(w, 400, "invalid_scenario", "Invalid local scenario input.")
				} else {
					operationError(w, err)
				}
				return
			}
			transport.JSON(w, 200, c.Snapshot())
		default:
			http.NotFound(w, r)
		}
	})
}
func (c *ScenarioControl) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.unavailable.Load() && strings.HasPrefix(r.URL.Path, "/federation/") {
			transport.Error(w, 503, "simulated_unavailable", "Explicit local agency failure simulation.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// DeliveryTransport injects only delivery faults on the already authenticated
// agency client. Hold reports an error, never a fake CAX acknowledgement. Replay
// uses the exact signed body, within the original attempt's context/deadline.
func (c *ScenarioControl) DeliveryTransport(base http.RoundTripper) http.RoundTripper {
	return scenarioRoundTripper(func(r *http.Request) (*http.Response, error) {
		if c.eventMode.Load() == 1 {
			c.held.Add(1)
			return nil, errors.New("explicit local delivery hold")
		}
		response, err := base.RoundTrip(r)
		if err != nil || c.eventMode.Load() != 2 || response.StatusCode != http.StatusNoContent || r.GetBody == nil {
			return response, err
		}
		body, e := r.GetBody()
		if e != nil {
			return response, nil
		}
		replay := r.Clone(r.Context())
		replay.Body = body
		duplicate, e := base.RoundTrip(replay)
		if e == nil {
			io.Copy(io.Discard, io.LimitReader(duplicate.Body, 4096))
			duplicate.Body.Close()
			c.replayed.Add(1)
		}
		return response, nil
	})
}

type scenarioRoundTripper func(*http.Request) (*http.Response, error)

func (f scenarioRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
