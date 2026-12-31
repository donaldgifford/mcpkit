package resource_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

const (
	workloadA  = "spiffe://lab.example.test/agent/a"
	goodToken  = "good"
	wrongToken = "wrong"
)

// peerLog is a WorkloadVerifier that accepts a certificate by its common
// name and records what it was asked. Real verification is tested in
// workload/spiffe; here it is the wiring that is under test.
type peerLog struct {
	mu    sync.Mutex
	calls []time.Time
	// answer replaces the default answer when set.
	answer func(name string) (*identity.VerifiedWorkload, error)
	// returned is the last workload handed back, for the copy test.
	returned *identity.VerifiedWorkload
}

func (p *peerLog) VerifyPeer(_ context.Context, state *tls.ConnectionState, now time.Time) (*identity.VerifiedWorkload, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.calls = append(p.calls, now)
	name := state.PeerCertificates[0].Subject.CommonName
	if p.answer != nil {
		return p.answer(name)
	}
	if name != "a" {
		return nil, errors.New("PLANTED-CAUSE: not workload a")
	}
	p.returned = &identity.VerifiedWorkload{
		SPIFFEID:    workloadA,
		TrustDomain: "lab.example.test",
		ProofType:   "x509-svid",
		NotAfter:    now.Add(time.Hour),
	}

	return p.returned, nil
}

func (p *peerLog) asked() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.calls)
}

// presenting returns the TLS state of a connection whose peer presented a
// certificate with this common name, or presented none when it is empty.
func presenting(name string) *tls.ConnectionState {
	state := &tls.ConnectionState{HandshakeComplete: true}
	if name != "" {
		state.PeerCertificates = []*x509.Certificate{{Subject: pkix.Name{CommonName: name}}}
	}

	return state
}

// workloadWorld protects a resource with a host token check that knows
// one token, and with peers as its workload verifier when it is not nil.
type workloadWorld struct {
	handler http.Handler
	checks  *checkLog
	clock   *mcptest.Clock

	mu      sync.Mutex
	reached []identity.Principal
}

func newWorkloadWorld(t *testing.T, peers *peerLog) *workloadWorld {
	t.Helper()

	w := &workloadWorld{checks: &checkLog{}, clock: mcptest.NewClock(testEpoch)}
	cfg := &resource.Config{
		Resource:             docsURL,
		RequiredScopes:       []string{"docs:read"},
		AuthorizationServers: []string{issuerURL},
		Verifier: resource.VerifierFunc(func(_ context.Context, token string) (*identity.Principal, error) {
			if token != goodToken {
				return nil, errors.New("unknown token")
			}
			p := hostPrincipal()
			// A token cannot prove a workload. This claim must not
			// survive.
			p.Workload = &identity.VerifiedWorkload{SPIFFEID: "spiffe://lab.example.test/claimed-by-the-token"}

			return p, nil
		}),
		Now:      w.clock.Now,
		Observer: w.checks,
	}
	if peers != nil {
		cfg.Workload = peers
	}
	protection, err := resource.New(cfg)
	if err != nil {
		t.Fatalf("resource.New() error = %v", err)
	}
	w.handler = protection.Protect(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if p, ok := identity.FromContext(r.Context()); ok {
			w.mu.Lock()
			w.reached = append(w.reached, p)
			w.mu.Unlock()
		}
		rw.WriteHeader(http.StatusNoContent)
	}))

	return w
}

func (w *workloadWorld) call(t *testing.T, token string, state *tls.ConnectionState) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	// Neither of these is evidence, whatever a proxy or a client puts in.
	req.Header.Set("X-Forwarded-Client-Cert", "URI="+workloadA)
	req.Header.Set("X-Spiffe-Id", workloadA)
	req.TLS = state
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)

	return rec
}

func (w *workloadWorld) principals() []identity.Principal {
	w.mu.Lock()
	defer w.mu.Unlock()

	return slices.Clone(w.reached)
}

func TestWorkloadEvidenceOnThePrincipal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// noVerifier leaves Config.Workload unset.
		noVerifier bool
		token      string
		state      *tls.ConnectionState
		answer     func(string) (*identity.VerifiedWorkload, error)

		wantStatus   int
		wantWorkload string
		wantAsked    int
		wantOutcome  resource.Outcome
	}{
		{
			name: "a certificate that verifies", token: goodToken, state: presenting("a"),
			wantStatus: http.StatusNoContent, wantWorkload: workloadA, wantAsked: 1, wantOutcome: resource.OutcomeOK,
		},
		{
			name: "no certificate", token: goodToken, state: presenting(""),
			wantStatus: http.StatusNoContent, wantOutcome: resource.OutcomeOK,
		},
		{
			// A hop that is not TLS at all, as behind a proxy that
			// terminates it.
			name: "no TLS", token: goodToken,
			wantStatus: http.StatusNoContent, wantOutcome: resource.OutcomeOK,
		},
		{
			name: "a certificate that does not verify", token: goodToken, state: presenting("b"),
			wantStatus: http.StatusForbidden, wantAsked: 1, wantOutcome: resource.OutcomeWorkloadRefused,
		},
		{
			name: "a verifier that accepts and names nobody", token: goodToken, state: presenting("a"),
			answer:     func(string) (*identity.VerifiedWorkload, error) { return nil, nil },
			wantStatus: http.StatusForbidden, wantAsked: 1, wantOutcome: resource.OutcomeWorkloadRefused,
		},
		{
			name: "a verifier that accepts an empty identity", token: goodToken, state: presenting("a"),
			answer:     func(string) (*identity.VerifiedWorkload, error) { return &identity.VerifiedWorkload{}, nil },
			wantStatus: http.StatusForbidden, wantAsked: 1, wantOutcome: resource.OutcomeWorkloadRefused,
		},
		{
			// The token is checked first: a good certificate is no way in.
			name: "a good certificate and a bad token", token: wrongToken, state: presenting("a"),
			wantStatus: http.StatusUnauthorized, wantOutcome: resource.OutcomeInvalid,
		},
		{
			name: "a certificate and no verifier configured", noVerifier: true, token: goodToken, state: presenting("a"),
			wantStatus: http.StatusNoContent, wantOutcome: resource.OutcomeOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			peers := &peerLog{answer: tt.answer}
			w := newWorkloadWorld(t, peers)
			if tt.noVerifier {
				w = newWorkloadWorld(t, nil)
			}
			rec := w.call(t, tt.token, tt.state)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := peers.asked(); got != tt.wantAsked {
				t.Errorf("the verifier was asked %d times, want %d", got, tt.wantAsked)
			}
			if got, want := w.checks.all(), []check{{issuer: resource.HostIssuer, outcome: tt.wantOutcome}}; !slices.Equal(got, want) {
				t.Errorf("checks = %v, want %v", got, want)
			}

			reached := w.principals()
			if served := tt.wantStatus == http.StatusNoContent; served != (len(reached) == 1) {
				t.Fatalf("the handler ran %d times, want served = %t", len(reached), served)
			}
			if tt.wantStatus == http.StatusForbidden {
				// The token was good, so the client is not sent back to
				// its authorization server, and is not told why.
				if got := rec.Header().Get("WWW-Authenticate"); got != "" {
					t.Errorf("WWW-Authenticate = %q, want no challenge", got)
				}
				if strings.Contains(rec.Body.String(), "PLANTED-CAUSE") {
					t.Errorf("the response %q carries the verifier's reason", rec.Body.String())
				}
			}
			if len(reached) == 0 {
				return
			}

			// Whatever the token check or a header claimed, the workload
			// is the verified peer or nothing.
			got := ""
			if reached[0].Workload != nil {
				got = reached[0].Workload.SPIFFEID
			}
			if got != tt.wantWorkload {
				t.Errorf("principal workload = %q, want %q", got, tt.wantWorkload)
			}
		})
	}
}

// TestWorkloadIsVerifiedOnEveryRequestAtTheClocksTime checks the two
// things a verifier relies on: it is asked again for each request on a
// connection, and it is given the protection's clock.
func TestWorkloadIsVerifiedOnEveryRequestAtTheClocksTime(t *testing.T) {
	t.Parallel()

	peers := &peerLog{}
	w := newWorkloadWorld(t, peers)
	state := presenting("a")

	w.call(t, goodToken, state)
	w.clock.Advance(time.Minute)
	w.call(t, goodToken, state)

	peers.mu.Lock()
	calls := slices.Clone(peers.calls)
	// The verifier keeps and changes what it returned. The principal
	// that was bound must not change with it.
	peers.returned.SPIFFEID = "spiffe://lab.example.test/changed-later"
	peers.mu.Unlock()

	if want := []time.Time{testEpoch, testEpoch.Add(time.Minute)}; !slices.Equal(calls, want) {
		t.Errorf("the verifier was asked at %v, want %v", calls, want)
	}
	for i, p := range w.principals() {
		if p.Workload == nil || p.Workload.SPIFFEID != workloadA {
			t.Errorf("principal %d workload = %+v, want %s", i, p.Workload, workloadA)
		}
	}
}

// TestWorkloadEvidenceWithTheBuiltInVerification runs the same wiring
// behind this package's own token verification.
func TestWorkloadEvidenceWithTheBuiltInVerification(t *testing.T) {
	t.Parallel()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(testEpoch)
	issuer := mcptest.NewIssuer(t, network, issuerURL, clock)
	peers := &peerLog{}
	protection, err := resource.New(&resource.Config{
		Resource:   docsURL,
		Issuers:    []resource.Issuer{{URL: issuer.URL(), Algorithms: []string{"ES256"}, Profile: resource.ProfileRFC9068}},
		Now:        clock.Now,
		HTTPClient: network.Client(),
		Workload:   peers,
	})
	if err != nil {
		t.Fatalf("resource.New() error = %v", err)
	}
	var seen []string
	handler := protection.Protect(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		p, _ := identity.FromContext(r.Context())
		if p.Workload == nil {
			seen = append(seen, "none")

			return
		}
		seen = append(seen, p.Workload.SPIFFEID)
	}))
	token := issuer.AccessToken(t, &mcptest.TokenSpec{Subject: "alice", ClientID: "agent-app", Audience: []string{docsURL}})

	statuses := make([]int, 0, 3)
	for _, state := range []*tls.ConnectionState{presenting("a"), presenting(""), presenting("b")} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.TLS = state
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		statuses = append(statuses, rec.Code)
	}

	if want := []int{http.StatusOK, http.StatusOK, http.StatusForbidden}; !slices.Equal(statuses, want) {
		t.Errorf("statuses = %v, want %v", statuses, want)
	}
	if want := []string{workloadA, "none"}; !slices.Equal(seen, want) {
		t.Errorf("the handler saw %v, want %v", seen, want)
	}
}
