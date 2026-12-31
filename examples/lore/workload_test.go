package lore_test

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/lore"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
)

// The workloads of these tests. The grant of [lore.AgentBoop] is bound
// to the first.
const (
	pathBoop  = "/agent/boop-triage"
	pathOther = "/agent/shop-triage"
	pathNext  = "/agent/boop-triage-2"
	pathEdge  = "/edge"

	idBoop    = "spiffe://lab.example.test/agent/boop-triage"
	idOther   = "spiffe://lab.example.test/agent/shop-triage"
	idNext    = "spiffe://lab.example.test/agent/boop-triage-2"
	idPartner = "spiffe://partner.example.test/agent/boop-triage"
	idEdge    = "spiffe://lab.example.test/edge"

	edgeHost = "edge.example.test"
	edgeURL  = "https://edge.example.test/mcp"
)

// boundWorld is a world in which the grant of [lore.AgentBoop] is good
// on one workload only.
func boundWorld(t *testing.T) *world {
	t.Helper()

	w := newWorld(t)
	if !w.policy.Bind(issuerA, lore.AgentBoop, idBoop) {
		t.Fatalf("Bind(%s) = false, want the grant bound", lore.AgentBoop)
	}

	return w
}

// presenting returns a client whose connections present a new SVID of
// the workload at path.
func (w *world) presenting(t *testing.T, ca *mcptest.WorkloadCA, path string) *http.Client {
	t.Helper()

	return w.network.ClientWithCertificate(ca.SVID(t, path, time.Hour))
}

// terminate puts a proxy that terminates TLS at edgeHost, in front of
// the resource. It makes its own connections to the resource with
// upstream and passes on every header the client sent.
func (w *world) terminate(t *testing.T, upstream *http.Client) {
	t.Helper()

	target, err := url.Parse("https://" + resourceHost)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	w.network.Serve(t, edgeHost, &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = resourceHost
		},
		Transport: upstream.Transport,
	})
}

// claims adds headers in which a client, or a proxy speaking for it,
// says it is the workload the grant names. They prove nothing.
type claims struct{ base http.RoundTripper }

func (c claims) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-Client-Cert", "By="+idEdge+";URI="+idBoop)
	r.Header.Set("X-Spiffe-Id", idBoop)

	return c.base.RoundTrip(r)
}

// claiming returns client with the claims added to every request.
func claiming(client *http.Client) *http.Client {
	out := *client
	out.Transport = claims{base: client.Transport}

	return &out
}

// search calls the search tool and returns the refusal, which is empty
// when the call was served.
func search(t *testing.T, session *sdk.ClientSession) string {
	t.Helper()

	_, refusal := call(t, session, lore.ToolSearch, map[string]any{keyQuery: "update"})

	return refusal
}

// count returns how many calls were audited.
func (a *auditLog) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	return len(a.events)
}

// TestAGrantIsGoodOnOneWorkload is the workload proof for a grant. The
// agent's own token is served on a connection the bound workload made
// and on no other, whatever the route and whatever a header says.
func TestAGrantIsGoodOnOneWorkload(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// route prepares the path and returns where the caller connects
		// and with what.
		route        func(*testing.T, *world) (string, *http.Client)
		wantReason   string
		wantWorkload string
	}{
		{
			name: "the workload the grant names",
			route: func(t *testing.T, w *world) (string, *http.Client) {
				t.Helper()

				return lore.ResourceURL, w.presenting(t, w.lab, pathBoop)
			},
			wantReason: lore.ReasonAgentGrant, wantWorkload: idBoop,
		},
		{
			name: "that workload through a load balancer that passes TCP through",
			route: func(t *testing.T, w *world) (string, *http.Client) {
				t.Helper()
				w.network.Passthrough(t, resourceHost)

				return lore.ResourceURL, w.presenting(t, w.lab, pathBoop)
			},
			wantReason: lore.ReasonAgentGrant, wantWorkload: idBoop,
		},
		{
			name: "another workload of the same trust domain",
			route: func(t *testing.T, w *world) (string, *http.Client) {
				t.Helper()

				return lore.ResourceURL, w.presenting(t, w.lab, pathOther)
			},
			wantReason: lore.ReasonWrongWorkload, wantWorkload: idOther,
		},
		{
			name: "a workload of the same name in another accepted trust domain",
			route: func(t *testing.T, w *world) (string, *http.Client) {
				t.Helper()

				return lore.ResourceURL, w.presenting(t, w.partner, pathBoop)
			},
			wantReason: lore.ReasonWrongWorkload, wantWorkload: idPartner,
		},
		{
			name:         "no certificate",
			route:        func(_ *testing.T, w *world) (string, *http.Client) { return lore.ResourceURL, w.client },
			wantReason:   lore.ReasonNoWorkload,
			wantWorkload: "",
		},
		{
			name: "that workload behind a proxy that terminates TLS and has its own SVID",
			route: func(t *testing.T, w *world) (string, *http.Client) {
				t.Helper()
				w.terminate(t, w.presenting(t, w.lab, pathEdge))

				return edgeURL, w.presenting(t, w.lab, pathBoop)
			},
			wantReason: lore.ReasonWrongWorkload, wantWorkload: idEdge,
		},
		{
			name: "that workload behind a proxy that terminates TLS and presents nothing",
			route: func(t *testing.T, w *world) (string, *http.Client) {
				t.Helper()
				w.terminate(t, w.client)

				return edgeURL, w.presenting(t, w.lab, pathBoop)
			},
			wantReason: lore.ReasonNoWorkload, wantWorkload: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := boundWorld(t)
			proposals := w.store.Proposals()
			endpoint, client := tt.route(t, w)
			session, err := dial(t, endpoint, claiming(client), w.token(t, agent(lore.AgentBoop)))
			if err != nil {
				t.Fatalf("Connect() error = %v", err)
			}

			refusal := search(t, session)
			reads := w.store.TotalReads()
			served := tt.wantReason == lore.ReasonAgentGrant
			switch {
			case served && (refusal != "" || reads == 0):
				t.Errorf("the call was refused (%q) with %d reads, want it served", refusal, reads)
			case !served && (refusal == "" || reads != 0):
				t.Errorf("refusal = %q with %d reads, want the call denied before the store", refusal, reads)
			case strings.Contains(refusal, tt.wantReason) || strings.Contains(refusal, "spiffe://"):
				t.Errorf("the refusal %q tells the caller the policy's reason or a workload", refusal)
			}

			event := w.audit.last(t)
			if event.Reason != tt.wantReason || event.PolicyRevision != lore.PolicyRevision {
				t.Errorf("audit reason = %q under %q, want %q under %q", event.Reason, event.PolicyRevision, tt.wantReason, lore.PolicyRevision)
			}
			wantActor := mcpkit.Actor{
				Issuer: issuerA, Subject: lore.AgentBoop, ClientID: lore.AgentBoop, Kind: identity.KindService, WorkloadID: tt.wantWorkload,
			}
			if event.Actor != wantActor {
				t.Errorf("audit actor = %+v, want %+v", event.Actor, wantActor)
			}
			if !slices.Equal(w.store.Proposals(), proposals) {
				t.Error("the call changed the proposals")
			}
		})
	}
}

// TestOneTokenOnTwoWorkloads is the sentence of the plan: the other
// workload is denied with the same token. One token string is used on
// every connection.
func TestOneTokenOnTwoWorkloads(t *testing.T) {
	t.Parallel()
	w := boundWorld(t)
	token := w.token(t, agent(lore.AgentBoop))

	steps := []struct {
		name   string
		client *http.Client
		served bool
	}{
		{name: "the bound workload", client: w.presenting(t, w.lab, pathBoop), served: true},
		{name: "the other workload", client: w.presenting(t, w.lab, pathOther)},
		{name: "no workload", client: w.client},
		// A denial changes nothing for the workload the grant names.
		{name: "the bound workload again", client: w.presenting(t, w.lab, pathBoop), served: true},
	}
	for _, step := range steps {
		before := w.store.TotalReads()
		session, err := dial(t, lore.ResourceURL, step.client, token)
		if err != nil {
			t.Fatalf("Connect() as %s error = %v", step.name, err)
		}
		refusal := search(t, session)
		if served := refusal == ""; served != step.served {
			t.Errorf("%s: served = %t (%q), want %t", step.name, served, refusal, step.served)
		}
		if grew := w.store.TotalReads() > before; grew != step.served {
			t.Errorf("%s: the store was read = %t, want %t", step.name, grew, step.served)
		}
	}
}

// TestACertificateThatDoesNotVerifyGetsNoGrant checks that the binding
// rests on verified evidence: a certificate naming the bound workload,
// from an authority that only has the trust domain's name, is turned
// away before the policy is asked.
func TestACertificateThatDoesNotVerifyGetsNoGrant(t *testing.T) {
	t.Parallel()
	w := boundWorld(t)
	impostor := mcptest.NewWorkloadCA(t, domainLab, w.clock)
	client := w.presenting(t, impostor, pathBoop)
	token := w.token(t, agent(lore.AgentBoop))

	if _, err := dial(t, lore.ResourceURL, client, token); err == nil {
		t.Error("Connect() succeeded with a certificate that does not verify")
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, lore.ResourceURL, http.NoBody)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	resp, err := mcptest.WithBearer(client, token).Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("WWW-Authenticate") != "" {
		t.Errorf(
			"status = %d with challenge %q, want %d and no challenge",
			resp.StatusCode,
			resp.Header.Get("WWW-Authenticate"),
			http.StatusForbidden,
		)
	}

	if got := w.audit.count(); got != 0 {
		t.Errorf("%d calls were audited, want the requests refused before the runtime", got)
	}
	if got := w.store.TotalReads(); got != 0 {
		t.Errorf("store reads = %d, want 0", got)
	}
}

// TestEvidenceExpiresAndRotatesUnderAGrant checks expiry and rotation of
// the workload's own evidence. An SVID that runs out stops the grant on
// the connection that presented it, a new SVID for the same workload
// restores it, and the old one is good nowhere.
func TestEvidenceExpiresAndRotatesUnderAGrant(t *testing.T) {
	t.Parallel()
	w := boundWorld(t)
	// The token outlives the SVID, so only the evidence runs out.
	token := w.token(t, agent(lore.AgentBoop))
	old := w.network.ClientWithCertificate(w.lab.SVID(t, pathBoop, time.Minute))

	session, err := dial(t, lore.ResourceURL, old, token)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if refusal := search(t, session); refusal != "" {
		t.Fatalf("the call was refused before the SVID expired: %s", refusal)
	}
	reads, audited := w.store.TotalReads(), w.audit.count()

	w.clock.Advance(2 * time.Minute)

	if refusal := search(t, session); refusal == "" {
		t.Error("the call was served on a connection whose SVID has expired")
	}
	if _, err := dial(t, lore.ResourceURL, old, token); err == nil {
		t.Error("Connect() succeeded with an expired SVID")
	}
	if got := w.store.TotalReads(); got != reads {
		t.Errorf("store reads went from %d to %d with an expired SVID, want no more", reads, got)
	}
	if got := w.audit.count(); got != audited {
		t.Errorf("audited calls went from %d to %d, want expired evidence refused before the runtime", audited, got)
	}

	// Rotation: the same workload with a new key and certificate, and
	// the same token.
	rotated, err := dial(t, lore.ResourceURL, w.network.ClientWithCertificate(w.lab.SVID(t, pathBoop, time.Minute)), token)
	if err != nil {
		t.Fatalf("Connect() with the rotated SVID error = %v", err)
	}
	if refusal := search(t, rotated); refusal != "" {
		t.Errorf("the call was refused with the rotated SVID: %s", refusal)
	}
	if got := w.audit.last(t); got.Reason != lore.ReasonAgentGrant || got.Actor.WorkloadID != idBoop {
		t.Errorf("audit = %q for workload %q, want %q for %q", got.Reason, got.Actor.WorkloadID, lore.ReasonAgentGrant, idBoop)
	}
}

// TestABoundGrantStillEnds checks that fresh evidence does not keep a
// grant alive: revocation and the grant's own expiry deny the bound
// workload.
func TestABoundGrantStillEnds(t *testing.T) {
	t.Parallel()

	t.Run("revoked on an open connection", func(t *testing.T) {
		t.Parallel()
		w := boundWorld(t)
		session, err := dial(t, lore.ResourceURL, w.presenting(t, w.lab, pathBoop), w.token(t, agent(lore.AgentBoop)))
		if err != nil {
			t.Fatalf("Connect() error = %v", err)
		}
		if refusal := search(t, session); refusal != "" {
			t.Fatalf("the call was refused before the revocation: %s", refusal)
		}
		reads := w.store.TotalReads()

		w.policy.Revoke(lore.GrantBoop)

		if refusal := search(t, session); refusal == "" {
			t.Error("the call was served after the revocation")
		}
		if got := w.audit.last(t); got.Reason != lore.ReasonGrantRevoked || got.Actor.WorkloadID != idBoop {
			t.Errorf("audit = %q for workload %q, want %q for %q", got.Reason, got.Actor.WorkloadID, lore.ReasonGrantRevoked, idBoop)
		}
		if got := w.store.TotalReads(); got != reads {
			t.Errorf("store reads went from %d to %d after the revocation, want no more", reads, got)
		}
	})

	t.Run("expired with a new token and a new SVID", func(t *testing.T) {
		t.Parallel()
		w := boundWorld(t)
		w.clock.Advance(lore.GrantLifetime)

		session, err := dial(t, lore.ResourceURL, w.presenting(t, w.lab, pathBoop), w.token(t, agent(lore.AgentBoop)))
		if err != nil {
			t.Fatalf("Connect() error = %v", err)
		}
		if refusal := search(t, session); refusal == "" {
			t.Error("the call was served after the grant expired")
		}
		if got := w.audit.last(t); got.Reason != lore.ReasonGrantExpired || got.Actor.WorkloadID != idBoop {
			t.Errorf("audit = %q for workload %q, want %q for %q", got.Reason, got.Actor.WorkloadID, lore.ReasonGrantExpired, idBoop)
		}
		if got := w.store.TotalReads(); got != 0 {
			t.Errorf("store reads = %d, want 0", got)
		}
	})
}

// TestRebindingMovesTheGrant checks rotation of the identity itself:
// when the host binds the grant to a new workload, the old one loses it
// on the connection it has open, and the new one has it.
func TestRebindingMovesTheGrant(t *testing.T) {
	t.Parallel()
	w := boundWorld(t)
	token := w.token(t, agent(lore.AgentBoop))
	old, err := dial(t, lore.ResourceURL, w.presenting(t, w.lab, pathBoop), token)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if refusal := search(t, old); refusal != "" {
		t.Fatalf("the call was refused before the grant moved: %s", refusal)
	}

	if w.policy.Bind(issuerA, lore.AgentUndeclared, idNext) {
		t.Error("Bind() bound an agent the policy does not know")
	}
	if w.policy.Bind(issuerA, lore.AgentBoop, "") {
		t.Error("Bind() unbound a grant")
	}
	if refusal := search(t, old); refusal != "" {
		t.Fatalf("a refused Bind() changed the grant: %s", refusal)
	}
	if !w.policy.Bind(issuerA, lore.AgentBoop, idNext) {
		t.Fatal("Bind() = false, want the grant moved")
	}
	reads := w.store.TotalReads()

	if refusal := search(t, old); refusal == "" {
		t.Error("the old workload was served after the grant moved")
	}
	if got := w.audit.last(t); got.Reason != lore.ReasonWrongWorkload || got.Actor.WorkloadID != idBoop {
		t.Errorf("audit = %q for workload %q, want %q for %q", got.Reason, got.Actor.WorkloadID, lore.ReasonWrongWorkload, idBoop)
	}
	if got := w.store.TotalReads(); got != reads {
		t.Errorf("store reads went from %d to %d for the old workload, want no more", reads, got)
	}

	next, err := dial(t, lore.ResourceURL, w.presenting(t, w.lab, pathNext), token)
	if err != nil {
		t.Fatalf("Connect() as the new workload error = %v", err)
	}
	if refusal := search(t, next); refusal != "" {
		t.Errorf("the new workload was refused: %s", refusal)
	}
}

// TestTheBindingIsOneGrants checks that binding one agent's grant asks
// nothing of anyone else: a person and an agent whose grant is not bound
// are served without a certificate.
func TestTheBindingIsOneGrants(t *testing.T) {
	t.Parallel()
	w := boundWorld(t)

	for _, caller := range []who{person(lore.Alice), agent(lore.AgentShop)} {
		if refusal := search(t, w.connect(t, caller)); refusal != "" {
			t.Errorf("%s was refused without a certificate: %s", caller, refusal)
		}
	}
}

// TestPolicyJudgesTheEvidenceItIsGiven checks the policy alone, with
// principals as a verifier would hand them over, including one no
// verifier in this module produces: evidence that has already run out.
func TestPolicyJudgesTheEvidenceItIsGiven(t *testing.T) {
	t.Parallel()

	valid := epoch.Add(time.Hour)
	evidence := func(id string, notAfter time.Time) *identity.VerifiedWorkload {
		return &identity.VerifiedWorkload{SPIFFEID: id, TrustDomain: domainLab, ProofType: "x509-svid", NotAfter: notAfter}
	}
	tests := []struct {
		name     string
		kind     identity.Kind
		workload *identity.VerifiedWorkload
		revoke   bool
		want     string
	}{
		{name: "the bound workload", workload: evidence(idBoop, valid), want: lore.ReasonAgentGrant},
		{name: "no workload", want: lore.ReasonNoWorkload},
		{name: "another workload", workload: evidence(idOther, valid), want: lore.ReasonWrongWorkload},
		{name: "the same path in another trust domain", workload: evidence(idPartner, valid), want: lore.ReasonWrongWorkload},
		{name: "a workload below the bound one", workload: evidence(idBoop+"/child", valid), want: lore.ReasonWrongWorkload},
		{name: "a workload the bound one is below", workload: evidence("spiffe://lab.example.test/agent", valid), want: lore.ReasonWrongWorkload},
		{name: "the bound workload in other letters", workload: evidence(strings.ToUpper(idBoop), valid), want: lore.ReasonWrongWorkload},
		{name: "an empty identity", workload: evidence("", valid), want: lore.ReasonWrongWorkload},
		{name: "evidence that ends now", workload: evidence(idBoop, epoch), want: lore.ReasonWorkloadExpired},
		{name: "evidence that ended", workload: evidence(idBoop, epoch.Add(-time.Second)), want: lore.ReasonWorkloadExpired},
		{name: "the bound workload under a revoked grant", workload: evidence(idBoop, valid), revoke: true, want: lore.ReasonGrantRevoked},
		{
			// A certificate does not make a person an agent.
			name: "a person on the bound workload", kind: identity.KindUser, workload: evidence(idBoop, valid), want: lore.ReasonUnknownUser,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			policy := lore.SyntheticPolicy(issuerA, issuerB, epoch, func() time.Time { return epoch })
			if !policy.Bind(issuerA, lore.AgentBoop, idBoop) {
				t.Fatal("Bind() = false, want the grant bound")
			}
			if tt.revoke {
				policy.Revoke(lore.GrantBoop)
			}
			kind := tt.kind
			if kind == "" {
				kind = identity.KindService
			}
			principal := identity.Principal{
				Issuer: issuerA, Subject: lore.AgentBoop, ClientID: lore.AgentBoop, Kind: kind,
				Scopes: []string{lore.ScopeRead}, Workload: tt.workload,
			}

			got, err := policy.Decide(t.Context(), &identity.Request{
				Principal: principal, Tool: lore.ToolSearch, Permission: lore.PermissionThreads, Effect: mcpkit.EffectRead,
			})
			if err != nil {
				t.Fatalf("Decide() error = %v", err)
			}
			if wantAllowed := tt.want == lore.ReasonAgentGrant; got.Allowed != wantAllowed || got.Reason != tt.want {
				t.Errorf("Decide() = %t, %q, want %t, %q", got.Allowed, got.Reason, wantAllowed, tt.want)
			}
			if _, seen := policy.Caller(&principal); seen != got.Allowed {
				t.Errorf("Caller() = %t, want it to agree with Decide() = %t", seen, got.Allowed)
			}
		})
	}
}
