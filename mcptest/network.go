package mcptest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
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

	mu        sync.RWMutex
	hosts     map[string]string
	servers   []*http.Server
	stopped   []<-chan struct{}
	listeners []net.Listener
	// forwards counts the goroutines of every passthrough.
	forwards sync.WaitGroup
}

// NewNetwork creates a network with a fresh certificate authority. Its
// servers stop when the test ends.
func NewNetwork(tb testing.TB) *Network {
	tb.Helper()

	network, err := StartNetwork()
	if err != nil {
		tb.Fatalf("StartNetwork() error = %v", err)
	}
	tb.Cleanup(func() {
		if err := network.Close(); err != nil {
			tb.Errorf("Network.Close() error = %v", err)
		}
	})

	return network
}

// StartNetwork is [NewNetwork] for code that is not a test, such as a
// runnable example. The caller must call [Network.Close].
func StartNetwork() (*Network, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate CA key: %w", err)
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
		return nil, fmt.Errorf("create CA certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse CA certificate: %w", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)

	return &Network{caCert: cert, caKey: key, pool: pool, hosts: make(map[string]string)}, nil
}

// Serve starts an HTTPS server for host and returns its base URL,
// "https://<host>". The server stops when the network does.
func (n *Network) Serve(tb testing.TB, host string, handler http.Handler) string {
	tb.Helper()

	if err := n.Start(tb.Context(), handler, host); err != nil {
		tb.Fatalf("Network.Start(%s) error = %v", host, err)
	}

	return "https://" + host
}

// Start starts one HTTPS server that answers for every host in hosts, as
// several services behind one listener would. Each host is then reachable
// at "https://<host>" through [Network.Client]. The server stops when the
// network is closed.
//
// The server asks for a client certificate and does not require or verify
// one, so a handler sees whatever a client from
// [Network.ClientWithCertificate] presented, in the request's TLS state.
// Verifying it is the handler's business.
func (n *Network) Start(ctx context.Context, handler http.Handler, hosts ...string) error {
	if len(hosts) == 0 {
		return errors.New("mcptest: at least one host is required")
	}
	leaf, err := n.leaf(hosts)
	if err != nil {
		return fmt.Errorf("issue certificate for %v: %w", hosts, err)
	}

	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen for %v: %w", hosts, err)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{leaf},
			MinVersion:   tls.VersionTLS13,
			ClientAuth:   tls.RequestClientCert,
		},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		// ServeTLS always returns a non-nil error; after Close it is
		// http.ErrServerClosed, which is the expected way to stop.
		_ = server.ServeTLS(listener, "", "") //nolint:errcheck // see above
	}()

	n.mu.Lock()
	defer n.mu.Unlock()

	n.servers = append(n.servers, server)
	n.stopped = append(n.stopped, done)
	for _, host := range hosts {
		n.hosts[net.JoinHostPort(host, "443")] = listener.Addr().String()
	}

	return nil
}

// Passthrough puts a TCP forwarder in front of host, as a load balancer
// that does not terminate TLS would be. A client that dials host from now
// on reaches the forwarder, which copies bytes both ways to the server
// that was there. The TLS connection is still between the client and that
// server, so the server sees the client's certificate.
func (n *Network) Passthrough(tb testing.TB, host string) {
	tb.Helper()

	name := net.JoinHostPort(host, "443")
	n.mu.RLock()
	target, ok := n.hosts[name]
	n.mu.RUnlock()
	if !ok {
		tb.Fatalf("mcptest: %s is not on the test network", host)
	}

	var lc net.ListenConfig
	listener, err := lc.Listen(tb.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("listen for the passthrough to %s: %v", host, err)
	}

	n.mu.Lock()
	n.listeners = append(n.listeners, listener)
	n.hosts[name] = listener.Addr().String()
	n.mu.Unlock()

	n.forwards.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				// The listener was closed with the network.
				return
			}
			n.forwards.Go(func() { n.forward(conn, target) })
		}
	})
}

// forward copies bytes between conn and target until either side closes.
//
// A copy ends with an error when the other side closes the connection,
// which is how every forwarded connection ends, and closing a connection
// the other side already closed fails the same way. None of those errors
// says anything about a test.
func (n *Network) forward(conn net.Conn, target string) {
	defer conn.Close() //nolint:errcheck // see above

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	upstream, err := dialer.Dial("tcp", target)
	if err != nil {
		return
	}
	defer upstream.Close() //nolint:errcheck // see above

	done := make(chan struct{}, 1)
	n.forwards.Go(func() {
		_, _ = io.Copy(upstream, conn) //nolint:errcheck // see above
		done <- struct{}{}
	})
	_, _ = io.Copy(conn, upstream) //nolint:errcheck // see above
	// Unblock the other copy, which is reading from conn.
	_ = conn.Close() //nolint:errcheck // see above
	<-done
}

// Close stops every server on the network and waits for them to finish.
func (n *Network) Close() error {
	n.mu.Lock()
	servers, stopped, listeners := n.servers, n.stopped, n.listeners
	n.servers, n.stopped, n.listeners = nil, nil, nil
	n.mu.Unlock()

	var errs []error
	for _, listener := range listeners {
		if err := listener.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	for _, server := range servers {
		if err := server.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	for _, done := range stopped {
		<-done
	}
	n.forwards.Wait()

	return errors.Join(errs...)
}

// Client returns an HTTP client that trusts only this network's authority
// and can dial only hosts started with [Network.Serve]. It follows no
// redirects.
func (n *Network) Client() *http.Client {
	return n.client(nil)
}

// ClientWithCertificate is [Network.Client] for a caller that presents
// certificate to every server, as a workload with an X.509-SVID does. See
// [WorkloadCA.SVID].
func (n *Network) ClientWithCertificate(certificate *tls.Certificate) *http.Client {
	return n.client([]tls.Certificate{*certificate})
}

func (n *Network) client(certificates []tls.Certificate) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: n.pool, MinVersion: tls.VersionTLS13, Certificates: certificates},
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

// leaf issues a server certificate for hosts, signed by the network's CA.
func (n *Network) leaf(hosts []string) (tls.Certificate, error) {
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
		Subject:      pkix.Name{CommonName: hosts[0]},
		DNSNames:     hosts,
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
