// performance exercises the local synthetic HTTP stack. It never authenticates
// against real ID.me and records no URLs containing codes, cookies, or identity.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	caxtransport "github.com/tauliang/cax/internal/transport"
)

type Setup struct {
	Requested         int            `json:"requested"`
	Authenticated     int            `json:"authenticated"`
	Failures          int            `json:"failures"`
	FailureStages     map[string]int `json:"failure_stages"`
	LoginSeconds      float64        `json:"login_seconds"`
	WarmupSeconds     float64        `json:"warmup_seconds"`
	WarmupFailures    int            `json:"warmup_failures"`
	WarmupUnavailable int            `json:"warmup_unavailable"`
}
type Report struct {
	Version                     string              `json:"version"`
	LocalFixtureOnly            bool                `json:"local_fixture_only"`
	StartedAt                   time.Time           `json:"started_at"`
	CompletedAt                 time.Time           `json:"completed_at"`
	BaseOrigin                  string              `json:"base_origin"`
	RequestedRPS                int                 `json:"requested_rps"`
	RequestedSeconds            float64             `json:"requested_seconds"`
	IdleSeconds                 float64             `json:"idle_seconds"`
	Idle                        []IdleProcess       `json:"idle_process_baseline"`
	Setup                       Setup               `json:"setup"`
	Phases                      []Phase             `json:"phases"`
	Resources                   []Resources         `json:"resources"`
	CleanupFailures             int                 `json:"cleanup_failures"`
	Error                       string              `json:"error,omitempty"`
	BundleSessions              map[string]int      `json:"bundle_sessions,omitempty"`
	Metrics                     []PerformanceWindow `json:"performance_metrics,omitempty"`
	UnmeasuredMetricsExperiment bool                `json:"unmeasured_metrics_experiment"`
}

func newTransport(caFile string) (*http.Transport, error) {
	var roots *x509.CertPool
	if caFile != "" {
		data, err := os.ReadFile(caFile)
		if err != nil || len(data) > 1<<20 {
			return nil, errors.New("local CA file unavailable")
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(data) {
			return nil, errors.New("invalid local CA certificate")
		}
	}
	dialer := &net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || !loopback(host) {
			return nil, errors.New("nonlocal fixture connection rejected")
		}
		if strings.HasSuffix(host, ".localhost") || host == "localhost" {
			address = net.JoinHostPort("127.0.0.1", port)
		}
		return dialer.DialContext(ctx, network, address)
	}, MaxIdleConns: 256, MaxIdleConnsPerHost: 128, MaxConnsPerHost: 128, IdleConnTimeout: 30 * time.Second, ForceAttemptHTTP2: true}, nil
}
func browserClient(transport http.RoundTripper) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Transport: transport, Jar: jar, Timeout: 5 * time.Second, CheckRedirect: localRedirect}
}

func setupBrowsers(ctx context.Context, transport http.RoundTripper, base string, services []string, count int) ([]browserSession, Setup) {
	selections := make([][]string, count)
	for i := range selections {
		selections[i] = services
	}
	return setupBrowsersSelected(ctx, transport, base, selections)
}
func setupBrowsersSelected(ctx context.Context, transport http.RoundTripper, base string, selections [][]string) ([]browserSession, Setup) {
	count := len(selections)
	started := time.Now()
	result := Setup{Requested: count, FailureStages: map[string]int{}}
	jobs := make(chan int, count)
	browsers := make([]browserSession, count)
	var mu sync.Mutex
	var pending sync.WaitGroup
	workers := 8
	if count < workers {
		workers = count
	}
	for range workers {
		pending.Add(1)
		go func() {
			defer pending.Done()
			for index := range jobs {
				browser, err := authenticate(ctx, browserClient(transport), base, selections[index])
				mu.Lock()
				if err != nil {
					result.Failures++
					stage := err.Error()
					if !strings.HasPrefix(stage, "fixture_") && stage != "login_transport" && stage != "session_validation" && stage != "consent" {
						stage = "other"
					}
					result.FailureStages[stage]++
				} else {
					browsers[index] = browser
					result.Authenticated++
				}
				mu.Unlock()
			}
		}()
	}
	for index := range count {
		// The fixture bounds client assertion replays to 128 per minute.
		// Pace larger setups below that bound without relaxing security limits.
		if count > 100 && index > 0 {
			timer := time.NewTimer(550 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				close(jobs)
				pending.Wait()
				result.Failures += count - index
				result.LoginSeconds = time.Since(started).Seconds()
				return browsers, result
			case <-timer.C:
			}
		}
		jobs <- index
	}
	close(jobs)
	pending.Wait()
	result.LoginSeconds = time.Since(started).Seconds()
	return browsers, result
}
func warmup(ctx context.Context, browsers []browserSession, base string, expected int) (int, int) {
	jobs := make(chan browserSession, len(browsers))
	for _, browser := range browsers {
		jobs <- browser
	}
	close(jobs)
	var mu sync.Mutex
	failures, unavailable := 0, 0
	var pending sync.WaitGroup
	for range 8 {
		pending.Add(1)
		go func() {
			defer pending.Done()
			for browser := range jobs {
				sample := dashboard(ctx, browser, base, false, len(browser.services))
				mu.Lock()
				if !sample.Success {
					failures++
				}
				if sample.Unavailable {
					unavailable++
				}
				mu.Unlock()
			}
		}()
	}
	pending.Wait()
	return failures, unavailable
}
func cleanup(ctx context.Context, browsers []browserSession, base string) int {
	failures := 0
	for _, browser := range browsers {
		if browser.client != nil && jsonCall(ctx, browser.client, "POST", base+"/api/logout", nil, browser.csrf, nil) != nil {
			failures++
		}
	}
	return failures
}
func writeReport(out io.Writer, path string, report Report) error {
	if path != "" {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return errors.New("performance output already exists or is unavailable")
		}
		defer file.Close()
		out = file
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if encoder.Encode(report) != nil {
		return errors.New("performance report could not be written")
	}
	return nil
}

// validateReport rejects incomplete or unavailable load without hiding its raw report.
func validateReport(report Report) error {
	if report.Setup.Requested < 1 || report.Setup.Authenticated != report.Setup.Requested || report.Setup.Failures != 0 || report.Setup.WarmupFailures != 0 || report.Setup.WarmupUnavailable != 0 || report.CleanupFailures != 0 {
		return errors.New("session setup, warmup or cleanup incomplete")
	}
	if len(report.Phases) != 2 {
		return errors.New("required workload phases incomplete")
	}
	for i, phase := range report.Phases {
		name := "warmed_cache"
		if i == 1 {
			name = "uncached"
		}
		expected := int(math.Round(phase.PlannedSeconds * float64(report.RequestedRPS)))
		if phase.Name != name || expected < 1 || phase.StartedAt.IsZero() || phase.EndedAt.IsZero() || phase.ElapsedSeconds < phase.PlannedSeconds || phase.DrainedAt.Before(phase.EndedAt) || phase.Scheduled != expected || phase.Completed != expected || phase.Successes != expected || phase.Failures != 0 || phase.Dropped != 0 || phase.Unavailable != 0 {
			return errors.New("required workload phase incomplete or unavailable")
		}
	}
	if report.Phases[0].P95MS > 300 {
		return errors.New("warm status p95 exceeds 300 ms")
	}
	return nil
}

func run(ctx context.Context, args []string, out, progress io.Writer) error {
	flags := flag.NewFlagSet("local-performance", flag.ContinueOnError)
	flags.SetOutput(progress)
	base := flags.String("base-url", "http://cax.localhost:8080", "local synthetic CAX origin")
	duration := flags.Duration("duration", 10*time.Minute, "warm-cache load duration")
	uncachedDuration := flags.Duration("uncached-duration", time.Minute, "additional uncached phase duration")
	sessions := flags.Int("sessions", 200, "authenticated synthetic browser sessions")
	rps := flags.Int("rps", 20, "target dashboard requests per second in each phase")
	idle := flags.Duration("idle", 10*time.Second, "idle process baseline before login setup")
	pidText := flags.String("pids", "", "comma-separated service PIDs to sample with ps")
	pidFile := flags.String("pid-file", "", "local process-ID CSV file, such as var/processes.txt")
	setupOnly := flags.Bool("setup-only", false, "authenticate and warm sessions, then exit without load")
	output := flags.String("output", "", "new private JSON report file; default stdout")
	ca := flags.String("ca-file", "", "optional CA certificate for local HTTPS")
	metricsOrigin := flags.String("metrics-origin", "", "local fixture CAX internal HTTPS origin")
	metricsKeys := flags.String("metrics-keys-dir", "", "owned local fixture keys directory for operator mTLS")
	allowUnmeasured := flags.Bool("allow-unmeasured-metrics", false, "explicit incomplete experiment without required counter measurements")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !localOrigin(*base) || *duration <= 0 || *duration > 45*time.Minute || *uncachedDuration <= 0 || *uncachedDuration > 45*time.Minute || *sessions < 1 || *sessions > 1000 || *rps < 1 || *rps > 1000 || *idle < 0 || *idle > time.Minute {
		return errors.New("invalid local performance parameters")
	}
	*base = strings.TrimRight(*base, "/")
	if (*metricsOrigin == "") != (*metricsKeys == "") || (*metricsOrigin != "" && (!localOrigin(*metricsOrigin) || !strings.HasPrefix(*metricsOrigin, "https://"))) {
		return errors.New("invalid local fixture metrics configuration")
	}
	if !*setupOnly && *metricsOrigin == "" && !*allowUnmeasured {
		return errors.New("measured workload requires fixture metrics")
	}
	var metricsClient *http.Client
	if *metricsOrigin != "" {
		identity, err := caxtransport.LoadIdentity(*metricsKeys, "operator")
		if err != nil {
			return errors.New("fixture operator identity unavailable")
		}
		metricsClient = identity.Client("cax")
		*metricsOrigin = strings.TrimRight(*metricsOrigin, "/")
	}
	if *pidFile != "" {
		data, err := os.ReadFile(*pidFile)
		if err != nil || len(data) > 8192 {
			return errors.New("process-ID file unavailable")
		}
		if *pidText != "" {
			*pidText += ","
		}
		*pidText += string(data)
	}
	pids, err := parsePIDs(*pidText)
	if err != nil {
		return err
	}
	transport, err := newTransport(*ca)
	if err != nil {
		return err
	}
	defer transport.CloseIdleConnections()
	var catalog contracts.Catalog
	if jsonCall(ctx, browserClient(transport), "GET", *base+"/api/catalog", nil, "", &catalog) != nil || (len(catalog.Services) < 2 || len(catalog.Services) > 4) {
		return errors.New("local simulated fixture catalog unavailable")
	}
	services := []string{}
	seen := map[string]bool{}
	for _, service := range catalog.Services {
		if !service.Simulation || service.Id == "" || seen[service.Id] {
			return errors.New("workload requires unique simulated services")
		}
		services = append(services, service.Id)
		seen[service.Id] = true
	}
	report := Report{UnmeasuredMetricsExperiment: !*setupOnly && metricsClient == nil, Version: "1.0.0", LocalFixtureOnly: true, StartedAt: time.Now().UTC(), BaseOrigin: *base, RequestedRPS: *rps, RequestedSeconds: duration.Seconds(), IdleSeconds: idle.Seconds(), Phases: []Phase{}, Resources: []Resources{}}
	fmt.Fprintln(progress, "Local synthetic fixture workload; no real ID.me authentication. Measuring idle baseline.")
	before := resources(ctx, pids, "idle_start")
	timer := time.NewTimer(*idle)
	select {
	case <-ctx.Done():
		timer.Stop()
		return ctx.Err()
	case <-timer.C:
	}
	after := resources(ctx, pids, "idle_end")
	report.Resources = append(report.Resources, before, after)
	report.Idle = idleBaseline(before, after)
	fmt.Fprintf(progress, "Authenticating %d synthetic sessions and explicitly consenting to bundle-selected simulated services.\n", *sessions)
	selections, bundleCounts, err := bundleSelections(catalog, *sessions)
	if err != nil {
		return err
	}
	report.BundleSessions = bundleCounts
	browsers, setup := setupBrowsersSelected(ctx, transport, *base, selections)
	report.Setup = setup
	if setup.Failures > 0 {
		report.Error = "required synthetic sessions could not be authenticated"
		report.CompletedAt = time.Now().UTC()
		report.CleanupFailures = cleanup(ctx, browsers, *base)
		if err := writeReport(out, *output, report); err != nil {
			return err
		}
		return errors.New(report.Error)
	}
	warmed := time.Now()
	report.Setup.WarmupFailures, report.Setup.WarmupUnavailable = warmup(ctx, browsers, *base, len(services))
	report.Setup.WarmupSeconds = time.Since(warmed).Seconds()
	report.Resources = append(report.Resources, resources(ctx, pids, "setup_end"))
	if *setupOnly {
		report.CompletedAt = time.Now().UTC()
		report.CleanupFailures = cleanup(ctx, browsers, *base)
		if err := writeReport(out, *output, report); err != nil {
			return err
		}
		if report.Setup.WarmupFailures != 0 || report.Setup.WarmupUnavailable != 0 || report.CleanupFailures != 0 {
			return errors.New("setup-only warmup or cleanup failed")
		}
		return nil
	}
	abort := func(cause error) error {
		report.Error = cause.Error()
		report.CompletedAt = time.Now().UTC()
		report.CleanupFailures = cleanup(ctx, browsers, *base)
		if err := writeReport(out, *output, report); err != nil {
			return err
		}
		return cause
	}
	runMeasuredPhase := func(name string, uncached bool, phaseDuration time.Duration) error {
		var window PerformanceWindow
		window.Name = name
		if metricsClient != nil {
			var err error
			window.Before, err = readPerformanceMetrics(ctx, metricsClient, *metricsOrigin, seen)
			if err != nil {
				return err
			}
		}
		report.Phases = append(report.Phases, runPhase(ctx, browsers, *base, name, uncached, *rps, phaseDuration, 0))
		report.Resources = append(report.Resources, resources(ctx, pids, name+"_end"))
		if metricsClient != nil {
			var err error
			window.After, err = readPerformanceMetrics(ctx, metricsClient, *metricsOrigin, seen)
			if err != nil {
				return err
			}
			if err := validatePerformanceWindow(window); err != nil {
				return err
			}
			report.Metrics = append(report.Metrics, window)
		}
		return nil
	}
	fmt.Fprintf(progress, "Authenticated %d sessions. Login setup %.2fs; cache warmup %.2fs. Starting warm-cache phase.\n", setup.Authenticated, setup.LoginSeconds, report.Setup.WarmupSeconds)
	if err := runMeasuredPhase("warmed_cache", false, *duration); err != nil {
		return abort(err)
	}
	fmt.Fprintln(progress, "Starting uncached phase with explicit no-cache directives.")
	if err := runMeasuredPhase("uncached", true, *uncachedDuration); err != nil {
		return abort(err)
	}
	report.CompletedAt = time.Now().UTC()
	report.CleanupFailures = cleanup(ctx, browsers, *base)
	validation := validateReport(report)
	if validation != nil {
		report.Error = validation.Error()
	}
	if err := writeReport(out, *output, report); err != nil {
		return err
	}
	if validation != nil {
		return validation
	}
	if report.UnmeasuredMetricsExperiment {
		fmt.Fprintln(progress, "Experiment finished; required metrics were not measured and release assessment remains incomplete.")
	} else {
		fmt.Fprintln(progress, "Workload complete. Raw timing/count/process results contain no cookies or authentication codes.")
	}
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "Local workload failed:", err)
		os.Exit(1)
	}
}
