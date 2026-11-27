package transport

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInternalCARotationRequiresMatchingRoleIdentities(t *testing.T) {
	load := func(root, role string) Identity {
		t.Helper()
		identity, err := LoadIdentity(root, role)
		if err != nil {
			t.Fatal(err)
		}
		return identity
	}
	oldRoot, newRoot := t.TempDir(), t.TempDir()
	for _, root := range []string{oldRoot, newRoot} {
		if err := Provision(root); err != nil {
			t.Fatal(err)
		}
	}
	oldCAX, newCAX := load(oldRoot, "cax"), load(newRoot, "cax")
	oldAgency, newAgency := load(oldRoot, "agency-a"), load(newRoot, "agency-a")
	start := func(identity Identity) *httptest.Server {
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := Caller(r, "cax"); err != nil {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		s.Config.ErrorLog = log.New(io.Discard, "", 0)
		s.TLS = identity.ServerTLS()
		s.StartTLS()
		t.Cleanup(s.Close)
		return s
	}
	oldServer, newServer := start(oldAgency), start(newAgency)
	for _, tc := range []struct {
		name   string
		client Identity
		server *httptest.Server
		status int
	}{
		{"original pair", oldCAX, oldServer, 204},
		{"replacement pair", newCAX, newServer, 204},
		{"retired trust root", oldCAX, newServer, 0},
		{"early replacement client", newCAX, oldServer, 0},
		{"replacement CA with retired certificate", Identity{Certificate: oldCAX.Certificate, Roots: newCAX.Roots, Role: "cax"}, newServer, 0},
		{"replacement CA with wrong caller role", load(newRoot, "operator"), newServer, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tc.client.Client("agency-a").Get(tc.server.URL)
			if err != nil {
				if tc.status != 0 {
					t.Fatal("expected the configured client to reach the role check", err)
				}
				return
			}
			defer res.Body.Close()
			if res.StatusCode != tc.status {
				t.Fatalf("got status %d, want %d", res.StatusCode, tc.status)
			}
		})
	}
}
