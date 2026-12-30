package spiffe_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/workload/spiffe"
)

const (
	host = "svc.example.test"

	domainLab     = "lab.example.test"
	domainPartner = "partner.example.test"
	domainOther   = "other.example.test"

	pathA = "/agent/a"
	pathB = "/agent/b"
)

var epoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// answer is what the test server says about the peer of a request.
type answer struct {
	Workload *identity.VerifiedWorkload `json:"workload"`
	Refused  string                     `json:"refused"`
}

// world is a server on a private network that reports what the verifier
// makes of each caller's certificate. The listener asks for a client
// certificate and verifies nothing, so every check here is the
// verifier's own.
type world struct {
	network *mcptest.Network
	clock   *mcptest.Clock
	lab     *mcptest.WorkloadCA
	partner *mcptest.WorkloadCA
}

func bundleOf(t *testing.T, ca *mcptest.WorkloadCA) *x509bundle.Bundle {
	t.Helper()

	domain, err := spiffeid.TrustDomainFromString(ca.TrustDomain())
	if err != nil {
		t.Fatalf("TrustDomainFromString(%q) error = %v", ca.TrustDomain(), err)
	}

	return x509bundle.FromX509Authorities(domain, []*x509.Certificate{ca.Authority()})
}

func newWorld(t *testing.T) *world {
	t.Helper()

	clock := mcptest.NewClock(epoch)
	w := &world{
		network: mcptest.NewNetwork(t),
		clock:   clock,
		lab:     mcptest.NewWorkloadCA(t, domainLab, clock),
		partner: mcptest.NewWorkloadCA(t, domainPartner, clock),
	}
	// Two trust domains are accepted. A third exists and is not.
	verifier, err := spiffe.NewVerifier(x509bundle.NewSet(bundleOf(t, w.lab), bundleOf(t, w.partner)))
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	w.network.Serve(t, host, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var out answer
		workload, err := verifier.VerifyPeer(r.Context(), r.TLS, clock.Now())
		if err != nil {
			out.Refused = err.Error()
		}
		out.Workload = workload
		if err := json.NewEncoder(rw).Encode(&out); err != nil {
			t.Errorf("Encode() error = %v", err)
		}
	}))

	return w
}

// ask makes one request with client and returns the server's answer.
func ask(t *testing.T, client *http.Client) answer {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+host+"/", http.NoBody)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer resp.Body.Close()

	var out answer
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}

	return out
}

// labURI is the SPIFFE ID of a workload of the lab, as a certificate
// carries it.
func labURI(path string) *url.URL {
	return &url.URL{Scheme: "spiffe", Host: domainLab, Path: path}
}

// TestEachWorkloadIsSeenAsItself is the positive half: the server names
// the workload whose key completed the handshake, and tells two apart.
func TestEachWorkloadIsSeenAsItself(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	tests := []struct {
		name       string
		ca         *mcptest.WorkloadCA
		path       string
		wantID     string
		wantDomain string
	}{
		{name: "workload A", ca: w.lab, path: pathA, wantID: "spiffe://lab.example.test/agent/a", wantDomain: domainLab},
		{name: "workload B", ca: w.lab, path: pathB, wantID: "spiffe://lab.example.test/agent/b", wantDomain: domainLab},
		// The same path in another accepted trust domain is another
		// workload.
		{name: "workload A of the partner", ca: w.partner, path: pathA, wantID: "spiffe://partner.example.test/agent/a", wantDomain: domainPartner},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svid := tt.ca.SVID(t, tt.path, time.Hour)
			got := ask(t, w.network.ClientWithCertificate(svid))
			if got.Refused != "" || got.Workload == nil {
				t.Fatalf("VerifyPeer() refused the workload: %q", got.Refused)
			}
			want := identity.VerifiedWorkload{
				SPIFFEID: tt.wantID, TrustDomain: tt.wantDomain, ProofType: spiffe.ProofX509SVID, NotAfter: svid.Leaf.NotAfter,
			}
			if !got.Workload.NotAfter.Equal(want.NotAfter) {
				t.Errorf("NotAfter = %s, want the certificate's %s", got.Workload.NotAfter, want.NotAfter)
			}
			got.Workload.NotAfter = want.NotAfter
			if *got.Workload != want {
				t.Errorf("VerifyPeer() = %+v, want %+v", *got.Workload, want)
			}
		})
	}
}

// selfSigned returns a certificate that names a workload of the lab and
// was signed by nobody the server trusts: its own key.
func selfSigned(t *testing.T) *tls.Certificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		URIs:         []*url.URL{labURI(pathA)},
		NotBefore:    epoch.Add(-time.Hour),
		NotAfter:     epoch.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate() error = %v", err)
	}

	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestWhatIsNotEvidenceIsRefused is the negative half. The listener
// accepted every one of these certificates, because it verifies none.
//
// Neither it nor its cases run in parallel: they share a clock that one
// of them moves.
func TestWhatIsNotEvidenceIsRefused(t *testing.T) {
	w := newWorld(t)
	other := mcptest.NewWorkloadCA(t, domainOther, w.clock)
	// An authority with the lab's name and somebody else's key.
	impostor := mcptest.NewWorkloadCA(t, domainLab, w.clock)

	tests := []struct {
		name string
		cert *tls.Certificate
		// advance moves the clock after the certificate is issued.
		advance time.Duration
		want    string
	}{
		{name: "a trust domain with no bundle", cert: other.SVID(t, pathA, time.Hour), want: "could not get X509 bundle"},
		{name: "an authority that only has the name", cert: impostor.SVID(t, pathA, time.Hour), want: "could not verify leaf certificate"},
		{name: "a certificate it signed itself", cert: selfSigned(t), want: "could not verify leaf certificate"},
		{
			// The partner's authority vouching for a workload of the lab.
			name: "one trust domain naming a workload of another",
			cert: w.partner.SVIDWithURIs(t, time.Hour, labURI(pathA)), want: "could not verify leaf certificate",
		},
		{name: "an expired SVID", cert: w.lab.SVID(t, pathA, time.Minute), advance: 2 * time.Minute, want: "could not verify leaf certificate"},
		{name: "no SPIFFE ID", cert: w.lab.SVIDWithURIs(t, time.Hour), want: "certificate contains no URI SAN"},
		{
			name: "two names",
			cert: w.lab.SVIDWithURIs(t, time.Hour, labURI(pathA), labURI(pathB)), want: "more than one URI SAN",
		},
		{
			name: "a name that is not a SPIFFE ID",
			cert: w.lab.SVIDWithURIs(t, time.Hour, &url.URL{Scheme: "https", Host: domainLab, Path: pathA}), want: "scheme is missing or invalid",
		},
		{
			name: "the trust domain itself",
			cert: w.lab.SVIDWithURIs(t, time.Hour, labURI("")),
			want: "names a trust domain, not a workload",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := w.network.ClientWithCertificate(tt.cert)
			if tt.advance > 0 {
				w.clock.Advance(tt.advance)
			}
			got := ask(t, client)
			if got.Workload != nil {
				t.Errorf("VerifyPeer() = %+v, want it refused", *got.Workload)
			}
			if !strings.Contains(got.Refused, tt.want) {
				t.Errorf("VerifyPeer() error = %q, want it to contain %q", got.Refused, tt.want)
			}
		})
	}

	t.Run("no certificate", func(t *testing.T) {
		got := ask(t, w.network.Client())
		if got.Workload != nil || !strings.Contains(got.Refused, "presented no certificate") {
			t.Errorf("VerifyPeer() = %+v, %q, want it refused for presenting nothing", got.Workload, got.Refused)
		}
	})
}

// TestEvidenceExpiresOnAnOpenConnection checks that verification is per
// request: the handshake happened while the SVID was good, the connection
// stayed open, and the next request on it is refused.
func TestEvidenceExpiresOnAnOpenConnection(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	client := w.network.ClientWithCertificate(w.lab.SVID(t, pathA, 10*time.Minute))
	if got := ask(t, client); got.Workload == nil {
		t.Fatalf("VerifyPeer() refused a valid SVID: %q", got.Refused)
	}

	w.clock.Advance(11 * time.Minute)
	if got := ask(t, client); got.Workload != nil || got.Refused == "" {
		t.Errorf("VerifyPeer() after the SVID expired = %+v, want it refused", got.Workload)
	}

	// Rotation: the same identity with a new certificate is accepted
	// again, and the old one still is not.
	rotated := w.network.ClientWithCertificate(w.lab.SVID(t, pathA, 10*time.Minute))
	if got := ask(t, rotated); got.Workload == nil || got.Workload.SPIFFEID != "spiffe://lab.example.test/agent/a" {
		t.Errorf("VerifyPeer() after rotation = %+v (%q), want workload A", got.Workload, got.Refused)
	}
	if got := ask(t, client); got.Workload != nil {
		t.Errorf("VerifyPeer() of the old SVID after rotation = %+v, want it refused", got.Workload)
	}
}

func TestVerifierNeedsABundleSourceAndATime(t *testing.T) {
	t.Parallel()

	if _, err := spiffe.NewVerifier(nil); err == nil {
		t.Error("NewVerifier(nil) error = nil, want an error")
	}

	clock := mcptest.NewClock(epoch)
	ca := mcptest.NewWorkloadCA(t, domainLab, clock)
	verifier, err := spiffe.NewVerifier(bundleOf(t, ca))
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}
	state := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{ca.SVID(t, pathA, time.Hour).Leaf}}

	if _, err := verifier.VerifyPeer(t.Context(), state, time.Time{}); err == nil {
		t.Error("VerifyPeer() with the zero time error = nil, want an error and not the wall clock")
	}
	if _, err := verifier.VerifyPeer(t.Context(), nil, clock.Now()); err == nil {
		t.Error("VerifyPeer() with no connection state error = nil, want an error")
	}
	if got, err := verifier.VerifyPeer(t.Context(), state, clock.Now()); err != nil || got.SPIFFEID != "spiffe://lab.example.test/agent/a" {
		t.Errorf("VerifyPeer() = %+v, %v, want workload A", got, err)
	}
}
