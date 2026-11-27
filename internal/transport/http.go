// Package transport owns strict JSON boundaries and authenticated internal TLS.
package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/trust"
)

type Identity struct {
	Certificate tls.Certificate
	Roots       *x509.CertPool
	Role        string
}

func (i Identity) Client(serverRole string) *http.Client {
	dialer := &net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: i.Roots, Certificates: []tls.Certificate{i.Certificate}, VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 || !certificateRole(state.PeerCertificates[0], serverRole) {
				return errors.New("internal server identity rejected")
			}
			return nil
		}},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if strings.HasSuffix(host, ".localhost") {
				address = net.JoinHostPort("127.0.0.1", port)
			}
			return dialer.DialContext(ctx, network, address)
		},
		ForceAttemptHTTP2: true, MaxIdleConns: 32, MaxIdleConnsPerHost: 4, MaxConnsPerHost: 16, IdleConnTimeout: 30 * time.Second,
	}}
}
func (i Identity) ServerTLS() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{i.Certificate}, ClientCAs: i.Roots, ClientAuth: tls.VerifyClientCertIfGiven}
}
func certificateRole(cert *x509.Certificate, role string) bool {
	return len(cert.URIs) == 1 && cert.URIs[0].String() == "spiffe://cax/local/"+role
}
func Caller(r *http.Request, roles ...string) (string, error) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		return "", errors.New("authenticated internal caller required")
	}
	cert := r.TLS.PeerCertificates[0]
	for _, role := range roles {
		if certificateRole(cert, role) {
			return trust.Thumbprint(cert), nil
		}
	}
	return "", errors.New("internal caller role rejected")
}
func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func Error(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, contracts.APIError{Code: code, Message: message})
}
func Decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		Error(w, 415, "unsupported_media_type", "JSON is required.")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		Error(w, 400, "invalid_request", "Invalid request.")
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		Error(w, 400, "invalid_request", "Invalid request.")
		return false
	}
	return true
}
func Secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
