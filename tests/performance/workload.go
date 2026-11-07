package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tauliang/cax/internal/contracts"
)

type browserSession struct {
	client   *http.Client
	csrf     string
	services map[string]bool
}
type Sample struct {
	ResponseBodyBytes int64          `json:"response_body_bytes"`
	LatencyMS         float64        `json:"latency_ms"`
	StatusCode        int            `json:"http_status"`
	Success           bool           `json:"success"`
	Unavailable       bool           `json:"unavailable"`
	Error             string         `json:"error,omitempty"`
	States            map[string]int `json:"states,omitempty"`
	Effects           map[string]int `json:"effects,omitempty"`
}
type Phase struct {
	Name               string    `json:"name"`
	StartedAt          time.Time `json:"started_at"`
	EndedAt            time.Time `json:"ended_at"`
	DrainedAt          time.Time `json:"drained_at"`
	PlannedSeconds     float64   `json:"planned_seconds"`
	ElapsedSeconds     float64   `json:"elapsed_seconds"`
	ElapsedClock       string    `json:"elapsed_clock"`
	WallElapsedSeconds float64   `json:"wall_elapsed_seconds"`
	Scheduled          int       `json:"scheduled"`
	Completed          int       `json:"completed"`
	Dropped            int       `json:"dropped"`
	Successes          int       `json:"successes"`
	Failures           int       `json:"failures"`
	Unavailable        int       `json:"unavailable_responses"`
	ActualRPS          float64   `json:"actual_rps"`
	P50MS              float64   `json:"p50_ms"`
	P95MS              float64   `json:"p95_ms"`
	P99MS              float64   `json:"p99_ms"`
	Samples            []Sample  `json:"samples"`
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || (ip != nil && ip.IsLoopback())
}
func localOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && loopback(u.Hostname()) && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/") && !u.ForceQuery
}
func localRedirect(r *http.Request, via []*http.Request) error {
	if len(via) >= 16 || !loopback(r.URL.Hostname()) || r.URL.User != nil || (r.URL.Scheme != "http" && r.URL.Scheme != "https") {
		return errors.New("local fixture redirect rejected")
	}
	return nil
}

func decodeResponse(response *http.Response, dst any) error {
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return errors.New("unexpected HTTP status")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(data) > 65536 {
		return errors.New("invalid response size")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid response JSON")
	}
	return nil
}
func jsonCall(ctx context.Context, client *http.Client, method, address string, input any, csrf string, dst any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return errors.New("invalid local request")
		}
		body = bytes.NewReader(data)
	}
	r, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return errors.New("invalid local destination")
	}
	if input != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	response, err := client.Do(r)
	if err != nil {
		return errors.New("local HTTP request failed")
	}
	if dst == nil {
		defer response.Body.Close()
		if response.StatusCode != 204 {
			return errors.New("unexpected HTTP status")
		}
		return nil
	}
	return decodeResponse(response, dst)
}

func authenticate(ctx context.Context, client *http.Client, base string, services []string) (browserSession, error) {
	r, _ := http.NewRequestWithContext(ctx, "GET", base+"/auth/login", nil)
	response, err := client.Do(r)
	if err != nil {
		return browserSession{}, errors.New("login_transport")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 65536))
	_ = response.Body.Close()
	if response.StatusCode != 200 || response.Request == nil || response.Request.URL.Path != "/authorize" {
		return browserSession{}, fmt.Errorf("fixture_selection_http_%d", response.StatusCode)
	}
	selection := *response.Request.URL
	query := selection.Query()
	query.Set("person_id", "person-a")
	selection.RawQuery = query.Encode()
	r, _ = http.NewRequestWithContext(ctx, "GET", selection.String(), nil)
	response, err = client.Do(r)
	if err != nil {
		return browserSession{}, errors.New("fixture_completion_transport")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 65536))
	_ = response.Body.Close()
	if response.StatusCode != 200 {
		return browserSession{}, fmt.Errorf("fixture_completion_http_%d", response.StatusCode)
	}
	var session contracts.Session
	if jsonCall(ctx, client, "GET", base+"/api/session", nil, "", &session) != nil || !session.Authenticated || len(session.CsrfToken) < 32 || !time.Now().Before(session.ExpiresAt) {
		return browserSession{}, errors.New("session_validation")
	}
	var consent contracts.Consent
	if jsonCall(ctx, client, "POST", base+"/api/consents", contracts.ConsentInput{ServiceIds: services, Purpose: "status"}, session.CsrfToken, &consent) != nil {
		return browserSession{}, errors.New("consent")
	}
	selected := make(map[string]bool, len(services))
	for _, service := range services {
		selected[service] = true
	}
	return browserSession{client: client, csrf: session.CsrfToken, services: selected}, nil
}

type countedBody struct {
	io.ReadCloser
	count int64
}

func (b *countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.count += int64(n)
	return n, err
}

func dashboard(ctx context.Context, browser browserSession, base string, uncached bool, expected int) (sample Sample) {
	start := time.Now()
	defer func() { sample.LatencyMS = float64(time.Since(start)) / float64(time.Millisecond) }()
	r, _ := http.NewRequestWithContext(ctx, "GET", base+"/api/my-services", nil)
	if uncached {
		r.Header.Set("Cache-Control", "no-cache")
		r.Header.Set("Pragma", "no-cache")
	}
	response, err := browser.client.Do(r)
	if err != nil {
		sample.Error = "transport"
		return
	}
	sample.StatusCode = response.StatusCode
	counted := &countedBody{ReadCloser: response.Body}
	response.Body = counted
	defer func() { sample.ResponseBodyBytes = counted.count }()
	var data contracts.Dashboard
	if decodeResponse(response, &data) != nil {
		sample.Error = "http_or_schema"
		return
	}
	if len(data.Statuses) != expected {
		sample.Error = "missing_services"
		return
	}
	states, effects := map[string]int{}, map[string]int{}
	seen := map[string]bool{}
	for _, status := range data.Statuses {
		if !browser.services[status.ServiceId] || seen[status.ServiceId] || !status.State.Valid() || !status.Effect.Valid() {
			sample.Error = "invalid_status"
			return
		}
		seen[status.ServiceId] = true
		states[string(status.State)]++
		effects[string(status.Effect)]++
		if status.State == contracts.ServiceStateUnavailable {
			sample.Unavailable = true
		}
	}
	sample.Success = true
	sample.States, sample.Effects = states, effects
	return
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	rank := int(math.Ceil(float64(len(sorted))*p)) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(sorted) {
		rank = len(sorted) - 1
	}
	return sorted[rank]
}

func runPhase(ctx context.Context, browsers []browserSession, base, name string, uncached bool, rps int, duration time.Duration, expected int) Phase {
	result := Phase{Name: name, PlannedSeconds: duration.Seconds(), Samples: []Sample{}}
	if ctx.Err() != nil {
		return result
	}
	started := time.Now()
	jobs := make(chan int, 64)
	var pending sync.WaitGroup
	var mu sync.Mutex
	workers := 32
	if workers > len(browsers) {
		workers = len(browsers)
	}
	for range workers {
		pending.Add(1)
		go func() {
			defer pending.Done()
			for index := range jobs {
				browser := browsers[index%len(browsers)]
				want := expected
				if want == 0 {
					want = len(browser.services)
				}
				sample := dashboard(ctx, browser, base, uncached, want)
				mu.Lock()
				result.Samples = append(result.Samples, sample)
				mu.Unlock()
			}
		}()
	}
	result.StartedAt = started.UTC()
	total := int(duration * time.Duration(rps) / time.Second)
	for index := 0; index < total; index++ {
		due := started.Add(time.Duration(index) * time.Second / time.Duration(rps))
		if delay := time.Until(due); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				break
			case <-timer.C:
			}
		}
		if ctx.Err() != nil {
			break
		}
		result.Scheduled++
		select {
		case jobs <- index:
		default:
			result.Dropped++
		}
	}
	if delay := time.Until(started.Add(duration)); delay > 0 && ctx.Err() == nil {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	ended := time.Now()
	result.ElapsedSeconds = ended.Sub(started).Seconds()
	result.ElapsedClock = "monotonic"
	result.EndedAt = ended.UTC()
	result.WallElapsedSeconds = result.EndedAt.Sub(result.StartedAt).Seconds()
	close(jobs)
	pending.Wait()
	result.DrainedAt = time.Now().UTC()
	result.Completed = len(result.Samples)
	latencies := make([]float64, 0, result.Completed)
	for _, sample := range result.Samples {
		latencies = append(latencies, sample.LatencyMS)
		if sample.Success {
			result.Successes++
		} else {
			result.Failures++
		}
		if sample.Unavailable {
			result.Unavailable++
		}
	}
	result.ActualRPS = float64(result.Completed) / result.ElapsedSeconds
	result.P50MS = percentile(latencies, .5)
	result.P95MS = percentile(latencies, .95)
	result.P99MS = percentile(latencies, .99)
	return result
}

// Bundle allocations represent synthetic session selections, not separate people.
func bundleSelections(catalog contracts.Catalog, count int) ([][]string, map[string]int, error) {
	allowed := map[string]bool{}
	for _, service := range catalog.Services {
		if !service.Simulation || service.Id == "" || allowed[service.Id] {
			return nil, nil, errors.New("invalid simulated catalog")
		}
		allowed[service.Id] = true
	}
	if len(catalog.Bundles) == 0 {
		return nil, nil, errors.New("fixture bundles unavailable")
	}
	seen := map[string]bool{}
	for _, bundle := range catalog.Bundles {
		if bundle.Id == "" || seen[bundle.Id] || len(bundle.ServiceIds) == 0 {
			return nil, nil, errors.New("invalid fixture bundle")
		}
		seen[bundle.Id] = true
		selected := map[string]bool{}
		for _, service := range bundle.ServiceIds {
			if !allowed[service] || selected[service] {
				return nil, nil, errors.New("invalid fixture bundle service")
			}
			selected[service] = true
		}
	}
	selections := make([][]string, count)
	counts := map[string]int{}
	for i := range selections {
		bundle := catalog.Bundles[i%len(catalog.Bundles)]
		selections[i] = bundle.ServiceIds
		counts[bundle.Id]++
	}
	return selections, counts, nil
}
