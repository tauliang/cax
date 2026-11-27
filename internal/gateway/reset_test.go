package gateway

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSingletonResetRevokesOldRootsAndSameInstanceRetryIsNoop(t *testing.T) {
	f := setup(t)
	session := login(t, f)
	a := issue(t, f, session, "agency-a")
	request := map[string]string{"instance_id": strings.Repeat("n", 52)}
	for _, role := range []string{"", "agency-a", "operator"} {
		wantStatus(t, f.call(t, role, "POST", "/internal/v1/reset-contexts", request), 403)
	}
	for _, bad := range []map[string]string{{}, {"instance_id": "short"}, {"instance_id": strings.Repeat("x", 32) + ";bad"}, {"instance_id": strings.Repeat("x", 52), "sub": "private"}} {
		wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", bad), 400)
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", request), 204)
	if status(t, f, "agency-a", a.SessionID) {
		t.Fatal("new CAX process did not revoke previous agency root")
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/assertions", requestFor(t, f, session, "agency-a")), 401)
	fresh := login(t, f)
	b := issue(t, f, fresh, "agency-a")
	f.now = f.now.Add(10 * time.Minute)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", request), 204)
	if !status(t, f, "agency-a", b.SessionID) {
		t.Fatal("same-instance retry revoked a newly issued context")
	}
	request["instance_id"] = strings.Repeat("z", 52)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", request), 204)
	if status(t, f, "agency-a", b.SessionID) {
		t.Fatal("subsequent CAX restart left prior root alive")
	}
}

func TestSingletonResetRejectsAProviderCompletionAlreadyInFlight(t *testing.T) {
	f := setup(t)
	_, cookie := begin(t, f, "state", "binding")
	f.p.entered = make(chan struct{}, 1)
	f.p.release = make(chan struct{})
	done := make(chan string, 1)
	go func() {
		w := f.call(t, "", "GET", "/auth/idme/callback?state="+url.QueryEscape(f.p.state)+"&code=provider-code", nil, cookie)
		done <- w.Header().Get("Location")
	}()
	select {
	case <-f.p.entered:
	case <-time.After(time.Second):
		t.Fatal("provider exchange did not start")
	}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", map[string]string{"instance_id": strings.Repeat("n", 52)}), 204)
	close(f.p.release)
	u, err := url.Parse(<-done)
	check(t, err)
	if u.Query().Get("code") != "" || u.Query().Get("error") != "authentication_failed" || f.g.completions.Len() != 0 || f.g.contexts.Len() != 0 {
		t.Fatal("provider response crossing restart restored private context")
	}
}

func TestDelayedRetiredInstanceResetCannotRevokeTheNewCAXProcess(t *testing.T) {
	f := setup(t)
	a := map[string]string{"instance_id": strings.Repeat("a", 52)}
	b := map[string]string{"instance_id": strings.Repeat("b", 52)}
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", a), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", b), 204)
	current := login(t, f)
	claims := issue(t, f, current, "agency-a")
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", a), 409)
	if !status(t, f, "agency-a", claims.SessionID) {
		t.Fatal("delayed old reset revoked the current CAX process")
	}
}

func TestResetHistoryNeverEvictsAndFailsClosedAtCapacity(t *testing.T) {
	f := setup(t)
	for index := 0; index <= 10000; index++ {
		request := map[string]string{"instance_id": fmt.Sprintf("instance-%044d", index)}
		wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", request), 204)
	}
	current := map[string]string{"instance_id": fmt.Sprintf("instance-%044d", 10000)}
	retired := map[string]string{"instance_id": fmt.Sprintf("instance-%044d", 0)}
	unknown := map[string]string{"instance_id": fmt.Sprintf("instance-%044d", 10001)}
	context := login(t, f)
	claims := issue(t, f, context, "agency-a")
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", unknown), 503)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", current), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", retired), 409)
	if !status(t, f, "agency-a", claims.SessionID) {
		t.Fatal("capacity or stale reset cleared the current process roots")
	}
	f.now = f.now.Add(24 * time.Hour)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", retired), 409)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", current), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", unknown), 503)
}

func TestSingletonResetInvalidatesPendingLoginCompletion(t *testing.T) {
	f := setup(t)
	redeem := complete(t, f, "state", "binding")
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", map[string]string{"instance_id": strings.Repeat("n", 52)}), 204)
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/redeem", redeem), 400)
	_, cookie := begin(t, f, "state", "binding")
	providerState := f.p.state
	wantStatus(t, f.call(t, "cax", "POST", "/internal/v1/reset-contexts", map[string]string{"instance_id": strings.Repeat("z", 52)}), 204)
	wantStatus(t, f.call(t, "", "GET", "/auth/idme/callback?state="+url.QueryEscape(providerState)+"&code=provider-code", nil, cookie), 400)
	if f.g.contexts.Len() != 0 || f.g.completions.Len() != 0 {
		t.Fatal("reset restored pending authentication state")
	}
}
