// Package runtimeapp owns process lifecycle and signed deployment loading.
package runtimeapp

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/tauliang/cax/internal/deployment"
	"github.com/tauliang/cax/internal/transport"
)

type Settings struct {
	Manifest deployment.Manifest
	KeysDir  string
}
type Listener struct {
	Addr    string
	Handler http.Handler
	TLS     *tls.Config
	Start   func(context.Context) error
}

func Load(getenv func(string) string) (Settings, error) {
	mode := getenv("CAX_MODE")
	if mode == "" {
		mode = "staging"
	}
	root, path, signer := getenv("CAX_KEYS_DIR"), getenv("CAX_CONFIG_FILE"), getenv("CAX_CONFIG_SIGNER")
	if root == "" || path == "" || signer == "" {
		return Settings{}, errors.New("runtime: signed configuration and key paths required")
	}
	m, err := deployment.Load(path, signer, mode, time.Now())
	if err != nil {
		return Settings{}, errors.New("runtime: invalid signed deployment")
	}
	if profile := getenv("CAX_SYNTHETIC_PROFILE"); profile != "" && (m.Mode != "local" || m.CSPID != "synthetic" || profile != m.SyntheticProfile) {
		return Settings{}, errors.New("runtime: synthetic controls forbidden for selected deployment")
	}
	return Settings{Manifest: m, KeysDir: root}, nil
}

// Address binds development services only to IPv4 loopback. Origins still use
// separate hostnames to isolate host-only browser cookies between processes.
func Address(origin, mode string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.Opaque != "" || (u.Path != "" && u.Path != "/") || (mode != "local" && mode != "staging") {
		return "", errors.New("runtime: invalid listener origin")
	}
	if u.Scheme != "https" && (mode != "local" || u.Scheme != "http") {
		return "", errors.New("runtime: TLS required")
	}
	host := u.Hostname()
	if mode == "local" {
		ip := net.ParseIP(host)
		if host != "localhost" && !strings.HasSuffix(host, ".localhost") && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("runtime: local listeners must use loopback")
		}
		host = "127.0.0.1"
	}
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port), nil
}

func Fresh(next http.Handler, expires time.Time, now func() time.Time) http.Handler {
	if now == nil {
		now = time.Now
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" && !now().Before(expires) {
			transport.Error(w, 503, "unavailable", "Configuration has expired.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func containerAddress(addr, mode, flag string) (string, error) {
	if flag == "" {
		return addr, nil
	}
	if flag != "true" || mode != "local" {
		return "", errors.New("runtime: container binding requires explicit local mode")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", errors.New("runtime: invalid local container listener")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", errors.New("runtime: container override requires a loopback origin")
	}
	return net.JoinHostPort("0.0.0.0", port), nil
}

// Run binds all listeners before serving any traffic, then drains all servers
// on cancellation or failure. HTTP parser and lifetime bounds apply to each.
func Run(ctx context.Context, listeners []Listener) error {
	if len(listeners) == 0 {
		return errors.New("runtime: no listeners")
	}
	sockets := make([]net.Listener, 0, len(listeners))
	servers := make([]*http.Server, 0, len(listeners))
	defer func() {
		for _, l := range sockets {
			_ = l.Close()
		}
	}()
	for _, item := range listeners {
		if item.Handler == nil {
			return errors.New("runtime: handler required")
		}
		addr, err := containerAddress(item.Addr, os.Getenv("CAX_MODE"), os.Getenv("CAX_LOCAL_CONTAINER"))
		if err != nil {
			return err
		}
		socket, err := net.Listen("tcp", addr)
		if err != nil {
			return errors.New("runtime: listener unavailable")
		}
		if item.TLS != nil {
			socket = tls.NewListener(socket, item.TLS.Clone())
		}
		sockets = append(sockets, socket)
		servers = append(servers, &http.Server{Handler: item.Handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10})
	}
	results := make(chan error, len(servers))
	startup, stopStartup := context.WithCancel(ctx)
	var hooks sync.WaitGroup
	defer func() { stopStartup(); hooks.Wait() }()
	for _, item := range listeners {
		if item.Start == nil {
			continue
		}
		hooks.Add(1)
		go func() {
			defer hooks.Done()
			for startup.Err() == nil {
				if item.Start(startup) == nil {
					return
				}
				timer := time.NewTimer(time.Second)
				select {
				case <-startup.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}
	for i, server := range servers {
		go func() { results <- server.Serve(sockets[i]) }()
	}
	var cause error
	select {
	case <-ctx.Done():
	case err := <-results:
		if !errors.Is(err, http.ErrServerClosed) {
			cause = errors.New("runtime: server stopped")
		}
	}
	drain, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(drain); err != nil {
			_ = server.Close()
			if cause == nil {
				cause = errors.New("runtime: shutdown timed out")
			}
		}
	}
	return cause
}
