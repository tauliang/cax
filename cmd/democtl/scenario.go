package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/agencyhttp"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/runtimeapp"
	"github.com/tauliang/cax/internal/transport"
)

type scenarioStatus struct {
	Version     string `json:"version"`
	Profile     string `json:"profile"`
	Agency      string `json:"agency"`
	Offset      int64  `json:"business_offset_seconds"`
	Fault       string `json:"delivery_fault"`
	Unavailable bool   `json:"agency_unavailable"`
	Held        int64  `json:"injected_held_attempts"`
	Replayed    int64  `json:"injected_replays"`
}

func runScenario(ctx context.Context, id string, args []string, getenv func(string) string, out, diagnostic io.Writer) int {
	reject := func() int {
		fmt.Fprintln(diagnostic, "Local scenario rejected; no private records are printed.")
		return 1
	}
	if len(args) == 0 {
		return 2
	}
	operation := args[0]
	if operation == "dry-run" {
		operation = "plan"
	}
	if operation == "status" {
		operation = "inspect"
	}
	if !slices.Contains([]string{"plan", "inspect", "apply"}, operation) {
		return 2
	}
	flags := flag.NewFlagSet("scenario "+operation, flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	in := agencyhttp.ScenarioInput{Version: "1.0.0"}
	flags.StringVar(&in.Name, "name", "", "versioned local scenario name")
	flags.StringVar(&in.Action, "action", "", "explicit scenario action; apply only")
	flags.StringVar(&in.RequestID, "request-id", "", "existing agency-owned applicant request")
	flags.Int64Var(&in.ExpectedVersion, "expected-version", 0, "current request version")
	flags.StringVar(&in.IdempotencyKey, "idempotency-key", "", "stable decision retry key")
	flags.Int64Var(&in.Seconds, "seconds", 0, "fixture agency business offset 0..86400; never security time")
	flags.StringVar(&in.FixtureIssuer, "fixture-issuer", "", "explicit local synthetic issuer")
	person := flags.String("person", "", "explicit fixture person-a or person-b; never a real account")
	starts := flags.String("starts-at", "", "approval activation in UTC Z")
	expires := flags.String("expires-at", "", "approval exclusive expiry in UTC Z")
	review := flags.String("review-due-at", "", "optional approval review instant in UTC Z")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || transport.AgencySuffix(id) == "" {
		return 2
	}
	settings, err := runtimeapp.Load(getenv)
	if err != nil {
		return reject()
	}
	p, err := deployment.LoadLocalProject(getenv("CAX_LOCAL_PROJECT_FILE"), getenv("CAX_CONFIG_FILE"), getenv("CAX_CONFIG_SIGNER"))
	if err != nil {
		return reject()
	}
	token := getenv("CAX_OPERATOR_TOKEN_" + transport.AgencySuffix(id))
	control, err := agencyhttp.NewScenarioControl(settings.Manifest, p, id, token)
	if err != nil {
		return reject()
	}
	var expectedPlan agencyhttp.ScenarioPlan
	if operation != "inspect" {
		plan, e := control.Plan(in.Name)
		expectedPlan = plan
		if e != nil || (operation == "apply" && !slices.Contains(plan.Actions, in.Action)) {
			return reject()
		}
	}
	invalid := false
	flags.Visit(func(f *flag.Flag) {
		if operation != "apply" && f.Name != "name" {
			invalid = true
		}
		if p.Profile == "logingov-real" && slices.Contains([]string{"person", "seconds", "fixture-issuer"}, f.Name) {
			invalid = true
		}
	})
	if invalid || operation == "inspect" && in.Name != "" {
		return reject()
	}
	if *person != "" {
		if in.Name != "five-bundle-consent@1" {
			return reject()
		}
		in.Subject, err = subject(settings, id, "", *person)
		if err != nil {
			return reject()
		}
	}
	if *starts != "" || *expires != "" || *review != "" {
		raw, _ := json.Marshal(map[string]string{"starts_at": *starts, "expires_at": *expires, "review_due_at": *review})
		var schedule agency.GrantSchedule
		if in.Name != "governance@1" || in.Action != "approve" || json.Unmarshal(raw, &schedule) != nil {
			return reject()
		}
		in.Schedule = &schedule
	}
	destination := ""
	for _, a := range settings.Manifest.Agencies {
		if a.ID == id {
			destination = a.InternalURL
		}
	}
	if destination == "" {
		return reject()
	}
	identity, err := transport.LoadIdentity(settings.KeysDir, "operator")
	if err != nil {
		return reject()
	}
	method, path := http.MethodGet, destination+"/operator/scenarios/v1/"+operation
	var body io.Reader
	if operation == "plan" {
		path += "?name=" + url.QueryEscape(in.Name)
	}
	if operation == "apply" {
		method = http.MethodPost
		raw, _ := json.Marshal(in)
		body = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, path, body)
	if err != nil {
		return reject()
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := identity.Client(id).Do(request)
	if err != nil {
		return reject()
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return reject()
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 8193))
	decoder.DisallowUnknownFields()
	var value any
	if operation == "plan" {
		var plan agencyhttp.ScenarioPlan
		if decoder.Decode(&plan) != nil || plan.Version != "1.0.0" || plan.Name != in.Name || plan.Profile != p.Profile || !slices.Equal(plan.Actions, expectedPlan.Actions) || plan.Simulation != expectedPlan.Simulation {
			return reject()
		}
		value = plan
	} else {
		var status scenarioStatus
		if decoder.Decode(&status) != nil || status.Version != "1.0.0" || status.Agency != id || status.Profile != p.Profile || status.Offset < 0 || status.Offset > 86400 || !slices.Contains([]string{"none", "hold", "replay"}, status.Fault) || status.Held < 0 || status.Replayed < 0 || (p.Profile == "logingov-real" && (status.Offset != 0 || status.Unavailable)) {
			return reject()
		}
		value = status
	}
	if decoder.Decode(new(any)) != io.EOF {
		return reject()
	}
	if json.NewEncoder(out).Encode(value) != nil {
		return 1
	}
	return 0
}
