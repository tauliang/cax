package main

import (
	"context"
	"github.com/tauliang/cax/internal/fixtureidp"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSyntheticRuntimeFactoryAndRejections(t *testing.T) {
	f := setup(t)
	m := &f.settings.Manifest
	m.CSPID = "synthetic"
	m.IDMEIssuer = ""
	m.SyntheticProfile = "synthetic-validated-v1"
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	m.SyntheticIssuer = s.URL + "/synthetic"
	p, err := fixtureidp.New(fixtureidp.Options{Issuer: m.SyntheticIssuer, SyntheticProfile: m.SyntheticProfile, RedirectURI: m.GatewayPublicURL + "/auth/synthetic/callback"})
	must(t, err)
	s.Config.Handler = p.Handler()
	f.env["CAX_SYNTHETIC_PROFILE"] = m.SyntheticProfile
	if _, err = Build(context.Background(), f.settings, f.get); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"local", "staging"} {
		for _, provider := range []string{"idme", "logingov", "unknown"} {
			copy := f.settings
			copy.Manifest.Mode = mode
			copy.Manifest.CSPID = provider
			if _, err = Build(context.Background(), copy, f.get); err == nil {
				t.Fatal("synthetic controls accepted", mode, provider)
			}
		}
	}
	for _, value := range []string{"", "wrong"} {
		f.env["CAX_SYNTHETIC_PROFILE"] = value
		if _, err = Build(context.Background(), f.settings, f.get); err == nil {
			t.Fatal("mismatched profile accepted")
		}
	}
	f.env["CAX_SYNTHETIC_PROFILE"] = m.SyntheticProfile
	f.env["CAX_ALLOW_FIXTURE"] = "false"
	if _, err = Build(context.Background(), f.settings, f.get); err == nil {
		t.Fatal("synthetic opt-in absent")
	}
	f.env["CAX_ALLOW_FIXTURE"] = "true"
	m.SyntheticIssuer = "http://127.0.0.1:1/synthetic"
	if _, err = Build(context.Background(), f.settings, f.get); err == nil {
		t.Fatal("discovery absent")
	}
	m.CSPID = "unknown"
	m.SyntheticProfile = ""
	m.SyntheticIssuer = ""
	delete(f.env, "CAX_SYNTHETIC_PROFILE")
	if _, err = Build(context.Background(), f.settings, f.get); err == nil {
		t.Fatal("unknown CSP fallback")
	}
}
