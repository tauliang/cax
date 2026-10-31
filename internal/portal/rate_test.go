package portal

import (
	"testing"
	"time"
)

func TestDashboardRefreshBudgetIsPerSessionAndRecovers(t *testing.T) {
	f := newFixture(t)
	a, csrf := f.loggedIn(t)
	for range 60 {
		if w := f.call(t, "GET", "/api/my-services", nil, a, csrf); w.Code != 200 {
			t.Fatalf("budget denied early: %d", w.Code)
		}
	}
	w := f.call(t, "GET", "/api/my-services", nil, a, csrf)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("refresh abuse not limited")
	}
	b, csrfB := f.loggedIn(t)
	if w := f.call(t, "GET", "/api/my-services", nil, b, csrfB); w.Code != 200 {
		t.Fatal("another session inherited limit")
	}
	f.advance(time.Minute)
	if w := f.call(t, "GET", "/api/my-services", nil, a, csrf); w.Code != 200 {
		t.Fatal("refresh budget never recovered")
	}
}
