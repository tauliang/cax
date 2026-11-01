package conformance

import (
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
)

type localOnly struct {
	base   http.RoundTripper
	denied atomic.Int64
}

func (g *localOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	ip := net.ParseIP(r.URL.Hostname())
	if ip == nil || !ip.IsLoopback() {
		g.denied.Add(1)
		return nil, errors.New("external network forbidden by conformance test")
	}
	return g.base.RoundTrip(r)
}
func guardProviderNetwork(t *testing.T) *localOnly {
	t.Helper()
	old := http.DefaultTransport
	g := &localOnly{base: old}
	http.DefaultTransport = g
	t.Cleanup(func() { http.DefaultTransport = old })
	return g
}
func TestOfflineProviderNetworkGuardDeniesBeforeDNS(t *testing.T) {
	g := guardProviderNetwork(t)
	if _, e := http.Get("https://external.invalid/secret"); e == nil || g.denied.Load() != 1 {
		t.Fatal("external network was not denied")
	}
}
