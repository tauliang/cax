package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/tauliang/cax/internal/deployment"
)

func projectCommand(action, name, keys, config, resourceFile string, real bool, out, diagnostic io.Writer) int {
	root, err := filepath.Abs(filepath.Dir(config))
	if err != nil {
		return 1
	}
	tokens := map[string]string{}
	for _, suffix := range []string{"A", "B", "C", "D"} {
		if value := os.Getenv("CAX_OPERATOR_TOKEN_" + suffix); value != "" {
			tokens["agency-"+strings.ToLower(suffix)] = value
		}
	}
	var p deployment.LocalProject
	if action == "init" {
		p, err = deployment.CreateLocalProject(root, name, config, keys, tokens, real)
	} else {
		p, err = deployment.LoadLocalProject(filepath.Join(root, "local-project.jws"), config, filepath.Join(keys, "public/config-signing.jwk"))
		if err == nil && (p.Root != root || name != "" && p.Project != name) {
			err = deployment.ErrInvalid
		}
		if err == nil && !p.Authorize("agency-a", tokens["agency-a"]) {
			err = deployment.ErrInvalid
		}
		if err == nil && action == "seal" {
			var resources []deployment.LocalResource
			f, e := os.Open(resourceFile)
			if e != nil {
				err = e
			} else {
				d := json.NewDecoder(io.LimitReader(f, 16385))
				d.DisallowUnknownFields()
				e = d.Decode(&resources)
				if e == nil && d.Decode(new(any)) != io.EOF {
					e = deployment.ErrInvalid
				}
				f.Close()
				if e != nil {
					err = e
				} else {
					err = deployment.SealLocalResources(root, config, keys, "agency-a", tokens["agency-a"], resources)
					p.Resources = resources
				}
			}
		} else if action != "inspect" {
			err = deployment.ErrInvalid
		}
	}
	if err != nil {
		fmt.Fprintln(diagnostic, "Local project operation rejected; existing private state is preserved.")
		return 1
	}
	// Hashes are useful only for authorization, never for operator output.
	data, _ := json.Marshal(p)
	var public map[string]any
	json.Unmarshal(data, &public)
	delete(public, "operator_hashes")
	if json.NewEncoder(out).Encode(public) != nil {
		return 1
	}
	return 0
}
