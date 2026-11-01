package agency

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/tauliang/cax/internal/federation"
	"github.com/tauliang/cax/internal/trust"
)

const deliveryWorkers = 4
const deliveryDeadline = 2 * time.Second

type deliveryClaim struct {
	event    federation.LifecycleInvalidation
	token    string
	attempts int
	until    time.Time
}
type deliveryMetrics struct{ attempts, delivered, failed, latencyNS, queueAgeNS atomic.Int64 }

// DeliveryMetrics exposes only aggregate process measurements, with no labels.
type DeliveryMetrics struct {
	Attempts        int64   `json:"attempts"`
	Delivered       int64   `json:"delivered"`
	Failed          int64   `json:"failed"`
	LatencySeconds  float64 `json:"latency_seconds_total"`
	QueueAgeSeconds float64 `json:"oldest_pending_age_seconds"`
}

func (s *Store) DeliveryMetrics() DeliveryMetrics {
	m := &s.deliveryMetrics
	return DeliveryMetrics{m.attempts.Load(), m.delivered.Load(), m.failed.Load(), float64(m.latencyNS.Load()) / 1e9, float64(m.queueAgeNS.Load()) / 1e9}
}

func retryDelay(attempt int, sample float64) time.Duration {
	base := time.Second
	for i := 1; i < attempt && base < 30*time.Second; i++ {
		base *= 2
	}
	if base > 30*time.Second {
		base = 30 * time.Second
	}
	return time.Duration(float64(base) * (0.8 + 0.4*sample))
}

// claimEvents takes the same capacity-FIRST lock as business writes. Only this
// short transaction owns DB locks; signing and HTTP run after commit.
func (s *Store) claimEvents(ctx context.Context, limit int) ([]deliveryClaim, time.Time, error) {
	var claims []deliveryClaim
	var next *time.Time
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		now := s.securityNow()
		if _, err := tx.Exec(ctx, `SELECT expire_lifecycle_events($1)`, now); err != nil {
			return dbError(err)
		}
		var leased int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM event_outbox WHERE state='pending' AND lease_until>$1`, now).Scan(&leased); err != nil {
			return dbError(err)
		}
		if limit > deliveryWorkers-leased {
			limit = deliveryWorkers - leased
		}
		if limit > 0 {
			rows, err := tx.Query(ctx, `SELECT payload,attempts FROM event_outbox WHERE state='pending' AND next_attempt<=$1 AND (lease_until IS NULL OR lease_until<=$1) AND expires_at>$1 ORDER BY next_attempt,occurred_at,id LIMIT $2 FOR UPDATE`, now, limit)
			if err != nil {
				return dbError(err)
			}
			for rows.Next() {
				var raw []byte
				var c deliveryClaim
				if err = rows.Scan(&raw, &c.attempts); err != nil {
					rows.Close()
					return dbError(err)
				}
				if json.Unmarshal(raw, &c.event) != nil {
					rows.Close()
					return ErrUnavailable
				}
				c.attempts++
				c.token = opaque("lease_")
				c.until = now.Add(deliveryDeadline)
				if c.event.ExpiresAt.Before(c.until) {
					c.until = c.event.ExpiresAt
				}
				claims = append(claims, c)
			}
			rows.Close()
			if err = rows.Err(); err != nil {
				return dbError(err)
			}
			for _, c := range claims {
				if _, err = tx.Exec(ctx, `UPDATE event_outbox SET attempts=$2,lease_token=$3,lease_until=$4,next_attempt=$5 WHERE id=$1`, c.event.Id, c.attempts, c.token, c.until, c.until.Add(retryDelay(c.attempts, 0.5))); err != nil {
					return dbError(err)
				}
			}
		}
		// When all persistent slots are leased, ready unclaimed work must not cause
		// a zero-duration spin. Expiry/recovery still wakes without a new producer.
		full := leased+len(claims) >= deliveryWorkers
		if err := tx.QueryRow(ctx, `SELECT min(due) FROM (
   SELECT LEAST(expires_at,CASE WHEN $2 AND (lease_until IS NULL OR lease_until<=$1) THEN NULL ELSE GREATEST(next_attempt,lease_until) END) due FROM event_outbox WHERE state='pending'
   UNION ALL SELECT lease_until FROM event_outbox WHERE lease_until>$1
   UNION ALL SELECT retain_until FROM event_deadletters
   UNION ALL SELECT retain_until FROM event_outbox WHERE state='dead'
   UNION ALL SELECT expires_at FROM subscriptions WHERE expires_at>$1) due`, now, full).Scan(&next); err != nil {
			return dbError(err)
		}
		var age float64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(EXTRACT(EPOCH FROM ($1::timestamptz-min(occurred_at))),0)::float8 FROM event_outbox WHERE state='pending'`, now).Scan(&age); err != nil {
			return dbError(err)
		}
		s.deliveryMetrics.queueAgeNS.Store(int64(age * 1e9))
		return nil
	})
	if next == nil {
		return claims, time.Time{}, err
	}
	return claims, *next, err
}
func (s *Store) finishEvent(ctx context.Context, c deliveryClaim, success bool, retry time.Duration) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		var err error
		if success {
			_, err = tx.Exec(ctx, `DELETE FROM event_outbox WHERE id=$1 AND lease_token=$2`, c.event.Id, c.token)
		} else {
			_, err = tx.Exec(ctx, `UPDATE event_outbox SET lease_token=NULL,lease_until=NULL,next_attempt=$3 WHERE id=$1 AND lease_token=$2`, c.event.Id, c.token, s.securityNow().Add(retry))
		}
		return dbError(err)
	})
}

type deliveryTimer interface {
	channel() <-chan time.Time
	stop()
}
type wallDeliveryTimer struct{ *time.Timer }

func (t wallDeliveryTimer) channel() <-chan time.Time { return t.C }
func (t wallDeliveryTimer) stop()                     { t.Stop() }

// DeliveryOptions receives only signed deployment routing and agency-owned keys.
type DeliveryOptions struct {
	URL        string
	Client     *http.Client
	Signing    *ecdsa.PrivateKey
	ValidUntil time.Time
	timer      func(time.Duration) deliveryTimer
	jitter     func() float64
}
type deliveryResult struct {
	claim   deliveryClaim
	success bool
}

// RunDelivery is a cancellable runtime hook. A dedicated PostgreSQL connection
// owns leadership and LISTEN. Its loss cancels all attempts before returning.
// Leases persist through crashes; slot admission also bounds overlapping leaders.
func (s *Store) RunDelivery(parent context.Context, o DeliveryOptions) (result error) {
	u, err := url.Parse(o.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || o.Client == nil || o.Signing == nil || o.ValidUntil.IsZero() {
		return ErrConflict
	}
	o.URL = strings.TrimRight(o.URL, "/")
	if !s.securityNow().Before(o.ValidUntil) {
		return ErrUnavailable
	}
	if o.timer == nil {
		o.timer = func(d time.Duration) deliveryTimer { return wallDeliveryTimer{time.NewTimer(d)} }
	}
	if o.jitter == nil {
		o.jitter = rand.Float64
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer func() {
		if parent.Err() != nil {
			result = nil
		}
	}()
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return ErrUnavailable
	}
	// Close rather than return a LISTEN/session-lock connection to the pool.
	defer conn.Release()
	defer conn.Conn().Close(context.Background())
	// Standby processes wait inside PostgreSQL, without polling an idle queue
	// or returning to the runtime's transient-error retry loop.
	if _, err = conn.Exec(ctx, `SELECT pg_advisory_lock(1790634829)`); err != nil {
		return ErrUnavailable
	}
	if _, err = conn.Exec(ctx, `LISTEN cax_lifecycle_delivery`); err != nil {
		return ErrUnavailable
	}
	wake := make(chan struct{}, 1)
	lost := make(chan struct{})
	var work sync.WaitGroup
	work.Add(1)
	go func() {
		defer work.Done()
		defer close(lost)
		for {
			if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
				cancel()
				return
			}
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}()
	defer func() { cancel(); work.Wait() }()
	completed := make(chan deliveryResult, deliveryWorkers)
	active := 0
	for ctx.Err() == nil {
		claims, next, err := s.claimEvents(ctx, deliveryWorkers-active)
		if err != nil {
			return err
		}
		for _, c := range claims {
			active++
			work.Add(1)
			go func(c deliveryClaim) {
				defer work.Done()
				ok := s.deliver(ctx, o, c)
				select {
				case completed <- deliveryResult{c, ok}:
				case <-ctx.Done():
				}
			}(c)
		}
		if active == deliveryWorkers {
			next = time.Time{}
		}
		if next.IsZero() || o.ValidUntil.Before(next) {
			next = o.ValidUntil
		}
		delay := next.Sub(s.securityNow())
		if delay < 0 {
			delay = 0
		}
		timer := o.timer(delay)
		select {
		case <-ctx.Done():
			timer.stop()
			if parent.Err() != nil {
				return nil
			}
			return ErrUnavailable
		case <-lost:
			timer.stop()
			return ErrUnavailable
		case <-wake:
			timer.stop()
		case result := <-completed:
			timer.stop()
			active--
			if err := s.finishEvent(ctx, result.claim, result.success, retryDelay(result.claim.attempts, o.jitter())); err != nil {
				return err
			}
		case <-timer.channel():
			if !s.securityNow().Before(o.ValidUntil) {
				return ErrUnavailable
			}
		}
	}
	if parent.Err() != nil {
		return nil
	}
	return ErrUnavailable
}
func (s *Store) deliver(parent context.Context, o DeliveryOptions, c deliveryClaim) bool {
	remaining := c.until.Sub(s.securityNow())
	if remaining <= 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, remaining)
	defer cancel()
	start := time.Now()
	s.deliveryMetrics.attempts.Add(1)
	success := false
	defer func() {
		s.deliveryMetrics.latencyNS.Add(time.Since(start).Nanoseconds())
		if success {
			s.deliveryMetrics.delivered.Add(1)
		} else {
			s.deliveryMetrics.failed.Add(1)
		}
	}()
	signed, err := trust.Sign(c.event, o.Signing, "cax-lifecycle+jws")
	if err != nil {
		return false
	}
	raw, err := json.Marshal(federation.Envelope{Payload: signed})
	if err != nil || len(raw) > 65536 {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.URL+"/internal/v1/events", bytes.NewReader(raw))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	// No redirects: signed events may only go to the configured CAX origin.
	client := *o.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	success = response.StatusCode == http.StatusNoContent
	return success
}
