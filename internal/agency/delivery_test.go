package agency

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/transport"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
)

func deliverySeed(t *testing.T, s *Store, now time.Time, owners int) {
	t.Helper()
	for i := range owners {
		owner := string(rune('a' + i))
		sub := federation.Subscription{Handle: owner + strings.Repeat("h", 42), Generation: 1, ExpiresAt: now.Add(10 * time.Minute)}
		if err := s.Subscribe(context.Background(), owner, "sid", trust.SubscriptionLease{ConsentID: "consent", Generation: 1, ExpiresAt: sub.ExpiresAt}, sub); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateRequest(context.Background(), owner, "create"); err != nil {
			t.Fatal(err)
		}
	}
}
func TestDeliveryLeasesRetryAndMinimalExpiry(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	s := store(t, "demo-a", Options{AgencyID: "agency-a", SecurityNow: func() time.Time { return now }})
	deliverySeed(t, s, now, 6)
	ctx := context.Background()
	claims, next, err := s.claimEvents(ctx, 4)
	if err != nil || len(claims) != 4 || next.IsZero() {
		t.Fatalf("claim=%d %v %v", len(claims), next, err)
	}
	second, _, err := s.claimEvents(ctx, 4)
	if err != nil || len(second) != 0 {
		t.Fatal("exceeded four persistent leases", err)
	}
	if err = s.finishEvent(ctx, claims[0], false, time.Second); err != nil {
		t.Fatal(err)
	}
	claims2, _, err := s.claimEvents(ctx, 4)
	if err != nil || len(claims2) != 1 {
		t.Fatal("freed slot unavailable", len(claims2), err)
	}
	now = now.Add(time.Second)
	retry, _, err := s.claimEvents(ctx, 4)
	if err != nil || len(retry) != 0 {
		t.Fatal("active slots exceeded", err)
	}
	now = now.Add(3 * time.Second)
	recovered, _, err := s.claimEvents(ctx, 4)
	if err != nil || len(recovered) == 0 {
		t.Fatal("restart leases did not recover", err)
	}
	if err = s.finishEvent(ctx, claims[0], true, 0); err != nil {
		t.Fatal(err)
	}
	var n int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox WHERE id=$1`, claims[0].event.Id).Scan(&n)
	if n != 1 {
		t.Fatal("stale lease acknowledged newer claim")
	}
	now = now.Add(5 * time.Minute)
	if err = s.CleanupEvents(ctx); err != nil {
		t.Fatal(err)
	}
	s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox`).Scan(&n)
	if n != 0 {
		t.Fatal("expired payload retained")
	}
	s.pool.QueryRow(ctx, `SELECT count(*) FROM event_deadletters`).Scan(&n)
	if n != 6 {
		t.Fatal("minimal deadletters missing", n)
	}
	now = now.Add(24 * time.Hour)
	if err = s.CleanupEvents(ctx); err != nil {
		t.Fatal(err)
	}
	s.pool.QueryRow(ctx, `SELECT count(*) FROM event_deadletters`).Scan(&n)
	if n != 0 {
		t.Fatal("deadletters exceeded 24 hours")
	}
}
func TestDeliveryRetryExactBackoffAndJitterBounds(t *testing.T) {
	for i, seconds := range []int{1, 2, 4, 8, 16, 30, 30, 30} {
		base := time.Duration(seconds) * time.Second
		for _, sample := range []float64{0, 0.5, 1} {
			got := retryDelay(i+1, sample)
			want := time.Duration(float64(base) * (0.8 + 0.4*sample))
			if got != want {
				t.Fatalf("attempt=%d sample=%v got=%v want=%v", i+1, sample, got, want)
			}
		}
	}
}

type observedTimer struct {
	c       chan time.Time
	stopped atomic.Bool
}

func (t *observedTimer) channel() <-chan time.Time { return t.c }
func (t *observedTimer) stop()                     { t.stopped.Store(true) }

type scheduledTimer struct {
	timer *observedTimer
	delay time.Duration
}

func awaitDelivery(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("delivery condition timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func TestDeliveryInjectedTimerSleepsUntilCommittedWorkExpiryAndShutdown(t *testing.T) {
	for _, tc := range []struct {
		name        string
		nanoseconds int
	}{
		{"microsecond-aligned", 123456000},
		{"sub-microsecond", 123456789},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var clock atomic.Int64
			clock.Store(time.Date(2026, 11, 2, 0, 0, 0, tc.nanoseconds, time.UTC).UnixNano())
			now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
			s := store(t, "demo-a", Options{AgencyID: "agency-a", SecurityNow: now})
			keys, err := trust.NewKeys()
			if err != nil {
				t.Fatal(err)
			}
			timers := make(chan scheduledTimer, 20)
			awaitTimer := func() scheduledTimer {
				t.Helper()
				select {
				case timer := <-timers:
					return timer
				case <-time.After(4 * time.Second):
					t.Fatal("delivery timer was not scheduled")
					return scheduledTimer{}
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			validUntil := now().Add(time.Hour)
			go func() {
				done <- s.RunDelivery(ctx, DeliveryOptions{URL: "https://cax.invalid", Client: &http.Client{}, Signing: keys.Signing, ValidUntil: validUntil, timer: func(d time.Duration) deliveryTimer {
					v := &observedTimer{c: make(chan time.Time, 1)}
					timers <- scheduledTimer{v, d}
					return v
				}})
			}()
			first := awaitTimer()
			if first.delay != time.Hour {
				t.Fatal("idle timer not validity bound", first.delay)
			}
			time.Sleep(40 * time.Millisecond)
			if len(timers) != 0 || s.DeliveryMetrics().Attempts != 0 {
				t.Fatal("idle work polled")
			}
			// A rolled-back direct SQL producer must not wake LISTEN.
			tx, err := s.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, err = tx.Exec(ctx, `INSERT INTO subscriptions(handle,service_id,session_id,consent_id,generation,expires_at,retired) VALUES(repeat('r',43),'demo-a','','',1,$1,true)`, now().Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if err = tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case <-timers:
				t.Fatal("rollback woke delivery")
			case <-time.After(40 * time.Millisecond):
			}
			requestedDeadline := now().Add(time.Minute)
			var persistedDeadline time.Time
			err = s.pool.QueryRow(ctx, `INSERT INTO subscriptions(handle,service_id,session_id,consent_id,generation,expires_at,retired) VALUES(repeat('r',43),'demo-a','','',1,$1,true) RETURNING expires_at`, requestedDeadline).Scan(&persistedDeadline)
			if err != nil {
				t.Fatal(err)
			}
			if !persistedDeadline.Equal(requestedDeadline.Truncate(time.Microsecond)) {
				t.Fatalf("unexpected persisted deadline: got %s, requested %s", persistedDeadline, requestedDeadline)
			}
			next := awaitTimer()
			if want := persistedDeadline.Sub(now()); next.delay != want || !first.timer.stopped.Load() {
				t.Fatalf("committed notification failed: got %v, want %v", next.delay, want)
			}
			clock.Store(persistedDeadline.UnixNano())
			next.timer.c <- now()
			after := awaitTimer()
			if want := validUntil.Sub(persistedDeadline); after.delay != want {
				t.Fatalf("expiry failed to return to idle: got %v, want %v", after.delay, want)
			}
			var n int
			if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM subscriptions`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Fatal("expiry did not clean subscription")
			}
			cancel()
			select {
			case err = <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("shutdown failed to join")
			}
		})
	}
}
func TestDeliveryMTLSRetryPersistentAndSlowCallbackBusinessLiveness(t *testing.T) {
	s := store(t, "demo-a", Options{AgencyID: "agency-a"})
	keys, err := trust.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err = transport.Provision(root); err != nil {
		t.Fatal(err)
	}
	cax, err := transport.LoadIdentity(root, "cax")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := transport.LoadIdentity(root, "agency-a")
	if err != nil {
		t.Fatal(err)
	}
	var active, maximum, calls atomic.Int32
	entered := make(chan struct{}, 10)
	release := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for {
			old := maximum.Load()
			if old >= n || maximum.CompareAndSwap(old, n) {
				break
			}
		}
		if r.URL.Path != "/internal/v1/events" {
			t.Error("delivery path changed by trailing origin slash")
			w.WriteHeader(404)
			return
		}
		if _, err := transport.Caller(r, "agency-a"); err != nil {
			t.Error(err)
			w.WriteHeader(403)
			return
		}
		var envelope federation.Envelope
		if json.NewDecoder(r.Body).Decode(&envelope) != nil {
			t.Error("envelope")
		}
		if _, err := trust.VerifyLifecycle(envelope.Payload, &keys.Signing.PublicKey, "agency-a", "demo-a", time.Now()); err != nil {
			t.Error(err)
		}
		calls.Add(1)
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		if calls.Load() <= 4 {
			w.WriteHeader(503)
		} else {
			w.WriteHeader(204)
		}
	}))
	srv.TLS = cax.ServerTLS()
	srv.StartTLS()
	defer srv.Close()
	deliverySeed(t, s, time.Now(), 6)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	options := DeliveryOptions{URL: srv.URL + "/", Client: identity.Client("cax"), Signing: keys.Signing, ValidUntil: time.Now().Add(time.Hour), jitter: func() float64 { return 0 }}
	go func() { done <- s.RunDelivery(ctx, options) }()
	for range 4 {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("four workers not started")
		}
	}
	// A second process cannot exceed four deliveries; ownership is agency-local.
	followerCtx, stopFollower := context.WithCancel(ctx)
	followerDone := make(chan error, 1)
	go func() { followerDone <- s.RunDelivery(followerCtx, options) }()
	select {
	case <-followerDone:
		t.Fatal("idle follower returned for polling instead of waiting on DB leadership")
	case <-time.After(40 * time.Millisecond):
	}
	stopFollower()
	if err = <-followerDone; err != nil {
		t.Fatal("follower cancellation", err)
	}
	business, cancelBusiness := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancelBusiness()
	if _, err = s.CreateRequest(business, "unrelated-business", "key"); err != nil {
		t.Fatal("HTTP held DB admission lock", err)
	}
	close(release)
	awaitDelivery(t, func() bool {
		var n int
		s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox`).Scan(&n)
		return n == 0
	})
	if maximum.Load() > 4 || calls.Load() < 7 {
		t.Fatal("worker/retry bound", maximum.Load(), calls.Load())
	}
	metrics := s.DeliveryMetrics()
	if metrics.Delivered != 6 || metrics.Failed < 1 || metrics.LatencySeconds <= 0 {
		t.Fatal("delivery metrics", metrics)
	}
	raw, _ := json.Marshal(metrics)
	for _, secret := range []string{"subscription", "consent", "subject", "event", "handle", "sid"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("metric privacy", string(raw))
		}
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}
func TestDeliveryAttemptDeadlineAndExpiryStop(t *testing.T) {
	now := time.Now()
	s := store(t, "demo-a", Options{AgencyID: "agency-a"})
	deliverySeed(t, s, now, 1)
	claims, _, err := s.claimEvents(context.Background(), 4)
	if err != nil || len(claims) != 1 {
		t.Fatal(err)
	}
	keys, _ := trust.NewKeys()
	var bound time.Duration
	client := &http.Client{Transport: deliveryRoundTrip(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		if !ok {
			t.Error("deadline absent")
		}
		bound = time.Until(deadline)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	claims[0].until = time.Now().Add(40 * time.Millisecond)
	start := time.Now()
	if s.deliver(context.Background(), DeliveryOptions{URL: "https://cax.invalid", Client: client, Signing: keys.Signing}, claims[0]) {
		t.Fatal("timeout ACK")
	}
	if bound > 40*time.Millisecond || time.Since(start) > time.Second {
		t.Fatal("attempt deadline unbounded", bound)
	}
	claims[0].until = time.Now()
	if s.deliver(context.Background(), DeliveryOptions{}, claims[0]) {
		t.Fatal("expired delivery")
	}
	if s.DeliveryMetrics().Attempts != 1 {
		t.Fatal("expired event attempted")
	}
}

type deliveryRoundTrip func(*http.Request) (*http.Response, error)

func (f deliveryRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeliveryLeaderConnectionLossCancelsAndRestartRecoversLeases(t *testing.T) {
	s := store(t, "demo-a", Options{AgencyID: "agency-a"})
	keys, _ := trust.NewKeys()
	deliverySeed(t, s, time.Now(), 1)
	entered := make(chan struct{}, 1)
	var requests atomic.Int32
	client := &http.Client{Transport: deliveryRoundTrip(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		entered <- struct{}{}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	options := DeliveryOptions{URL: "https://cax.invalid", Client: client, Signing: keys.Signing, ValidUntil: time.Now().Add(time.Hour)}
	go func() { done <- s.RunDelivery(ctx, options) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("delivery not entered")
	}
	// Kill only this test database's advisory-lock owner, simulating LISTEN loss.
	var terminated bool
	err := s.pool.QueryRow(ctx, `SELECT pg_terminate_backend(pid) FROM pg_locks WHERE locktype='advisory' AND objid=1790634829 AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`).Scan(&terminated)
	if err != nil || !terminated {
		t.Fatal("leader loss setup", err)
	}
	select {
	case err = <-done:
		if !errors.Is(err, ErrUnavailable) {
			t.Fatal("leader loss not surfaced", err)
		}
	case <-time.After(time.Second):
		t.Fatal("leader loss did not cancel/join HTTP")
	}
	options.Client = &http.Client{Transport: deliveryRoundTrip(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		w := httptest.NewRecorder()
		w.WriteHeader(204)
		return w.Result(), nil
	})}
	go func() { done <- s.RunDelivery(ctx, options) }()
	// Persistent lease+backoff prevents an immediate overlapping attempt.
	time.Sleep(40 * time.Millisecond)
	if requests.Load() != 1 {
		t.Fatal("restart ignored persistent lease")
	}
	awaitDelivery(t, func() bool {
		var n int
		s.pool.QueryRow(ctx, `SELECT count(*) FROM event_outbox`).Scan(&n)
		return n == 0
	})
	if requests.Load() != 2 {
		t.Fatal("lease recovery duplicated work", requests.Load())
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDeliveryMigrationPreservesPopulatedSchemaFiveAndReruns(t *testing.T) {
	ctx := context.Background()
	dsn, _ := database(t)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, schema+reviewerMigration+workflowMigration+grantsMigration+eventsMigration+eventIssuerMigration+`CREATE TABLE agency_schema_version(version integer NOT NULL);INSERT INTO agency_schema_version VALUES(5);INSERT INTO agency_metadata(singleton,service_id,agency_id) VALUES(true,'demo-a','agency-a');INSERT INTO accounts(id) VALUES('old');INSERT INTO subject_aliases(subject,account_id) VALUES('private-owner','old');INSERT INTO grants(account_id,state) VALUES('old','unconnected');INSERT INTO requests(id,account_id,service_id,state,policy_version,decision_ref) VALUES('existing','old','demo-a','pending','v1','ref');INSERT INTO subscriptions(handle,account_id,service_id,session_id,consent_id,generation,expires_at) VALUES(repeat('m',43),'old','demo-a','private-session','private-consent',1,clock_timestamp()+interval '10 minutes');UPDATE requests SET version=version+1 WHERE id='existing'`)
	if err != nil {
		t.Fatal(err)
	}
	var before []byte
	var expiry time.Time
	if err = conn.QueryRow(ctx, `SELECT payload,expires_at FROM event_outbox`).Scan(&before, &expiry); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s, err := NewStoreWithOptions(ctx, dsn, "demo-a", Options{AgencyID: "agency-a"})
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	var after []byte
	var retained time.Time
	var attempts, version int
	if err = conn.QueryRow(ctx, `SELECT payload,expires_at,attempts FROM event_outbox`).Scan(&after, &retained, &attempts); err != nil {
		t.Fatal(err)
	}
	conn.QueryRow(ctx, `SELECT max(version) FROM agency_schema_version`).Scan(&version)
	if string(before) != string(after) || !expiry.Equal(retained) || attempts != 0 || version != 6 {
		t.Fatal("migration altered existing event or version")
	}
	for _, table := range []string{"accounts", "subject_aliases", "requests", "grants", "subscriptions", "event_outbox"} {
		var n int
		if err = conn.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 1 {
			t.Fatal("migration lost state", table, n, err)
		}
	}
}
