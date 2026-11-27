package deployment

import (
	"strings"
	"testing"
)

func TestCanonicalDNSNamesExcludeBrowserAliasesAndInvalidLabels(t *testing.T) {
	for _, host := range []string{"cax.localhost", "agency-a.demo.test", "localhost", strings.Repeat("a", 63) + ".test"} {
		if !canonicalDNSHost(host) {
			t.Fatalf("valid ASCII host rejected: %q", host)
		}
	}
	for _, host := range []string{"", strings.Repeat("a", 254), strings.Repeat("a", 64) + ".test", "a..test", "-a.test", "a-.test", "é.test", "a_.test", "a.123", "0x7f000001", "2130706433", "agency.test."} {
		if canonicalDNSHost(host) {
			t.Fatalf("browser alias/invalid DNS accepted: %q", host)
		}
	}
}
