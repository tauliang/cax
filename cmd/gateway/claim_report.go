package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/logingov"
)

const claimReportFile = "logingov-claim-presence.json"

func claimReportObserver(m deployment.Manifest, fixture, dir string) (func(logingov.ClaimReport), error) {
	if dir == "" {
		return nil, nil
	}
	invalid := errors.New("gateway runtime: claim reporting requires a fresh private directory and local registered Login.gov")
	if m.Mode != "local" || m.CSPID != "logingov" || m.Upstream == nil || m.Upstream.Issuer != logingov.SandboxIssuer || fixture == "true" {
		return nil, invalid
	}
	open := func() (*os.Root, error) {
		path, err := filepath.EvalSymlinks(dir)
		if err != nil || !filepath.IsAbs(dir) || path != dir {
			return nil, invalid
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, invalid
		}
		info, err := root.Stat(".")
		if err != nil || info.Mode().Perm() != 0700 {
			root.Close()
			return nil, invalid
		}
		return root, nil
	}
	root, err := open()
	if err != nil {
		return nil, err
	}
	_, err = root.Lstat(claimReportFile)
	root.Close()
	if !errors.Is(err, os.ErrNotExist) {
		return nil, invalid
	}
	var once sync.Once
	return func(report logingov.ClaimReport) {
		once.Do(func() {
			root, err := open()
			if err != nil {
				return
			}
			defer root.Close()
			file, err := root.OpenFile(claimReportFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return
			}
			writeErr := json.NewEncoder(file).Encode(report)
			closeErr := file.Close()
			if writeErr != nil || closeErr != nil {
				_ = root.Remove(claimReportFile)
			}
		})
	}, nil
}
