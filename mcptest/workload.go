package mcptest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/url"
	"testing"
	"time"
)

// WorkloadCA is a disposable SPIFFE trust domain: an authority that
// issues X.509-SVIDs for a test, as a SPIRE server would for real
// workloads. Nothing it issues is trusted outside the test that made it.
type WorkloadCA struct {
	trustDomain string
	clock       *Clock
	key         *ecdsa.PrivateKey
	authority   *x509.Certificate
}

// NewWorkloadCA returns an authority for trustDomain, such as
// "lab.example.test". Its certificate and everything it issues are dated
// by clock, so a test can make an SVID expire by advancing it.
func NewWorkloadCA(tb testing.TB, trustDomain string, clock *Clock) *WorkloadCA {
	tb.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatalf("generate workload CA key: %v", err)
	}
	now := clock.Now()
	template := &x509.Certificate{
		SerialNumber:          serial(tb),
		Subject:               pkix.Name{CommonName: "mcptest workload CA for " + trustDomain},
		URIs:                  []*url.URL{{Scheme: "spiffe", Host: trustDomain}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(30 * 24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		tb.Fatalf("create workload CA certificate: %v", err)
	}
	authority, err := x509.ParseCertificate(der)
	if err != nil {
		tb.Fatalf("parse workload CA certificate: %v", err)
	}

	return &WorkloadCA{trustDomain: trustDomain, clock: clock, key: key, authority: authority}
}

// TrustDomain returns the trust domain the authority issues for.
func (ca *WorkloadCA) TrustDomain() string { return ca.trustDomain }

// Authority returns the authority's certificate, which is what a verifier
// puts in its bundle for the trust domain.
func (ca *WorkloadCA) Authority() *x509.Certificate { return ca.authority }

// SVID issues an X.509-SVID for the workload at path in the trust domain,
// such as "/agent/triage", valid from the clock's present for ttl. The
// result goes to [Network.ClientWithCertificate].
//
// Each call makes a new key and certificate, so calling it again for the
// same path is a rotation: the same identity with fresh evidence.
func (ca *WorkloadCA) SVID(tb testing.TB, path string, ttl time.Duration) *tls.Certificate {
	tb.Helper()

	return ca.SVIDWithURIs(tb, ttl, &url.URL{Scheme: "spiffe", Host: ca.trustDomain, Path: path})
}

// SVIDWithURIs issues a certificate carrying exactly the given URI names,
// whatever they are. It is for tests of what a verifier must refuse: no
// name, two names, or the name of another trust domain.
func (ca *WorkloadCA) SVIDWithURIs(tb testing.TB, ttl time.Duration, uris ...*url.URL) *tls.Certificate {
	tb.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatalf("generate workload key: %v", err)
	}
	now := ca.clock.Now()
	template := &x509.Certificate{
		SerialNumber: serial(tb),
		URIs:         uris,
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(ttl),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.authority, &key.PublicKey, ca.key)
	if err != nil {
		tb.Fatalf("sign workload certificate: %v", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		tb.Fatalf("parse workload certificate: %v", err)
	}

	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

func serial(tb testing.TB) *big.Int {
	tb.Helper()

	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		tb.Fatalf("generate serial: %v", err)
	}

	return n
}
