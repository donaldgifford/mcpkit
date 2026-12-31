package lore_test

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/lore"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/workload/spiffe"
)

const (
	issuerA      = "https://id.example.test/realms/lab"
	issuerB      = "https://login.example.test/realms/partners"
	resourceHost = "lore.example.test"

	domainLab     = "lab.example.test"
	domainPartner = "partner.example.test"
	personClient  = "agent-app"

	keyQuery  = "query"
	keyLimit  = "limit"
	keyRepo   = "repo"
	keyNumber = "number"
	keyQueue  = "queue"
)

var epoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// auditLog keeps every audit event.
type auditLog struct {
	mu     sync.Mutex
	events []mcpkit.AuditEvent
}

func (a *auditLog) Record(_ context.Context, event *mcpkit.AuditEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.events = append(a.events, *event)
}

// last returns the newest event.
func (a *auditLog) last(t *testing.T) mcpkit.AuditEvent {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(a.events) == 0 {
		t.Fatal("no call was audited")
	}

	return a.events[len(a.events)-1]
}

// world is the host on a private network with two disposable issuers
// and two trust domains whose workloads it can verify.
type world struct {
	network *mcptest.Network
	store   *lore.Store
	policy  *lore.Policy
	audit   *auditLog
	clock   *mcptest.Clock
	issuers map[string]*mcptest.Issuer
	// client presents no certificate.
	client *http.Client
	// lab and partner issue the SVIDs the host accepts.
	lab, partner *mcptest.WorkloadCA
}

func newWorld(t *testing.T) *world {
	t.Helper()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(epoch)
	w := &world{
		store:  lore.SyntheticStore(issuerA, epoch),
		policy: lore.SyntheticPolicy(issuerA, issuerB, epoch, clock.Now),
		audit:  &auditLog{},
		clock:  clock,
		issuers: map[string]*mcptest.Issuer{
			issuerA: mcptest.NewIssuer(t, network, issuerA, clock),
			issuerB: mcptest.NewIssuer(t, network, issuerB, clock),
		},
		client:  network.Client(),
		network: network,
		lab:     mcptest.NewWorkloadCA(t, domainLab, clock),
		partner: mcptest.NewWorkloadCA(t, domainPartner, clock),
	}
	verifier, err := spiffe.NewVerifier(x509bundle.NewSet(bundleOf(t, w.lab), bundleOf(t, w.partner)))
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	mux := http.NewServeMux()
	err = lore.Mount(mux, &lore.Options{
		Issuers:        []string{issuerA, issuerB},
		ServiceClients: []string{lore.AgentBoop, lore.AgentShop, lore.AgentUndeclared},
		HTTPClient:     network.Client(),
		Now:            clock.Now,
		Audit:          w.audit,
		Workload:       verifier,
	}, w.store, w.policy)
	if err != nil {
		t.Fatalf("Mount() error = %v", err)
	}
	if err := network.Start(t.Context(), mux, resourceHost); err != nil {
		t.Fatalf("Network.Start() error = %v", err)
	}

	return w
}

// who is a caller a test connects as.
type who struct {
	// issuer is issuerA when empty.
	issuer  string
	subject string
	// client is the person's client when empty. A service agent's token
	// names the client as its subject too.
	client string
	// scopes is the reading scope alone when empty.
	scopes []string
}

func person(subject string, scopes ...string) who { return who{subject: subject, scopes: scopes} }
func agent(client string) who                     { return who{subject: client, client: client} }

func (c who) String() string {
	return fmt.Sprintf("%s via %s at %s", c.subject, cmp(c.client, personClient), cmp(c.issuer, issuerA))
}

func cmp(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}

// token mints an access token for c.
func (w *world) token(t *testing.T, c who) string {
	t.Helper()

	scopes := c.scopes
	if len(scopes) == 0 {
		scopes = []string{lore.ScopeRead}
	}

	return w.issuers[cmp(c.issuer, issuerA)].AccessToken(t, &mcptest.TokenSpec{
		Subject:  c.subject,
		ClientID: cmp(c.client, personClient),
		Audience: []string{lore.ResourceURL},
		Scopes:   scopes,
	})
}

// connect opens an official client session as c, on a connection that
// presents no certificate.
func (w *world) connect(t *testing.T, c who) *sdk.ClientSession {
	t.Helper()

	session, err := dial(t, lore.ResourceURL, w.client, w.token(t, c))
	if err != nil {
		t.Fatalf("Connect() as %s error = %v", c, err)
	}

	return session
}

// dial opens an official client session at endpoint with a token, over
// whatever connections client makes.
func dial(t *testing.T, endpoint string, client *http.Client, token string) (*sdk.ClientSession, error) {
	t.Helper()

	session, err := sdk.NewClient(&sdk.Implementation{Name: "lore-test", Version: "v0.0.0"}, nil).Connect(t.Context(),
		&sdk.StreamableClientTransport{Endpoint: endpoint, HTTPClient: mcptest.WithBearer(client, token), DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() {
		// Closing after the server has stopped returns an error that says
		// nothing about the test.
		_ = session.Close()
	})

	return session, nil
}

// bundleOf returns the trust bundle of a synthetic authority.
func bundleOf(t *testing.T, ca *mcptest.WorkloadCA) *x509bundle.Bundle {
	t.Helper()

	domain, err := spiffeid.TrustDomainFromString(ca.TrustDomain())
	if err != nil {
		t.Fatalf("TrustDomainFromString(%q) error = %v", ca.TrustDomain(), err)
	}

	return x509bundle.FromX509Authorities(domain, []*x509.Certificate{ca.Authority()})
}

// call calls a tool and returns the JSON of its result, or the reason it
// was refused.
func call(t *testing.T, session *sdk.ClientSession, tool string, arguments map[string]any) (result, refusal string) {
	t.Helper()

	got, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		return "", err.Error()
	}
	if len(got.Content) == 0 {
		t.Fatal("the tool result has no content")
	}
	block, ok := got.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *sdk.TextContent", got.Content[0])
	}
	if got.IsError {
		return "", block.Text
	}

	return block.Text, ""
}

// withoutReference drops the trailing "(reference <id>)" of a refusal.
func withoutReference(refusal string) string {
	if i := strings.LastIndex(refusal, "(reference "); i >= 0 {
		return strings.TrimSpace(refusal[:i])
	}

	return refusal
}

// The results as the tests read them off the wire.
type hit struct {
	Repo   string `json:"repo"`
	Number int64  `json:"number"`
}

type threads struct {
	Hits    []hit `json:"hits"`
	Threads []hit `json:"threads"`
	Total   int   `json:"total"`
}

type policyAnswer struct {
	HeadSHA  string `json:"head_sha"`
	Verdicts []struct {
		Verb    string `json:"verb"`
		Allowed bool   `json:"allowed"`
		Reason  string `json:"reason"`
	} `json:"verdicts"`
	Proposal *struct {
		ID        string `json:"id"`
		HeadSHA   string `json:"head_sha"`
		Confirmed bool   `json:"confirmed"`
	} `json:"proposal"`
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()

	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("result %s does not decode: %v", raw, err)
	}

	return out
}

// names joins pull requests as "owner/name#number".
func names(hits []hit) string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, fmt.Sprintf("%s#%d", h.Repo, h.Number))
	}

	return strings.Join(out, " ")
}

// writeTools are the tools of Lore's design that change something. None
// of them may be in a catalog.
var writeTools = []string{
	"lore_propose_sweep", "lore_approve", "lore_comment", "lore_set_labels", "lore_request_rebase", "lore_create_jira_issue", "lore_escalate",
}

// TestEachKindHasItsOwnCatalog checks discovery and what happens when a
// caller reaches for the other kind's tool anyway.
func TestEachKindHasItsOwnCatalog(t *testing.T) {
	t.Parallel()

	forPeople := []string{lore.ToolGetPolicy, lore.ToolInbox, lore.ToolSearch}
	forAgents := []string{lore.ToolGetPolicy, lore.ToolListQueue, lore.ToolSearch}
	tests := []struct {
		caller    who
		want      []string
		notListed string
	}{
		{caller: person(lore.Alice), want: forPeople, notListed: lore.ToolListQueue},
		{caller: who{issuer: issuerB, subject: lore.Alice}, want: forPeople, notListed: lore.ToolListQueue},
		{caller: agent(lore.AgentBoop), want: forAgents, notListed: lore.ToolInbox},
		// A catalog is per kind, not per agent: this agent's ceiling has
		// no queue, and it is still shown the tool. Calling it is denied,
		// which TestDeniedCallsNeverReachTheStore checks.
		{caller: agent(lore.AgentShop), want: forAgents, notListed: lore.ToolInbox},
	}
	for _, tt := range tests {
		t.Run(tt.caller.String(), func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			session := w.connect(t, tt.caller)
			listed, err := session.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatalf("ListTools() error = %v", err)
			}
			var got []string
			for _, tool := range listed.Tools {
				got = append(got, tool.Name)
				if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
					t.Errorf("tool %s is not marked read-only", tool.Name)
				}
				if slices.Contains(writeTools, tool.Name) {
					t.Errorf("the catalog lists %s, which writes", tool.Name)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("ListTools() = %v, want %v", got, tt.want)
			}

			// The other kind's tool is answered like a tool that does not
			// exist, and so is a write tool of Lore's design.
			_, unknown := call(t, session, "lore_no_such_tool", nil)
			if unknown == "" {
				t.Fatal("a tool that does not exist was served")
			}
			for _, tool := range append([]string{tt.notListed}, writeTools...) {
				_, refusal := call(t, session, tool, map[string]any{keyQueue: lore.QueueRenovate})
				want := strings.ReplaceAll(withoutReference(unknown), "lore_no_such_tool", tool)
				if withoutReference(refusal) != want {
					t.Errorf("CallTool(%s) = %q, want it refused like an unknown tool: %q", tool, refusal, want)
				}
			}
			if got := w.audit.last(t); got.Decision == mcpkit.DecisionAllow {
				t.Errorf("the last audited call was allowed: %+v", got)
			}
			if got := w.store.TotalReads(); got != 0 {
				t.Errorf("store reads = %d, want 0", got)
			}
		})
	}
}

// TestSearchIsScopedBeforeItIsCountedOrCut runs the same search for
// callers in two tenants, of two kinds and from two issuers. Each gets
// its own pull requests, and its own total whatever the page size: a
// total taken before the scope would be 7 for everybody.
func TestSearchIsScopedBeforeItIsCountedOrCut(t *testing.T) {
	t.Parallel()

	tests := []struct {
		caller who
		want   string
	}{
		{caller: person(lore.Alice), want: "acme/api#7 acme/web#1 acme/web#2 acme/web#4 acme/web#5"},
		{caller: person(lore.Bob), want: "globex/shop#1"},
		// The same subject string from another issuer is another person.
		{caller: who{issuer: issuerB, subject: lore.Alice}, want: "initech/portal#9"},
		// An agent sees its owners' repositories that Lore's App is
		// installed in: acme/api is acme's and has no installation.
		{caller: agent(lore.AgentBoop), want: "acme/web#1 acme/web#2 acme/web#4 acme/web#5"},
		{caller: agent(lore.AgentShop), want: "globex/shop#1"},
	}
	for _, tt := range tests {
		t.Run(tt.caller.String(), func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			session := w.connect(t, tt.caller)
			total := strings.Count(tt.want, "#")

			raw, refusal := call(t, session, lore.ToolSearch, map[string]any{keyQuery: "UPDATE"})
			if refusal != "" {
				t.Fatalf("CallTool(%s) was refused: %s", lore.ToolSearch, refusal)
			}
			if got := decode[threads](t, raw); names(got.Hits) != tt.want || got.Total != total {
				t.Errorf("search = %s of %d, want %s of %d", names(got.Hits), got.Total, tt.want, total)
			}

			raw, refusal = call(t, session, lore.ToolSearch, map[string]any{keyQuery: "update", keyLimit: 1})
			if refusal != "" {
				t.Fatalf("CallTool(%s, limit 1) was refused: %s", lore.ToolSearch, refusal)
			}
			first, _, _ := strings.Cut(tt.want, " ")
			if got := decode[threads](t, raw); names(got.Hits) != first || got.Total != total {
				t.Errorf("search with limit 1 = %s of %d, want %s of %d", names(got.Hits), got.Total, first, total)
			}

			if got, want := w.store.Reads(lore.OpSearch), 2; got != want {
				t.Errorf("search reads = %d, want %d", got, want)
			}
			if got := w.audit.last(t); got.Decision != mcpkit.DecisionAllow || got.PolicyRevision != lore.PolicyRevision {
				t.Errorf("audit = %s under %q, want it allowed under %q", got.Decision, got.PolicyRevision, lore.PolicyRevision)
			}
		})
	}
}

// TestInboxAndQueue checks the two tools that are each for one kind.
func TestInboxAndQueue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		caller    who
		tool      string
		arguments map[string]any
		want      string
		refused   bool
	}{
		{caller: person(lore.Alice), tool: lore.ToolInbox, want: "acme/api#7 acme/web#1"},
		{caller: person(lore.Bob), tool: lore.ToolInbox, want: "globex/shop#1"},
		{caller: who{issuer: issuerB, subject: lore.Alice}, tool: lore.ToolInbox},
		// Of the four open updates in acme/web, one was handed to a
		// person and one is not by a bot.
		{
			caller:    agent(lore.AgentBoop),
			tool:      lore.ToolListQueue,
			arguments: map[string]any{keyQueue: lore.QueueRenovate},
			want:      "acme/web#1 acme/web#4",
		},
		{caller: agent(lore.AgentBoop), tool: lore.ToolListQueue, arguments: map[string]any{keyQueue: "everything"}, refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.caller.String()+" "+tt.tool, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			raw, refusal := call(t, w.connect(t, tt.caller), tt.tool, tt.arguments)
			if (refusal != "") != tt.refused {
				t.Fatalf("CallTool(%s, %v) refusal = %q, want refused = %t", tt.tool, tt.arguments, refusal, tt.refused)
			}
			if tt.refused {
				return
			}
			got := decode[threads](t, raw)
			if names(got.Threads) != tt.want || got.Threads == nil {
				t.Errorf("%s = %s, want a list of %q", tt.tool, raw, tt.want)
			}
		})
	}
}

// TestPolicyFollowsTheTable asks what each caller could do to a pull
// request, row by row of the policy design's table, and then checks that
// asking changed nothing.
func TestPolicyFollowsTheTable(t *testing.T) {
	t.Parallel()

	const confirmDenied = "confirm:false:human_ui_only"
	tests := []struct {
		name   string
		caller who
		repo   string
		number int64
		// want is the three verdicts, or empty for a pull request the
		// caller is told does not exist.
		want         []string
		wantProposal string
	}{
		{
			name: "a person whose token may propose", caller: person(lore.Alice, lore.ScopeRead, lore.ScopePropose), repo: lore.RepoWeb, number: 1,
			want: []string{"propose:true:proposal_scope", confirmDenied, "execute:false:people_do_not_execute"}, wantProposal: "proposal-1",
		},
		{
			name: "a person whose token may only read", caller: person(lore.Alice), repo: lore.RepoWeb, number: 1,
			want: []string{"propose:false:no_proposal_scope", confirmDenied, "execute:false:people_do_not_execute"}, wantProposal: "proposal-1",
		},
		{
			name: "an agent and a confirmed proposal for the current head", caller: agent(lore.AgentBoop), repo: lore.RepoWeb, number: 1,
			want: []string{"propose:false:not_permitted", confirmDenied, "execute:true:policy_and_grant"}, wantProposal: "proposal-1",
		},
		{
			name: "an agent and a proposal for a head that moved", caller: agent(lore.AgentBoop), repo: lore.RepoWeb, number: 2,
			want: []string{"propose:false:not_permitted", confirmDenied, "execute:false:head_moved"}, wantProposal: "proposal-2",
		},
		{
			name: "an agent and a proposal nobody confirmed", caller: agent(lore.AgentBoop), repo: lore.RepoWeb, number: 3,
			want: []string{"propose:false:not_permitted", confirmDenied, "execute:false:not_confirmed"}, wantProposal: "proposal-3",
		},
		{
			name: "an agent and a proposal that expired", caller: agent(lore.AgentBoop), repo: lore.RepoWeb, number: 4,
			want: []string{"propose:false:not_permitted", confirmDenied, "execute:false:proposal_expired"}, wantProposal: "proposal-4",
		},
		{
			name: "an agent and no proposal", caller: agent(lore.AgentBoop), repo: lore.RepoWeb, number: 5,
			want: []string{"propose:false:not_permitted", confirmDenied, "execute:false:no_proposal"},
		},
		{
			name: "an agent that may propose and not approve", caller: agent(lore.AgentShop), repo: lore.RepoShop, number: 1,
			want: []string{"propose:true:explicitly_permitted", confirmDenied, "execute:false:not_permitted"},
		},
		{name: "an agent and a repository without its installation", caller: agent(lore.AgentBoop), repo: lore.RepoAPI, number: 7},
		{name: "an agent and another tenant's repository", caller: agent(lore.AgentBoop), repo: lore.RepoShop, number: 1},
		{name: "a person and a repository they may not see", caller: person(lore.Alice), repo: lore.RepoShop, number: 1},
		{name: "a pull request that does not exist", caller: person(lore.Alice), repo: lore.RepoWeb, number: 999},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			before := w.store.Proposals()
			session := w.connect(t, tt.caller)
			raw, refusal := call(t, session, lore.ToolGetPolicy, map[string]any{keyRepo: tt.repo, keyNumber: tt.number})

			if tt.want == nil {
				// Hidden and missing are the same answer.
				_, missing := call(t, session, lore.ToolGetPolicy, map[string]any{keyRepo: "nobody/nothing", keyNumber: 1})
				if refusal == "" || withoutReference(refusal) != withoutReference(missing) {
					t.Errorf("refusal = %q, want the answer for a pull request that does not exist: %q", refusal, missing)
				}
				if got := w.store.Reads(lore.OpProposal); got != 0 {
					t.Errorf("proposal reads = %d, want 0 for a pull request the caller may not see", got)
				}

				return
			}
			if refusal != "" {
				t.Fatalf("CallTool(%s, %s#%d) was refused: %s", lore.ToolGetPolicy, tt.repo, tt.number, refusal)
			}

			got := decode[policyAnswer](t, raw)
			var verdicts []string
			for _, v := range got.Verdicts {
				verdicts = append(verdicts, fmt.Sprintf("%s:%t:%s", v.Verb, v.Allowed, v.Reason))
			}
			if !slices.Equal(verdicts, tt.want) {
				t.Errorf("verdicts = %v, want %v", verdicts, tt.want)
			}
			if id := ""; got.Proposal != nil || tt.wantProposal != "" {
				if got.Proposal != nil {
					id = got.Proposal.ID
				}
				if id != tt.wantProposal {
					t.Errorf("proposal = %q, want %q (in %s)", id, tt.wantProposal, raw)
				}
			}

			// Asking is not doing: the proposals are as they were.
			if after := w.store.Proposals(); !slices.Equal(before, after) {
				t.Errorf("the proposals changed:\n before: %+v\n after:  %+v", before, after)
			}
		})
	}
}

// TestDeniedCallsNeverReachTheStore covers every way the policy denies a
// caller. Each is refused with the policy's reason and revision in the
// audit, and neither the index nor the proposals are read or changed.
func TestDeniedCallsNeverReachTheStore(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		caller who
		// before runs before the caller connects.
		before     func(*world)
		tool       string
		wantReason string
		wantKind   identity.Kind
	}{
		{
			name: "a grant that was revoked", caller: agent(lore.AgentBoop), before: func(w *world) { w.policy.Revoke(lore.GrantBoop) },
			tool: lore.ToolGetPolicy, wantReason: lore.ReasonGrantRevoked, wantKind: identity.KindService,
		},
		{
			name: "a grant that expired", caller: agent(lore.AgentBoop), before: func(w *world) { w.clock.Advance(lore.GrantLifetime) },
			tool: lore.ToolSearch, wantReason: lore.ReasonGrantExpired, wantKind: identity.KindService,
		},
		{
			name: "a service client the policy does not declare", caller: agent(lore.AgentUndeclared),
			tool: lore.ToolSearch, wantReason: lore.ReasonUnknownAgent, wantKind: identity.KindService,
		},
		{
			name: "a tool above the agent's ceiling", caller: agent(lore.AgentShop),
			tool: lore.ToolListQueue, wantReason: lore.ReasonAboveCeiling, wantKind: identity.KindService,
		},
		{
			name: "a person who never signed in to Lore", caller: person(lore.Carol),
			tool: lore.ToolSearch, wantReason: lore.ReasonUnknownUser, wantKind: identity.KindUser,
		},
		{
			name: "a known subject from the other issuer", caller: who{issuer: issuerB, subject: lore.Bob},
			tool: lore.ToolInbox, wantReason: lore.ReasonUnknownUser, wantKind: identity.KindUser,
		},
		{
			// A person is never matched to an agent, whatever they are
			// called.
			name: "a person whose subject is an agent's client ID", caller: person(lore.AgentBoop),
			tool: lore.ToolGetPolicy, wantReason: lore.ReasonUnknownUser, wantKind: identity.KindUser,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			proposals := w.store.Proposals()
			if tt.before != nil {
				tt.before(w)
			}
			arguments := map[string]any{keyQuery: "update", keyQueue: lore.QueueRenovate, keyRepo: lore.RepoWeb, keyNumber: 1}
			switch tt.tool {
			case lore.ToolSearch:
				arguments = map[string]any{keyQuery: "update"}
			case lore.ToolInbox:
				arguments = nil
			case lore.ToolListQueue:
				arguments = map[string]any{keyQueue: lore.QueueRenovate}
			case lore.ToolGetPolicy:
				arguments = map[string]any{keyRepo: lore.RepoWeb, keyNumber: 1}
			}

			_, refusal := call(t, w.connect(t, tt.caller), tt.tool, arguments)
			if refusal == "" {
				t.Fatalf("CallTool(%s) as %s was served, want it denied", tt.tool, tt.caller)
			}
			if strings.Contains(refusal, tt.wantReason) || strings.Contains(refusal, "acme") {
				t.Errorf("the refusal %q tells the caller the policy's reason or what it hides", refusal)
			}

			event := w.audit.last(t)
			if event.Decision != mcpkit.DecisionDeny || event.Outcome != mcpkit.OutcomeDenied || event.Reason != tt.wantReason {
				t.Errorf("audit = %s, %s, %q, want it denied for %q", event.Decision, event.Outcome, event.Reason, tt.wantReason)
			}
			if event.PolicyRevision != lore.PolicyRevision || event.Name != tt.tool {
				t.Errorf("audit names %q under %q, want %q under %q", event.Name, event.PolicyRevision, tt.tool, lore.PolicyRevision)
			}
			wantActor := mcpkit.Actor{
				Issuer: cmp(tt.caller.issuer, issuerA), Subject: tt.caller.subject, ClientID: cmp(tt.caller.client, personClient), Kind: tt.wantKind,
			}
			if event.Actor != wantActor {
				t.Errorf("audit actor = %+v, want %+v", event.Actor, wantActor)
			}

			if got := w.store.TotalReads(); got != 0 {
				t.Errorf("store reads = %d, want 0: a denied call must not reach the store", got)
			}
			if !slices.Equal(w.store.Proposals(), proposals) {
				t.Error("a denied call changed the proposals")
			}
		})
	}
}

// TestRevocationCountsOnAnOpenConnection is the verification design's
// row for Lore: a service that was approved before, whose grant is then
// revoked, is denied and writes nothing. The connection it already had
// does not outlive the grant.
func TestRevocationCountsOnAnOpenConnection(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	proposals := w.store.Proposals()
	session := w.connect(t, agent(lore.AgentBoop))
	arguments := map[string]any{keyRepo: lore.RepoWeb, keyNumber: 1}

	raw, refusal := call(t, session, lore.ToolGetPolicy, arguments)
	if refusal != "" {
		t.Fatalf("CallTool(%s) before the revocation was refused: %s", lore.ToolGetPolicy, refusal)
	}
	if got := decode[policyAnswer](t, raw); len(got.Verdicts) != 3 || !got.Verdicts[2].Allowed {
		t.Fatalf("policy before the revocation = %s, want the confirmed proposal executable", raw)
	}
	reads := w.store.TotalReads()

	w.policy.Revoke(lore.GrantBoop)

	for _, tool := range []string{lore.ToolGetPolicy, lore.ToolSearch, lore.ToolListQueue} {
		if _, refusal := call(
			t,
			session,
			tool,
			map[string]any{keyRepo: lore.RepoWeb, keyNumber: 1, keyQuery: "update", keyQueue: lore.QueueRenovate},
		); refusal == "" {
			t.Errorf("CallTool(%s) after the revocation was served", tool)
		}
		if got := w.audit.last(t); got.Reason != lore.ReasonGrantRevoked {
			t.Errorf("audit reason for %s = %q, want %q", tool, got.Reason, lore.ReasonGrantRevoked)
		}
	}
	if got := w.store.TotalReads(); got != reads {
		t.Errorf("store reads went from %d to %d after the revocation, want no more", reads, got)
	}
	if !slices.Equal(w.store.Proposals(), proposals) {
		t.Error("the proposals changed")
	}

	// The other agent's grant is its own.
	if _, refusal := call(t, w.connect(t, agent(lore.AgentShop)), lore.ToolSearch, map[string]any{keyQuery: "update"}); refusal != "" {
		t.Errorf("the other agent was refused after the revocation: %s", refusal)
	}
}

// TestPolicyAllowsNoWrite checks that the host's policy, like the
// runtime, refuses every effect but a read, for callers it serves
// otherwise.
func TestPolicyAllowsNoWrite(t *testing.T) {
	t.Parallel()

	policy := lore.SyntheticPolicy(issuerA, issuerB, epoch, func() time.Time { return epoch })
	callers := []identity.Principal{
		{Issuer: issuerA, Subject: lore.Alice, ClientID: personClient, Kind: identity.KindUser, Scopes: []string{lore.ScopeRead, lore.ScopePropose}},
		{Issuer: issuerA, Subject: lore.AgentBoop, ClientID: lore.AgentBoop, Kind: identity.KindService, Scopes: []string{lore.ScopeRead}},
	}
	for i := range callers {
		for _, effect := range []identity.Effect{mcpkit.EffectRead, "write", "destructive", ""} {
			got, err := policy.Decide(t.Context(), &identity.Request{
				Principal: callers[i], Tool: lore.ToolSearch, Permission: lore.PermissionThreads, Effect: effect,
			})
			if err != nil {
				t.Fatalf("Decide() error = %v", err)
			}
			if effect == mcpkit.EffectRead {
				if !got.Allowed {
					t.Errorf("Decide(%s, read) was denied for %q, want it allowed", callers[i].Subject, got.Reason)
				}

				continue
			}
			if got.Allowed || got.Reason != mcpkit.ReasonEffectNotAllowed {
				t.Errorf(
					"Decide(%s, %q) = %t, %q, want it denied for %q",
					callers[i].Subject,
					effect,
					got.Allowed,
					got.Reason,
					mcpkit.ReasonEffectNotAllowed,
				)
			}
		}
	}
}
