package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRunUsesRealHTTPAndEmitsOnlySafeMeasurements(t *testing.T) {
	f := &localFixture{}
	server := httptest.NewServer(f)
	defer server.Close()
	origin, _ := url.Parse(server.URL)
	port := origin.Port()
	f.base = "http://cax.localhost:" + port
	f.gateway = "http://gateway.localhost:" + port
	f.provider = "http://idp.localhost:" + port
	var output, progress bytes.Buffer
	err := run(context.Background(), []string{"-base-url", f.base, "-duration", "200ms", "-uncached-duration", "200ms", "-allow-unmeasured-metrics", "-sessions", "3", "-rps", "50", "-idle", "0s"}, &output, &progress)
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if !report.UnmeasuredMetricsExperiment || !report.LocalFixtureOnly || report.Setup.Authenticated != 3 || len(report.Phases) != 2 || report.Phases[0].Name != "warmed_cache" || report.Phases[1].Name != "uncached" || report.Phases[0].Completed == 0 || report.Phases[1].Completed == 0 || f.consents.Load() != 3 || f.uncached.Load() == 0 {
		t.Fatal("workload did not run the requested synthetic protocol and separate phases")
	}
	for _, private := range []string{"private-flow", "private-session", "private-code", "private-state", "private-consent", strings.Repeat("x", 52), "person-a"} {
		if strings.Contains(output.String()+progress.String(), private) {
			t.Fatal("authentication data entered performance output")
		}
	}
	path := filepath.Join(t.TempDir(), "results.json")
	if err := writeReport(&output, path, report); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("raw results are not private")
	}
	if err := writeReport(&output, path, report); err == nil {
		t.Fatal("existing measurements overwritten")
	}
}

func TestInvalidCLIParametersCannotRouteOutsideLocalFixtures(t *testing.T) {
	for _, args := range [][]string{{"-base-url", "https://real-idme.example"}, {"-metrics-origin", "https://real.example", "-metrics-keys-dir", "/tmp"}, {"-metrics-origin", "http://localhost:8080", "-metrics-keys-dir", "/tmp"}, {"-metrics-origin", "https://localhost:9443"}, {"-sessions", "0"}, {"-sessions", "1001"}, {"-rps", "0"}, {"-rps", "1001"}, {"-duration", "0s"}, {"-duration", "46m"}, {"-idle", "-1s"}, {"-idle", "61s"}, {"unexpected"}, {"-pid-file", filepath.Join(t.TempDir(), "missing")}, {"-pids", "1;anything"}, {"-ca-file", filepath.Join(t.TempDir(), "missing")}, {"-unknown"}} {
		var output bytes.Buffer
		if err := run(context.Background(), args, &output, &output); err == nil {
			t.Fatal("unsafe workload parameters admitted")
		}
	}
	var output bytes.Buffer
	if err := run(context.Background(), []string{"-h"}, &output, &output); !errors.Is(err, flag.ErrHelp) {
		t.Fatal("help did not remain nonexecuting")
	}
	ca := filepath.Join(t.TempDir(), "invalid.pem")
	if err := os.WriteFile(ca, []byte("not a certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newTransport(ca); err == nil {
		t.Fatal("invalid CA file disabled certificate validation")
	}
}

func TestPIDCPUTimeAndProcessOutputParsers(t *testing.T) {
	pids, err := parsePIDs("12,34\n56 ")
	if err != nil || len(pids) != 3 || pids[2] != 56 {
		t.Fatal("PID CSV parsing failed")
	}
	for _, raw := range []string{"0", "-1", "12,12", "12,x", "12;echo"} {
		if _, err := parsePIDs(raw); err == nil {
			t.Fatal("invalid process identifier admitted")
		}
	}
	for _, tt := range []struct {
		raw  string
		want float64
	}{{"0:01.25", 1.25}, {"01:02:03", 3723}, {"2-01:02:03", 176523}, {"120:00.00", 7200}} {
		got, err := cpuTime(tt.raw)
		if err != nil || got != tt.want {
			t.Fatalf("%s: %f %v", tt.raw, got, err)
		}
	}
	for _, raw := range []string{"bad", "-1:01", "x-01:01", "01:bad", "1:2:3:4"} {
		if _, err := cpuTime(raw); err == nil {
			t.Fatal("malformed CPU time admitted")
		}
	}
	processes, err := parsePS("12 1.2 1024 0:01.25\n34 2.0 2048 01:02:03\n")
	if err != nil || len(processes) != 2 || processes[1].CPUSeconds != 3723 {
		t.Fatal("CPU/RSS output parsing failed")
	}
	for _, raw := range []string{"12 1.2 1024", "x 1 2 0:01", "12 x 2 0:01", "12 1 x 0:01", "12 1 2 bad"} {
		if _, err := parsePS(raw); err == nil {
			t.Fatal("malformed process metrics admitted")
		}
	}
	start := Resources{At: time.Unix(0, 0), Processes: []Process{{PID: 12, CPUSeconds: 1}}}
	end := Resources{At: time.Unix(10, 0), Processes: []Process{{PID: 12, CPUSeconds: 1.5, RSSKiB: 2048}}}
	baseline := idleBaseline(start, end)
	if len(baseline) != 1 || baseline[0].AverageCPUPercent != 5 || baseline[0].RSSKiB != 2048 {
		t.Fatal("idle CPU interval derived incorrectly")
	}
	if len(idleBaseline(end, start)) != 0 {
		t.Fatal("negative measurement interval admitted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sample := resources(ctx, []int{os.Getpid()}, "cancelled"); sample.Error == "" {
		t.Fatal("cancelled ps invocation reported measurements")
	}
	if sample := resources(context.Background(), nil, "none"); sample.Error != "" || len(sample.Processes) != 0 {
		t.Fatal("optional process metrics are not optional")
	}
}

func TestMissingCatalogAndFailedAuthenticationProduceSafeErrors(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	var output bytes.Buffer
	if err := run(context.Background(), []string{"-base-url", server.URL, "-idle", "0s", "-sessions", "1", "-duration", "1ms"}, &output, &output); err == nil {
		t.Fatal("missing simulated catalog admitted")
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/catalog" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"services":[{"id":"retirement","simulation":true,"agency":"a","allowed_actions":[],"name":"a","description":"a","support_url":"http://localhost"},{"id":"health","simulation":true,"agency":"b","allowed_actions":[],"name":"b","description":"b","support_url":"http://localhost"}],"bundles":[{"id":"test","name":"Test","description":"Test","version":"1","service_ids":["retirement","health"]}]}`))
			return
		}
		http.Error(w, "private provider details", 500)
	})
	pidFile := filepath.Join(t.TempDir(), "pids")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := run(context.Background(), []string{"-base-url", server.URL, "-pid-file", pidFile, "-idle", "0s", "-allow-unmeasured-metrics", "-sessions", "2", "-duration", "1ms"}, &output, &bytes.Buffer{}); err == nil {
		t.Fatal("unauthenticated synthetic browsers entered load phase")
	}
	var report Report
	if json.Unmarshal(output.Bytes(), &report) != nil || report.Setup.Failures != 2 || report.Error == "" || strings.Contains(output.String(), "private provider") {
		t.Fatal("setup failure report missing or unsafe")
	}
}

func TestWorkloadValidityRejectsPartialUnavailableAndBudgetFailure(t *testing.T) {
	now := time.Now()
	valid := Report{RequestedRPS: 20, Setup: Setup{Requested: 200, Authenticated: 200}, Phases: []Phase{
		{Name: "warmed_cache", PlannedSeconds: 600, ElapsedSeconds: 600, StartedAt: now, EndedAt: now.Add(10 * time.Minute), DrainedAt: now.Add(10 * time.Minute), Scheduled: 12000, Completed: 12000, Successes: 12000, P95MS: 299},
		{Name: "uncached", PlannedSeconds: 60, ElapsedSeconds: 60, StartedAt: now, EndedAt: now.Add(time.Minute), DrainedAt: now.Add(time.Minute), Scheduled: 1200, Completed: 1200, Successes: 1200},
	}}
	if err := validateReport(valid); err != nil {
		t.Fatalf("valid run rejected: %v", err)
	}
	for _, mutate := range []func(*Report){
		func(r *Report) { r.Setup.Authenticated-- }, func(r *Report) { r.Setup.WarmupFailures++ }, func(r *Report) { r.Setup.WarmupUnavailable++ },
		func(r *Report) { r.Phases[0].Dropped++ }, func(r *Report) { r.Phases[0].Unavailable++ }, func(r *Report) { r.Phases[0].Failures++ },
		func(r *Report) { r.Phases[0].Completed-- }, func(r *Report) { r.Phases[0].P95MS = 301 }, func(r *Report) { r.CleanupFailures++ },
	} {
		broken := valid
		broken.Phases = append([]Phase(nil), valid.Phases...)
		mutate(&broken)
		if validateReport(broken) == nil {
			t.Fatal("invalid or failed budget accepted")
		}
	}
}

func TestValidationUsesMonotonicElapsedDespiteWallClockDrift(t *testing.T) {
	now := time.Now().UTC()
	report := Report{RequestedRPS: 20, Setup: Setup{Requested: 1, Authenticated: 1}, Phases: []Phase{
		{Name: "warmed_cache", PlannedSeconds: 1, ElapsedSeconds: 1.001, StartedAt: now, EndedAt: now.Add(996 * time.Millisecond), DrainedAt: now.Add(time.Second), Scheduled: 20, Completed: 20, Successes: 20, P95MS: 2},
		{Name: "uncached", PlannedSeconds: 1, ElapsedSeconds: 1.001, StartedAt: now, EndedAt: now.Add(996 * time.Millisecond), DrainedAt: now.Add(time.Second), Scheduled: 20, Completed: 20, Successes: 20},
	}}
	if err := validateReport(report); err != nil {
		t.Fatalf("monotonic duration rejected due to wall-clock drift: %v", err)
	}
}

func TestPerformanceWindowsRejectResetAndMismatchedServices(t *testing.T) {
	now := time.Now().UTC()
	before := PerformanceSnapshot{At: now, Services: map[string]PerformanceValues{"a": {CacheHits: 3, AgencyHTTPAttempts: 2}}}
	after := PerformanceSnapshot{At: now.Add(time.Second), Services: map[string]PerformanceValues{"a": {CacheHits: 4, AgencyHTTPAttempts: 3}}}
	if err := validatePerformanceWindow(PerformanceWindow{Name: "warm", Before: before, After: after}); err != nil {
		t.Fatal(err)
	}
	after.Services["a"] = PerformanceValues{CacheHits: 2, AgencyHTTPAttempts: 3}
	if validatePerformanceWindow(PerformanceWindow{Name: "warm", Before: before, After: after}) == nil {
		t.Fatal("counter reset accepted")
	}
	after.Services = map[string]PerformanceValues{"b": {CacheHits: 4}}
	if validatePerformanceWindow(PerformanceWindow{Name: "warm", Before: before, After: after}) == nil {
		t.Fatal("changed service set accepted")
	}
}

func TestMeasuredRunRequiresFixtureMetricsByDefault(t *testing.T) {
	var out bytes.Buffer
	err := run(context.Background(), []string{"-idle", "0s", "-duration", "1s"}, &out, &out)
	if err == nil || err.Error() != "measured workload requires fixture metrics" {
		t.Fatalf("unmeasured run was not rejected before setup: %v", err)
	}
}
