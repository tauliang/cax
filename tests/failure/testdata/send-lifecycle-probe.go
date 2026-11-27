// Replay a previously queued event against an owned local CAX listener.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/transport"
	"github.com/tauliang/cax/internal/trust"
)

func main() {
	if len(os.Args) != 2 || !send(os.Args[1], os.Stdin) {
		fmt.Fprintln(os.Stderr, "Owned CAX lifecycle replay rejected")
		os.Exit(1)
	}
}

func send(root string, input io.Reader) bool {
	keys := filepath.Join(root, "keys")
	config := filepath.Join(root, "config.jws")
	signer := filepath.Join(keys, "public", "config-signing.jwk")
	project, err := deployment.LoadLocalProject(filepath.Join(root, "local-project.jws"), config, signer)
	if err != nil || project.Root != root || (project.Profile != "logingov-real" && project.Profile != "fixture") {
		return false
	}
	manifest, err := deployment.Load(config, signer, "local", time.Now())
	if err != nil || manifest.CSPID != "logingov" {
		return false
	}
	origin, err := url.Parse(manifest.CAXInternalURL)
	if err != nil || origin.Scheme != "https" || origin.Hostname() != "cax.localhost" || origin.Port() == "" {
		return false
	}
	var event federation.LifecycleInvalidation
	decoder := json.NewDecoder(io.LimitReader(input, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&event) != nil || decoder.Decode(new(any)) != io.EOF || event.Issuer != "agency-a" ||
		event.ServiceId != "retirement" || !time.Now().Before(event.ExpiresAt) {
		return false
	}
	agency, err := trust.LoadKeys(filepath.Join(keys, "agency-a"))
	if err != nil {
		return false
	}
	signed, err := trust.Sign(event, agency.Signing, "cax-lifecycle+jws")
	if err != nil {
		return false
	}
	body, err := json.Marshal(federation.Envelope{Payload: signed})
	if err != nil {
		return false
	}
	identity, err := transport.LoadIdentity(keys, "agency-a")
	if err != nil {
		return false
	}
	response, err := identity.Client("cax").Post(origin.String()+"/internal/v1/events", "application/json", bytes.NewReader(body))
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusNoContent
}
