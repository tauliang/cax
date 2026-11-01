package conformance

import (
	"context"
	"github.com/tauliang/cax/internal/trust"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReflectedIdentityInFailureCannotPass(t *testing.T) {
	keys, e := trust.NewKeys()
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		w.Write([]byte(`{"code":"forbidden","message":"synthetic-private-subject"}`))
	}))
	defer server.Close()
	r := &runner{ctx: context.Background(), c: Config{Endpoint: server.URL, Agency: "agency-a", Service: "reference", Provider: "synthetic"}, client: server.Client(), gateway: keys, encryption: &keys.Encryption.PublicKey, signing: &keys.Signing.PublicKey, thumb: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}
	_, _, e = r.request("/federation/v2/access-status:batch", "synthetic-private-subject", "status", nil, nil)
	if e == nil {
		t.Fatal("reflected private subject in denied response accepted")
	}
}
