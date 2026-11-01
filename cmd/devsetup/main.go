// devsetup provisions a local fixture deployment only after explicit opt-in.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/tauliang/cax/internal/deployment"
)

func run(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("devsetup", flag.ContinueOnError)
	flags.SetOutput(errOut)
	syntheticProfile := flags.String("synthetic-profile", "", "explicit local synthetic-validated-v1 evidence profile")
	events := flags.Bool("lifecycle-events", false, "negotiate agency lifecycle subscriptions; no upstream provider feed")
	verification := flags.Bool("verification-continuation", false, "negotiate bounded verification support; does not upgrade provider evidence")
	inspect := flags.Bool("inspect-reviewer", false, "inspect signed reviewer capability without changing deployment state")
	local := flags.Bool("local-fixture", false, "explicitly enable local synthetic OIDC fixtures; never use for staging")
	root := flags.String("keys-dir", "var/keys", "directory for local private keys")
	manifest := flags.String("manifest-file", "var/config.jws", "signed local routing metadata")
	provider := flags.String("provider", "idme", "idme, logingov, or explicit local synthetic")
	lgIssuer := flags.String("login-gov-issuer", os.Getenv("LOGIN_GOV_ISSUER"), "Login.gov sandbox issuer; empty selects a local mock")
	lgClient := flags.String("login-gov-client-id", os.Getenv("LOGIN_GOV_CLIENT_ID"), "registered Login.gov client ID")
	lgRedirect := flags.String("login-gov-redirect-uri", os.Getenv("LOGIN_GOV_REDIRECT_URI"), "exact registered local gateway callback")
	lgScope := flags.String("login-gov-scope", "openid", "approved basic-sign-in scope")
	lgACR := flags.String("login-gov-acr-values", "urn:acr.login.gov:auth-only", "approved basic-sign-in ACR")
	lgCert := flags.String("login-gov-certificate-file", os.Getenv("LOGIN_GOV_CERTIFICATE_FILE"), "public client certificate registered in Login.gov; required for real sandbox")
	lgKey := flags.String("login-gov-private-key-file", os.Getenv("LOGIN_GOV_PRIVATE_KEY_FILE"), "protected gateway client key; required for real sandbox")
	base := flags.Int("base-port", 8080, "first public port in an explicit local port range")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(errOut, "Unexpected positional arguments.")
		return 2
	}
	if *inspect {
		if *local {
			fmt.Fprintln(errOut, "Inspection cannot provision a deployment.")
			return 2
		}
		m, err := deployment.Load(*manifest, filepath.Join(*root, "public", "config-signing.jwk"), "local", time.Now())
		if err != nil {
			fmt.Fprintln(errOut, "Signed deployment inspection failed.")
			return 1
		}
		if m.Version == "3.0.0" || m.Version == "4.0.0" || m.Version == "5.0.0" {
			fmt.Fprintln(out, "enabled")
		} else {
			fmt.Fprintln(out, "disabled")
		}
		return 0
	}
	if !*local {
		fmt.Fprintln(errOut, "Explicit --local-fixture is required. This command provisions local synthetic fixtures only.")
		return 2
	}
	if _, err := deployment.SetupLocalWithOptions(*root, *manifest, deployment.SetupOptions{LifecycleEvents: *events, SyntheticProfile: *syntheticProfile, VerificationContinuation: *verification, LoginGovCertificateFile: *lgCert, BasePort: *base, Provider: *provider, LoginGovIssuer: *lgIssuer, LoginGovClientID: *lgClient, LoginGovRedirectURI: *lgRedirect, LoginGovScope: *lgScope, LoginGovACRValues: *lgACR, LoginGovPrivateKeyFile: *lgKey}); err != nil {
		fmt.Fprintln(errOut, "Local setup failed. Existing keys or configuration are preserved.")
		return 1
	}
	fmt.Fprintf(out, "Local fixture configuration created: %s\n", *manifest)
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
