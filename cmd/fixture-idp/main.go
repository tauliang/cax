// The fixture-idp binary is exclusively for local synthetic authentication.
// It never connects to ID.me and must not be enabled in a staging deployment.
package main

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/tauliang/cax/internal/fixtureidp"
)

func loadOptions(getenv func(string) string) (fixtureidp.Options, string, error) {
	if mode := getenv("CAX_MODE"); mode != "" && mode != "local" {
		return fixtureidp.Options{}, "", errors.New("OIDC fixture is allowed only in local mode")
	}
	if getenv("CAX_SYNTHETIC_PROFILE") != "" && (getenv("CAX_MODE") != "local" || getenv("CAX_ALLOW_FIXTURE") != "true") {
		return fixtureidp.Options{}, "", errors.New("synthetic fixture requires explicit local opt-in")
	}
	bindHost := "127.0.0.1"
	if container := getenv("CAX_LOCAL_CONTAINER"); container != "" {
		if container != "true" || getenv("CAX_MODE") != "local" {
			return fixtureidp.Options{}, "", errors.New("container binding requires explicit local mode and opt-in")
		}
		bindHost = "0.0.0.0"
	}
	value := func(name, fallback string) string {
		if configured := getenv(name); configured != "" {
			return configured
		}
		return fallback
	}
	opts := fixtureidp.Options{SyntheticProfile: getenv("CAX_SYNTHETIC_PROFILE"), Issuer: value("FIXTURE_ISSUER", "http://127.0.0.1:8089"), ClientID: value("IDME_CLIENT_ID", "fixture-client"), ClientSecret: value("IDME_CLIENT_SECRET", "fixture-secret"), RedirectURI: value("FIXTURE_REDIRECT_URI", "http://gateway.localhost:8081/auth/idme/callback"), PortalOrigin: value("CAX_FULLSTACK_URL", "http://cax.localhost:8080")}
	if path := getenv("FIXTURE_CLIENT_PUBLIC_KEY_FILE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil || len(data) > 8192 {
			return fixtureidp.Options{}, "", errors.New("fixture client public key unavailable")
		}
		block, _ := pem.Decode(data)
		if block == nil {
			return fixtureidp.Options{}, "", errors.New("fixture client public key invalid")
		}
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return fixtureidp.Options{}, "", errors.New("fixture client public key invalid")
		}
		opts.ClientPublicKey, _ = key.(*rsa.PublicKey)
		if opts.ClientPublicKey == nil {
			return fixtureidp.Options{}, "", errors.New("fixture client key must be RSA")
		}
		opts.ClientID = value("LOGIN_GOV_CLIENT_ID", "fixture-client")
	}
	issuer, err := url.Parse(opts.Issuer)
	if err != nil || issuer.Scheme != "http" || (issuer.Hostname() != "127.0.0.1" && issuer.Hostname() != "localhost") {
		return fixtureidp.Options{}, "", errors.New("fixture binary requires an HTTP IPv4 loopback issuer")
	}
	port := issuer.Port()
	if port == "" {
		port = "80"
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return fixtureidp.Options{}, "", errors.New("invalid fixture listener port")
	}
	return opts, net.JoinHostPort(bindHost, port), nil
}
func run(ctx context.Context, getenv func(string) string) error {
	opts, address, err := loadOptions(getenv)
	if err != nil {
		return err
	}
	provider, err := fixtureidp.New(opts)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return errors.New("fixture listener unavailable")
	}
	defer listener.Close()
	server := &http.Server{Handler: provider.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	stopped := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdown)
		case <-stopped:
		}
	}()
	err = server.Serve(listener)
	close(stopped)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return errors.New("fixture server stopped")
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "Local OIDC fixture failed:", err)
		os.Exit(1)
	}
}
