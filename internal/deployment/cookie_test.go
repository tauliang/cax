package deployment

import "testing"

func TestPublicServicesCannotShareBrowserCookieHosts(t *testing.T) {
	f := validFixture(t)
	for _, change := range []func(*Manifest){
		func(m *Manifest) { m.GatewayPublicURL = "http://cax.localhost:8081" },
		func(m *Manifest) { m.GatewayPublicURL = "http://CAX.localhost:8081" },
		func(m *Manifest) { m.GatewayPublicURL = "http://cax.localhost.:8081" },
		func(m *Manifest) {
			m.PortalURL = "https://é.localhost:8080"
			m.GatewayPublicURL = "https://xn--9ca.localhost:8081"
		},
		func(m *Manifest) {
			m.PortalURL = "https://İ.localhost:8080"
			m.GatewayPublicURL = "https://xn--i-9bb.localhost:8081"
		},
		func(m *Manifest) {
			m.PortalURL = "https://127.0.0.1:8080"
			m.GatewayPublicURL = "https://0x7f000001:8081"
		},
		func(m *Manifest) {
			m.PortalURL = "https://127.0.0.1:8080"
			m.GatewayPublicURL = "https://2130706433:8081"
		},
		func(m *Manifest) {
			m.Agencies[0].PublicURL = "http://cax.localhost:8082"
			m.Catalog.Services[0].SupportUrl = m.Agencies[0].PublicURL + "/support"
		},
		func(m *Manifest) {
			m.Agencies[1].PublicURL = "http://agency-a.localhost:8083"
			m.Catalog.Services[1].SupportUrl = m.Agencies[1].PublicURL + "/support"
		},
	} {
		f.write(t, change, "cax-config+jws")
		if _, err := Load(f.manifestPath, f.signerPath, "local", f.now); err == nil {
			t.Fatal("shared cookie host accepted")
		}
	}
}
