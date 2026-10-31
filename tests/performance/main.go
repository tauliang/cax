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
)

type Setup struct {
	Requested      int     `json:"requested"`
	Authenticated  int     `json:"authenticated"`
	Failures       int     `json:"failures"`
	LoginSeconds   float64 `json:"login_seconds"`
	WarmupSeconds  float64 `json:"warmup_seconds"`
	WarmupFailures int     `json:"warmup_failures"`
}
type Report struct {
	Version          string        `json:"version"`
	LocalFixtureOnly bool          `json:"local_fixture_only"`
	StartedAt        time.Time     `json:"started_at"`
	CompletedAt      time.Time     `json:"completed_at"`
	BaseOrigin       string        `json:"base_origin"`
	RequestedRPS     int           `json:"requested_rps"`
	RequestedSeconds float64       `json:"requested_seconds"`
	IdleSeconds      float64       `json:"idle_seconds"`
	Idle             []IdleProcess `json:"idle_process_baseline"`
	Setup            Setup         `json:"setup"`
	Phases           []Phase       `json:"phases"`
	Resources        []Resources   `json:"resources"`
	CleanupFailures  int           `json:"cleanup_failures"`
	Error            string        `json:"error,omitempty"`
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
	started := time.Now()
	result := Setup{Requested: count}
	jobs := make(chan int, count)
	for index := range count {
		jobs <- index
	}
	close(jobs)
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
				browser, err := authenticate(ctx, browserClient(transport), base, services)
				mu.Lock()
				if err != nil {
					result.Failures++
				} else {
					browsers[index] = browser
					result.Authenticated++
				}
				mu.Unlock()
			}
		}()
	}
	pending.Wait()
	result.LoginSeconds = time.Since(started).Seconds()
	return browsers, result
}
func warmup(ctx context.Context, browsers []browserSession, base string, expected int) int {
	jobs := make(chan browserSession, len(browsers))
	for _, browser := range browsers {
		jobs <- browser
	}
	close(jobs)
	var mu sync.Mutex
	failures := 0
	var pending sync.WaitGroup
	for range 8 {
		pending.Add(1)
		go func() {
			defer pending.Done()
			for browser := range jobs {
				sample := dashboard(ctx, browser, base, false, expected)
				if !sample.Success {
					mu.Lock()
					failures++
					mu.Unlock()
				}
			}
		}()
	}
	pending.Wait()
	return failures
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

func run(ctx context.Context, args []string, out, progress io.Writer) error {
	flags := flag.NewFlagSet("local-performance", flag.ContinueOnError)
	flags.SetOutput(progress)
	base := flags.String("base-url", "http://cax.localhost:8080", "local synthetic CAX origin")
	duration := flags.Duration("duration", 10*time.Minute, "total status load duration, split equally between warm-cache and uncached phases")
	sessions := flags.Int("sessions", 200, "authenticated synthetic browser sessions")
	rps := flags.Int("rps", 20, "target dashboard requests per second in each phase")
	idle := flags.Duration("idle", 10*time.Second, "idle process baseline before login setup")
	pidText := flags.String("pids", "", "comma-separated service PIDs to sample with ps")
	pidFile := flags.String("pid-file", "", "local process-ID CSV file, such as var/processes.txt")
	output := flags.String("output", "", "new private JSON report file; default stdout")
	ca := flags.String("ca-file", "", "optional CA certificate for local HTTPS")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !localOrigin(*base) || *duration <= 0 || *duration > 45*time.Minute || *sessions < 1 || *sessions > 1000 || *rps < 1 || *rps > 1000 || *idle < 0 || *idle > time.Minute {
		return errors.New("invalid local performance parameters")
	}
	*base = strings.TrimRight(*base, "/")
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
		return errors.New("two-service local fixture catalog unavailable")
	}
	services := []string{}
	seen := map[string]bool{}
	for _, service := range catalog.Services {
		if !service.Simulation || service.Id == "" || seen[service.Id] {
			return errors.New("workload requires two unique simulated services")
		}
		services = append(services, service.Id)
		seen[service.Id] = true
	}
	report := Report{Version: "1.0.0", LocalFixtureOnly: true, StartedAt: time.Now().UTC(), BaseOrigin: *base, RequestedRPS: *rps, RequestedSeconds: duration.Seconds(), IdleSeconds: idle.Seconds(), Phases: []Phase{}, Resources: []Resources{}}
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
	fmt.Fprintf(progress, "Authenticating %d synthetic sessions and explicitly consenting to two services.\n", *sessions)
	browsers, setup := setupBrowsers(ctx, transport, *base, services, *sessions)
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
	report.Setup.WarmupFailures = warmup(ctx, browsers, *base, len(services))
	report.Setup.WarmupSeconds = time.Since(warmed).Seconds()
	report.Resources = append(report.Resources, resources(ctx, pids, "setup_end"))
	fmt.Fprintf(progress, "Authenticated %d sessions. Login setup %.2fs; cache warmup %.2fs. Starting warm-cache phase.\n", setup.Authenticated, setup.LoginSeconds, report.Setup.WarmupSeconds)
	half := *duration / 2
	report.Phases = append(report.Phases, runPhase(ctx, browsers, *base, "warmed_cache", false, *rps, half, len(services)))
	report.Resources = append(report.Resources, resources(ctx, pids, "warmed_cache_end"))
	fmt.Fprintln(progress, "Starting uncached phase with explicit no-cache directives.")
	report.Phases = append(report.Phases, runPhase(ctx, browsers, *base, "uncached", true, *rps, *duration-half, len(services)))
	report.Resources = append(report.Resources, resources(ctx, pids, "uncached_end"))
	report.CompletedAt = time.Now().UTC()
	report.CleanupFailures = cleanup(ctx, browsers, *base)
	if err := writeReport(out, *output, report); err != nil {
		return err
	}
	fmt.Fprintln(progress, "Workload complete. Raw timing/count/process results contain no cookies or authentication codes.")
	if ctx.Err() != nil {
		return ctx.Err()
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
