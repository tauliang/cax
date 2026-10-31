package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	LatencyMS   float64        `json:"latency_ms"`
	StatusCode  int            `json:"http_status"`
	Success     bool           `json:"success"`
	Unavailable bool           `json:"unavailable"`
	Error       string         `json:"error,omitempty"`
	States      map[string]int `json:"states,omitempty"`
	Effects     map[string]int `json:"effects,omitempty"`
}
type Phase struct {
	Name           string   `json:"name"`
	PlannedSeconds float64  `json:"planned_seconds"`
	ElapsedSeconds float64  `json:"elapsed_seconds"`
	Scheduled      int      `json:"scheduled"`
	Completed      int      `json:"completed"`
	Dropped        int      `json:"dropped"`
	Successes      int      `json:"successes"`
	Failures       int      `json:"failures"`
	Unavailable    int      `json:"unavailable_responses"`
	ActualRPS      float64  `json:"actual_rps"`
	P50MS          float64  `json:"p50_ms"`
	P95MS          float64  `json:"p95_ms"`
	P99MS          float64  `json:"p99_ms"`
	Samples        []Sample `json:"samples"`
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
		return browserSession{}, errors.New("synthetic login could not start")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 65536))
	_ = response.Body.Close()
	if response.StatusCode != 200 || response.Request == nil || response.Request.URL.Path != "/authorize" {
		return browserSession{}, errors.New("local fixture selection was not reached")
	}
	selection := *response.Request.URL
	query := selection.Query()
	query.Set("person_id", "person-a")
	selection.RawQuery = query.Encode()
	r, _ = http.NewRequestWithContext(ctx, "GET", selection.String(), nil)
	response, err = client.Do(r)
	if err != nil {
		return browserSession{}, errors.New("synthetic login could not complete")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 65536))
	_ = response.Body.Close()
	if response.StatusCode != 200 {
		return browserSession{}, errors.New("synthetic login was rejected")
	}
	var session contracts.Session
	if jsonCall(ctx, client, "GET", base+"/api/session", nil, "", &session) != nil || !session.Authenticated || len(session.CsrfToken) < 32 || !time.Now().Before(session.ExpiresAt) {
		return browserSession{}, errors.New("synthetic session was not authenticated")
	}
	var consent contracts.Consent
	if jsonCall(ctx, client, "POST", base+"/api/consents", contracts.ConsentInput{ServiceIds: services, Purpose: "status"}, session.CsrfToken, &consent) != nil {
		return browserSession{}, errors.New("explicit synthetic service consent failed")
	}
	selected := make(map[string]bool, len(services))
	for _, service := range services {
		selected[service] = true
	}
	return browserSession{client: client, csrf: session.CsrfToken, services: selected}, nil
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
				sample := dashboard(ctx, browsers[index%len(browsers)], base, uncached, expected)
				mu.Lock()
				result.Samples = append(result.Samples, sample)
				mu.Unlock()
			}
		}()
	}
	ticker := time.NewTicker(time.Second / time.Duration(rps))
	timer := time.NewTimer(duration)
	running := true
	for running {
		select {
		case <-ctx.Done():
			running = false
		case <-timer.C:
			running = false
		case <-ticker.C:
			result.Scheduled++
			select {
			case jobs <- result.Scheduled - 1:
			default:
				result.Dropped++
			}
		}
	}
	ticker.Stop()
	timer.Stop()
	close(jobs)
	pending.Wait()
	result.ElapsedSeconds = time.Since(started).Seconds()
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
