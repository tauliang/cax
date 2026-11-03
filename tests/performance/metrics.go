package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Process struct {
	PID        int     `json:"pid"`
	CPUPercent float64 `json:"ps_cpu_percent"`
	RSSKiB     int64   `json:"rss_kib"`
	CPUSeconds float64 `json:"cpu_seconds"`
}
type Resources struct {
	Label     string    `json:"label"`
	At        time.Time `json:"at"`
	Processes []Process `json:"processes"`
	Error     string    `json:"error,omitempty"`
}
type IdleProcess struct {
	PID               int     `json:"pid"`
	AverageCPUPercent float64 `json:"average_cpu_percent"`
	RSSKiB            int64   `json:"rss_kib"`
}

func parsePIDs(raw string) ([]int, error) {
	result := []int{}
	seen := map[int]bool{}
	for _, field := range strings.FieldsFunc(raw, func(ch rune) bool { return ch == ',' || ch == '\n' || ch == '\r' || ch == ' ' || ch == '\t' }) {
		pid, err := strconv.Atoi(field)
		if err != nil || pid < 1 || seen[pid] {
			return nil, errors.New("invalid process IDs")
		}
		seen[pid] = true
		result = append(result, pid)
	}
	return result, nil
}
func cpuTime(raw string) (float64, error) {
	days := 0.0
	if before, after, ok := strings.Cut(raw, "-"); ok {
		value, err := strconv.Atoi(before)
		if err != nil || value < 0 {
			return 0, errors.New("invalid CPU time")
		}
		days = float64(value) * 86400
		raw = after
	}
	parts := strings.Split(raw, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, errors.New("invalid CPU time")
	}
	total := 0.0
	for _, part := range parts {
		value, err := strconv.ParseFloat(part, 64)
		if err != nil || value < 0 {
			return 0, errors.New("invalid CPU time")
		}
		total = total*60 + value
	}
	return days + total, nil
}
func parsePS(raw string) ([]Process, error) {
	result := []Process{}
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 4 {
			return nil, errors.New("invalid process metrics")
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			return nil, err
		}
		cpu, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return nil, err
		}
		rss, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			return nil, err
		}
		seconds, err := cpuTime(fields[3])
		if err != nil {
			return nil, err
		}
		result = append(result, Process{PID: pid, CPUPercent: cpu, RSSKiB: rss, CPUSeconds: seconds})
	}
	return result, nil
}
func resources(ctx context.Context, pids []int, label string) Resources {
	result := Resources{Label: label, At: time.Now().UTC(), Processes: []Process{}}
	if len(pids) == 0 {
		return result
	}
	values := make([]string, len(pids))
	for i, pid := range pids {
		values[i] = strconv.Itoa(pid)
	}
	command := exec.CommandContext(ctx, "ps", "-p", strings.Join(values, ","), "-o", "pid=", "-o", "pcpu=", "-o", "rss=", "-o", "time=")
	command.Env = append(os.Environ(), "LC_ALL=C")
	output, err := command.Output()
	if err != nil {
		result.Error = "process metrics unavailable"
		return result
	}
	result.Processes, err = parsePS(string(output))
	if err != nil || len(result.Processes) != len(pids) {
		result.Error = "one or more process metrics unavailable"
	}
	return result
}
func idleBaseline(before, after Resources) []IdleProcess {
	result := []IdleProcess{}
	elapsed := after.At.Sub(before.At).Seconds()
	if elapsed <= 0 {
		return result
	}
	old := map[int]Process{}
	for _, process := range before.Processes {
		old[process.PID] = process
	}
	for _, process := range after.Processes {
		if prior, ok := old[process.PID]; ok && process.CPUSeconds >= prior.CPUSeconds {
			result = append(result, IdleProcess{PID: process.PID, AverageCPUPercent: (process.CPUSeconds - prior.CPUSeconds) / elapsed * 100, RSSKiB: process.RSSKiB})
		}
	}
	return result
}

// Metric snapshots are aggregate-only and scoped to the configured public services.
type PerformanceValues struct {
	CacheHits          uint64 `json:"cache_hits"`
	CacheMisses        uint64 `json:"cache_misses"`
	FetchExecutions    uint64 `json:"fetch_executions"`
	AgencyHTTPAttempts uint64 `json:"agency_http_attempts"`
}
type PerformanceSnapshot struct {
	At       time.Time                    `json:"at"`
	Services map[string]PerformanceValues `json:"services"`
}
type PerformanceWindow struct {
	Name   string              `json:"name"`
	Before PerformanceSnapshot `json:"before"`
	After  PerformanceSnapshot `json:"after"`
}

func readPerformanceMetrics(ctx context.Context, client *http.Client, origin string, allowed map[string]bool) (PerformanceSnapshot, error) {
	result := PerformanceSnapshot{}
	req, err := http.NewRequestWithContext(ctx, "GET", origin+"/internal/v1/performance-metrics", nil)
	if err != nil {
		return result, errors.New("invalid performance metrics origin")
	}
	response, err := client.Do(req)
	if err != nil {
		return result, errors.New("performance metrics unavailable")
	}
	type wireValues struct {
		CacheHits          *uint64 `json:"cache_hits"`
		CacheMisses        *uint64 `json:"cache_misses"`
		FetchExecutions    *uint64 `json:"fetch_executions"`
		AgencyHTTPAttempts *uint64 `json:"agency_http_attempts"`
	}
	var data struct {
		Services map[string]wireValues `json:"services"`
	}
	if decodeResponse(response, &data) != nil || len(data.Services) != len(allowed) || len(data.Services) < 1 || len(data.Services) > 4 {
		return result, errors.New("invalid performance metrics response")
	}
	result.Services = make(map[string]PerformanceValues, len(data.Services))
	for id, value := range data.Services {
		if !allowed[id] {
			return result, errors.New("unexpected performance metric service")
		}
		if value.CacheHits == nil || value.CacheMisses == nil || value.FetchExecutions == nil || value.AgencyHTTPAttempts == nil {
			return result, errors.New("missing performance metric counter")
		}
		result.Services[id] = PerformanceValues{*value.CacheHits, *value.CacheMisses, *value.FetchExecutions, *value.AgencyHTTPAttempts}
	}
	result.At = time.Now().UTC()
	return result, nil
}

func validatePerformanceWindow(window PerformanceWindow) error {
	if window.Name == "" || window.Before.At.IsZero() || window.After.At.Before(window.Before.At) || len(window.Before.Services) < 1 || len(window.Before.Services) > 4 || len(window.Before.Services) != len(window.After.Services) {
		return errors.New("invalid performance counter window")
	}
	for id, before := range window.Before.Services {
		after, ok := window.After.Services[id]
		if !ok || after.CacheHits < before.CacheHits || after.CacheMisses < before.CacheMisses || after.FetchExecutions < before.FetchExecutions || after.AgencyHTTPAttempts < before.AgencyHTTPAttempts {
			return errors.New("performance counters reset or changed")
		}
	}
	return nil
}
