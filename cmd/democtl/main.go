// democtl invokes authenticated, agency-owned demo operator operations.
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
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/tauliang/cax/internal/agency"
	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/logingov"
	"github.com/tauliang/cax/internal/runtimeapp"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

var errInput = errors.New("invalid operator input")

func subject(settings runtimeapp.Settings, agencyID, explicit, person string) (string, error) {
	if explicit != "" && person != "" {
		return "", errInput
	}
	if person != "" {
		issuer := settings.Manifest.IDMEIssuer
		if settings.Manifest.CSPID == "synthetic" {
			issuer = settings.Manifest.SyntheticIssuer
		}
		if settings.Manifest.Upstream != nil {
			issuer = settings.Manifest.Upstream.Issuer
		}
		if settings.Manifest.Mode != "local" || (issuer == "https://api.idmelabs.com/oidc" || issuer == logingov.SandboxIssuer) || (person != "person-a" && person != "person-b") {
			return "", errInput
		}
		key, err := deployment.LoadDerivation(settings.KeysDir, agencyID)
		if err != nil {
			return "", errInput
		}
		value, err := trust.DeriveSubject(key, issuer, person, settings.Manifest.CSPID, agencyID)
		if err != nil {
			return "", errInput
		}
		return value, nil
	}
	if strings.TrimSpace(explicit) == "" || len(explicit) > 512 || strings.ContainsRune(explicit, 0) {
		return "", errInput
	}
	return explicit, nil
}
func opaque(value string, min, max int) bool {
	if len(value) < min || len(value) > max {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func run(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	global := flag.NewFlagSet("democtl", flag.ContinueOnError)
	global.SetOutput(errOut)
	agencyID := global.String("agency", getenv("CAX_AGENCY_ID"), "agency-a through agency-d; destinations come from signed configuration")
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	remaining := global.Args()
	if len(remaining) == 0 {
		fmt.Fprintln(errOut, "Choose enroll, review, grant, migrate, inspect, or subject.")
		return 2
	}
	operation := remaining[0]
	if operation == "scenario" {
		return runScenario(ctx, *agencyID, remaining[1:], getenv, out, errOut)
	}
	if operation != "enroll" && operation != "review" && operation != "grant" && operation != "migrate" && operation != "subject" && operation != "inspect" {
		fmt.Fprintln(errOut, "Unknown operator operation.")
		return 2
	}
	flags := flag.NewFlagSet(operation, flag.ContinueOnError)
	flags.SetOutput(errOut)
	var explicit, person, state, requestID, decision, oldSubject, newSubject string
	var idempotencyKey, startsAt, expiresAt, reviewDueAt string
	var expectedVersion int64
	operator := flags.String("operator", "demo-operator", "operator audit label")
	switch operation {
	case "enroll", "grant", "subject", "inspect":
		flags.StringVar(&explicit, "subject", "", "verified agency-specific subject")
		flags.StringVar(&person, "person", "", "local fixture person-a or person-b only")
		if operation != "subject" && operation != "inspect" {
			defaultState := ""
			if operation == "enroll" {
				defaultState = "unconnected"
			}
			flags.StringVar(&state, "state", defaultState, "agency grant state")
		}
	case "review":
		flags.StringVar(&requestID, "request-id", "", "opaque agency request ID")
		flags.StringVar(&decision, "decision", "", "approve or deny")
		flags.StringVar(&startsAt, "starts-at", "", "explicit approval activation, UTC Z microseconds")
		flags.StringVar(&expiresAt, "expires-at", "", "explicit approval exclusive expiry, UTC Z microseconds")
		flags.StringVar(&reviewDueAt, "review-due-at", "", "optional review instant inside approval interval")
		flags.Int64Var(&expectedVersion, "expected-version", 0, "current request version (required)")
		flags.StringVar(&idempotencyKey, "idempotency-key", "", "stable retry key (required)")
	case "migrate":
		flags.StringVar(&oldSubject, "old-subject", "", "current verified agency subject")
		flags.StringVar(&newSubject, "new-subject", "", "replacement verified agency subject")
	}
	if operation == "grant" {
		flags.StringVar(&decision, "decision", "", "suspend, resume, revoke or keep; alternative to --state")
		flags.Int64Var(&expectedVersion, "expected-version", 0, "current grant version (required)")
		flags.StringVar(&idempotencyKey, "idempotency-key", "", "stable retry key (required)")
	}
	if err := flags.Parse(remaining[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || strings.TrimSpace(*operator) == "" || len(*operator) > 256 {
		fmt.Fprintln(errOut, "Invalid operator arguments.")
		return 2
	}
	suffix := transport.AgencySuffix(*agencyID)
	if suffix == "" {
		fmt.Fprintln(errOut, "Choose agency-a, agency-b, agency-c, or agency-d explicitly.")
		return 2
	}
	settings, err := runtimeapp.Load(getenv)
	if err != nil {
		fmt.Fprintln(errOut, "Operator configuration rejected.")
		return 1
	}
	if operation == "enroll" && settings.Manifest.Upstream != nil && settings.Manifest.Upstream.Issuer == logingov.SandboxIssuer {
		fmt.Fprintln(errOut, "Real-provider grants require an owned applicant request and explicit reviewer decision; fixture enrollment is disabled.")
		return 2
	}
	var metadata deployment.Agency
	for _, a := range settings.Manifest.Agencies {
		if a.ID == *agencyID {
			metadata = a
			break
		}
	}
	if metadata.ID == "" {
		fmt.Fprintln(errOut, "Agency is absent from signed configuration.")
		return 1
	}
	identity, err := transport.LoadIdentity(settings.KeysDir, "operator")
	token := getenv("CAX_OPERATOR_TOKEN_" + suffix)
	if err != nil || len(token) < 32 {
		fmt.Fprintln(errOut, "Operator credentials are unavailable.")
		return 1
	}
	body := map[string]any{}
	switch operation {
	case "enroll", "grant", "subject", "inspect":
		value, err := subject(settings, *agencyID, explicit, person)
		if err != nil {
			fmt.Fprintln(errOut, "A verified subject or an explicitly local fixture person is required.")
			return 2
		}
		if operation == "subject" {
			if person == "" || settings.Manifest.Mode != "local" {
				fmt.Fprintln(errOut, "The subject helper is only for explicit local fixture people.")
				return 2
			}
			fmt.Fprintln(out, value)
			return 0
		}
		if operation == "inspect" {
			body["subject"] = value
			break
		}
		allowed := state == "active" || state == "suspended" || state == "revoked" || state == "expired"
		if operation == "enroll" {
			allowed = allowed || state == "unconnected" || state == "denied"
		}
		if operation == "grant" && decision != "" {
			allowed = state == "" && (decision == "suspend" || decision == "resume" || decision == "revoke" || decision == "keep")
		}
		if !allowed {
			fmt.Fprintln(errOut, "Unsupported agency grant state.")
			return 2
		}
		body["subject"] = value
		body["state"] = state
		if operation == "grant" {
			if expectedVersion < 1 || !opaque(idempotencyKey, 16, 128) {
				fmt.Fprintln(errOut, "--expected-version and --idempotency-key are required for grant decisions.")
				return 2
			}
			body["decision"] = decision
			body["expected_version"] = expectedVersion
			body["idempotency_key"] = idempotencyKey
			body["operator"] = *operator
		}
	case "review":
		if !opaque(requestID, 16, 128) || (decision != "approve" && decision != "deny") || expectedVersion < 1 || !opaque(idempotencyKey, 16, 128) {
			fmt.Fprintln(errOut, "A valid request ID, approve or deny decision, --expected-version and --idempotency-key are required.")
			return 2
		}
		if startsAt != "" || expiresAt != "" || reviewDueAt != "" {
			raw, _ := json.Marshal(map[string]string{"starts_at": startsAt, "expires_at": expiresAt, "review_due_at": reviewDueAt})
			var schedule agency.GrantSchedule
			if decision != "approve" || json.Unmarshal(raw, &schedule) != nil {
				fmt.Fprintln(errOut, "Approval schedules require valid UTC Z instants, start before expiry, and review within the interval.")
				return 2
			}
			body["schedule"] = json.RawMessage(raw)
		}
		body["request_id"] = requestID
		body["decision"] = decision
		body["expected_version"] = expectedVersion
		body["idempotency_key"] = idempotencyKey
		body["operator"] = *operator
	case "migrate":
		old, errOld := subject(settings, *agencyID, oldSubject, "")
		next, errNew := subject(settings, *agencyID, newSubject, "")
		if errOld != nil || errNew != nil || old == next {
			fmt.Fprintln(errOut, "Distinct current and replacement verified subjects are required.")
			return 2
		}
		body["old_subject"] = old
		body["new_subject"] = next
		body["operator"] = *operator
	}
	payload, _ := json.Marshal(body)
	request, err := http.NewRequestWithContext(ctx, "POST", metadata.InternalURL+"/operator/"+operation, bytes.NewReader(payload))
	if err != nil {
		fmt.Fprintln(errOut, "Operator request could not be created.")
		return 1
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := identity.Client(*agencyID).Do(request)
	if err != nil {
		fmt.Fprintln(errOut, "The simulated agency is unavailable.")
		return 1
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		switch response.StatusCode {
		case 403:
			fmt.Fprintln(errOut, "Operator request was not authorized.")
		case 404:
			fmt.Fprintln(errOut, "Agency record was not found.")
		case 409:
			var current agency.VersionedRequest
			decoder := json.NewDecoder(io.LimitReader(response.Body, 4097))
			decoder.DisallowUnknownFields()
			if operation == "review" && decoder.Decode(&current) == nil && current.ID == requestID && current.Version > 0 && (current.State == "pending" || current.State == "information_required" || current.State == "approved" || current.State == "denied" || current.State == "cancelled") && decoder.Decode(new(any)) == io.EOF {
				fmt.Fprintf(errOut, "Operation conflicts with the agency's current state: %s, version %d.\n", current.State, current.Version)
			} else {
				fmt.Fprintln(errOut, "Operation conflicts with the agency's current state.")
			}
		default:
			fmt.Fprintln(errOut, "Agency operator operation failed.")
		}
		return 1
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(raw) > 65536 {
		fmt.Fprintln(errOut, "Invalid agency response.")
		return 1
	}
	if operation == "inspect" {
		if err := printInspection(out, raw, metadata.ServiceID); err != nil {
			fmt.Fprintln(errOut, "Invalid agency inspection response.")
			return 1
		}
		return 0
	}
	var reply struct {
		OK bool `json:"ok"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&reply); err != nil || !reply.OK {
		fmt.Fprintln(errOut, "Invalid agency response.")
		return 1
	}
	var trailing any
	if err = decoder.Decode(&trailing); err != io.EOF {
		fmt.Fprintln(errOut, "Invalid agency response.")
		return 1
	}
	fmt.Fprintf(out, "Operation completed for %s.\n", *agencyID)
	return 0
}

func printInspection(out io.Writer, raw []byte, serviceID string) error {
	var inspection agency.Inspection
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&inspection) != nil || decoder.Decode(new(any)) != io.EOF {
		return errInput
	}
	if inspection.ServiceID != serviceID || !opaque(inspection.AccountID, 16, 128) || inspection.AccountCreatedAt.IsZero() || inspection.Grant.UpdatedAt.IsZero() || inspection.Requests == nil || inspection.Audit == nil || len(inspection.Requests) > agency.InspectionLimit || len(inspection.Audit) > agency.InspectionLimit {
		return errInput
	}
	switch inspection.Grant.State {
	case "unconnected", "active", "denied", "suspended", "revoked", "expired":
	default:
		return errInput
	}
	for _, request := range inspection.Requests {
		if request.ServiceId != serviceID || !opaque(request.Id, 16, 128) || !request.State.Valid() || request.CreatedAt.IsZero() || request.UpdatedAt.Before(request.CreatedAt) {
			return errInput
		}
	}
	text := func(value string, max int) bool {
		return strings.TrimSpace(value) != "" && len(value) <= max && !strings.ContainsRune(value, 0)
	}
	for _, entry := range inspection.Audit {
		if entry.ID < 1 || !text(entry.Actor, 256) || !text(entry.Operation, 64) || !text(entry.Reason, 128) || !text(entry.PriorState, 64) || !text(entry.NextState, 64) || !text(entry.PolicyVersion, 64) || !text(entry.DecisionRef, 128) || entry.RecordedAt.IsZero() {
			return errInput
		}
	}
	encoded, err := json.Marshal(inspection)
	if err != nil || len(encoded) > agency.InspectionMaxBytes {
		return errInput
	}
	_, err = out.Write(append(encoded, '\n'))
	return err
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
