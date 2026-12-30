package mcptest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

// Network is a private TLS network for one test. Servers are addressed by
// hostname on port 443, and the client returned by [Network.Client] resolves
// those hostnames to loopback listeners. Any other destination fails to
// dial, so a test can never reach a real network by accident.
type Network struct {
	caCert *x509.Certificate
	caKey  *ecdsa.PrivateKey
	pool   *x509.CertPool

	mu    sync.RWMutex
	hosts map[string]string
}

// NewNetwork creates a network with a fresh certificate authority.
func NewNetwork(tb testing.TB) *Network {
	tb.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatalf("generate CA key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "mcptest ephemeral CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		tb.Fatalf("create CA certificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		tb.Fatalf("parse CA certificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)

	return &Network{caCert: cert, caKey: key, pool: pool, hosts: make(map[string]string)}
}

// Serve starts an HTTPS server for host and returns its base URL,
// "https://<host>". The server stops when the test ends.
func (n *Network) Serve(tb testing.TB, host string, handler http.Handler) string {
	tb.Helper()

	leaf, err := n.leaf(host)
	if err != nil {
		tb.Fatalf("issue certificate for %s: %v", host, err)
	}

	var lc net.ListenConfig
	listener, err := lc.Listen(tb.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("listen for %s: %v", host, err)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{leaf}, MinVersion: tls.VersionTLS13},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		// ServeTLS always returns a non-nil error; after Close it is
		// http.ErrServerClosed, which is the expected way to stop.
		_ = server.ServeTLS(listener, "", "") //nolint:errcheck // see above
	}()
	tb.Cleanup(func() {
		if err := server.Close(); err != nil {
			tb.Errorf("close server for %s: %v", host, err)
		}
		<-done
	})

	n.mu.Lock()
	n.hosts[net.JoinHostPort(host, "443")] = listener.Addr().String()
	n.mu.Unlock()

	return "https://" + host
}

// Client returns an HTTP client that trusts only this network's authority
// and can dial only hosts started with [Network.Serve]. It follows no
// redirects.
func (n *Network) Client() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: n.pool, MinVersion: tls.VersionTLS13},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			n.mu.RLock()
			target, ok := n.hosts[addr]
			n.mu.RUnlock()
			if !ok {
				return nil, fmt.Errorf("mcptest: %s is not on the test network", addr)
			}

			return dialer.DialContext(ctx, network, target)
		},
	}

	return &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// leaf issues a server certificate for host, signed by the network's CA.
func (n *Network) leaf(host string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate serial: %w", err)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, n.caCert, &key.PublicKey, n.caKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("sign certificate: %w", err)
	}

	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
