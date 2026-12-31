package lore

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
)

// The permissions the tools are registered with.
const (
	PermissionThreads = "threads.read"
	PermissionInbox   = "inbox.read"
	PermissionQueue   = "queue.read"
)

// The entries of an agent's ceiling. The first two let it use read tools.
// The others are writes Lore would perform for it: no tool here performs
// one, and they only decide what lore_get_policy answers.
const (
	ToolRead    = "read"
	ToolQueue   = "queue"
	ToolPropose = "propose"
	ToolApprove = "approve"
)

// The scopes of a person's token.
const (
	// ScopeRead is the scope every caller needs.
	ScopeRead = "lore:read"
	// ScopePropose lets a person's agent propose a write for the person
	// to confirm.
	ScopePropose = "lore:propose"
)

// The reasons a call is allowed or denied. They are a fixed set, safe to
// use as a metric label.
const (
	ReasonPersonScope  = "person_scope"
	ReasonAgentGrant   = "agent_grant"
	ReasonUnknownUser  = "unknown_user"
	ReasonNoScope      = "no_scope"
	ReasonUnknownAgent = "unknown_agent"
	ReasonGrantRevoked = "grant_revoked"
	ReasonGrantExpired = "grant_expired"
	ReasonAboveCeiling = "above_ceiling"
	// The three below are for a grant bound to a workload: the connection
	// proved none, proved another, or proved the right one with evidence
	// that has since run out.
	ReasonNoWorkload      = "no_workload"
	ReasonWrongWorkload   = "wrong_workload"
	ReasonWorkloadExpired = "workload_expired"
)

// Person is someone who has signed in to Lore. The issuer is part of who
// they are: the same subject from another issuer is another person.
type Person struct {
	Issuer  string
	Subject string
	// Login is their GitHub login.
	Login string
	// Repos are the repositories they may see.
	Repos []string
}

// Agent is a declared service agent: an OAuth client acting for itself.
type Agent struct {
	Issuer   string
	ClientID string
	// Owners are the owners whose repositories it works on.
	Owners []string
	// Tools is the most it may ever do. Policy can only narrow it.
	Tools []string
	// GrantID names the grant it runs under, and GrantExpires when that
	// grant ends.
	GrantID      string
	GrantExpires time.Time
	// Workload is the SPIFFE ID of the one workload the grant is good on.
	// When it is set, the agent's token is honored only on a connection
	// that workload was verified on: the same token anywhere else is
	// denied. When it is empty the grant is not bound to a workload.
	Workload string
}

// Caller is what the policy knows about a verified principal: what it
// may see, and the facts a decision about a write needs.
type Caller struct {
	Kind identity.Kind
	// Scope is the repositories the caller may see.
	Scope Scope
	// Login is a person's GitHub login. It is empty for an agent.
	Login string
	// Tools is an agent's ceiling. It is nil for a person.
	Tools []string
	// MayPropose is whether a person's token carries [ScopePropose].
	MayPropose bool
}

// Policy is the host's authorization: who may call which tool, and what
// each caller may see. It denies whatever it was not told to allow.
type Policy struct {
	revision  string
	now       func() time.Time
	installed []string

	mu      sync.Mutex
	people  map[[2]string]Person
	agents  map[[2]string]Agent
	revoked map[string]bool
}

var _ identity.Authorizer = (*Policy)(nil)

// NewPolicy returns a policy that knows nobody. Revision names the
// configuration it was built from, installed are the repositories Lore's
// own GitHub App is installed in, and now is the clock.
func NewPolicy(revision string, installed []string, now func() time.Time) *Policy {
	return &Policy{
		revision:  revision,
		now:       now,
		installed: slices.Clone(installed),
		people:    make(map[[2]string]Person),
		agents:    make(map[[2]string]Agent),
		revoked:   make(map[string]bool),
	}
}

// AddPeople adds or replaces people.
func (p *Policy) AddPeople(people ...Person) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for i := range people {
		p.people[[2]string{people[i].Issuer, people[i].Subject}] = people[i]
	}
}

// AddAgents adds or replaces agents.
func (p *Policy) AddAgents(agents ...Agent) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for i := range agents {
		p.agents[[2]string{agents[i].Issuer, agents[i].ClientID}] = agents[i]
	}
}

// Bind makes an agent's grant good on one workload only, named by its
// SPIFFE ID, in place of any workload it was bound to before. It reports
// whether that happened: an agent the policy does not know cannot be
// bound, and a grant cannot be unbound by binding it to nothing. The next
// call counts, on a new connection or on one already open.
func (p *Policy) Bind(issuer, clientID, spiffeID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	key := [2]string{issuer, clientID}
	agent, known := p.agents[key]
	if !known || spiffeID == "" {
		return false
	}
	agent.Workload = spiffeID
	p.agents[key] = agent

	return true
}

// Revoke ends a grant now. The next call under it is denied, on a new
// connection or on one already open.
func (p *Policy) Revoke(grantID string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.revoked[grantID] = true
}

// Decide implements identity.Authorizer. It answers whether the caller
// may use the tool at all. It cannot answer for one repository, because
// the runtime does not know which a tool call is about: what a caller
// sees through a tool is the handler's to apply, with [Policy.Caller].
func (p *Policy) Decide(_ context.Context, req *identity.Request) (identity.Decision, error) {
	decision := identity.Decision{PolicyRevision: p.revision}
	if req.Effect != mcpkit.EffectRead {
		decision.Reason = mcpkit.ReasonEffectNotAllowed

		return decision, nil
	}

	caller, reason := p.resolve(&req.Principal)
	switch {
	case reason != "":
		decision.Reason = reason
	case caller.Kind == identity.KindUser:
		// The one scope a person's token needs grants every read tool.
		decision.Allowed, decision.Reason = true, ReasonPersonScope
	case !slices.Contains(caller.Tools, ceilingFor(req.Permission)):
		decision.Reason = ReasonAboveCeiling
	default:
		decision.Allowed, decision.Reason = true, ReasonAgentGrant
	}

	return decision, nil
}

// unproven returns why the workload verified on a connection does not
// satisfy a grant bound to one, or "" when it does or the grant is not
// bound. The match is exact: a grant names one workload, not a prefix or
// a trust domain. Nothing but what the verifier put on the principal is
// considered.
func unproven(bound string, seen *identity.VerifiedWorkload, now time.Time) string {
	switch {
	case bound == "":
		return ""
	case seen == nil:
		return ReasonNoWorkload
	case seen.SPIFFEID != bound:
		return ReasonWrongWorkload
	case !now.Before(seen.NotAfter):
		// The verifier refuses an expired certificate before a request
		// gets here. This holds if a host wires one that does not.
		return ReasonWorkloadExpired
	}

	return ""
}

// ceilingFor returns the entry of an agent's ceiling that a permission
// needs.
func ceilingFor(permission string) string {
	if permission == PermissionQueue {
		return ToolQueue
	}

	return ToolRead
}

// Caller returns what the policy knows about a principal. It reports
// false for anyone [Policy.Decide] would deny, and the zero Caller it
// returns then sees nothing.
func (p *Policy) Caller(principal *identity.Principal) (Caller, bool) {
	caller, reason := p.resolve(principal)

	return caller, reason == ""
}

// resolve is the one place a principal is matched to what the policy was
// told. Decide and Caller both go through it, so the gate and the
// handler cannot disagree. A reason means the principal is denied.
func (p *Policy) resolve(principal *identity.Principal) (Caller, string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	switch principal.Kind {
	case identity.KindUser:
		// A person is looked up by subject and never as an agent, so a
		// subject that reads like a client ID gains nothing by it.
		person, known := p.people[[2]string{principal.Issuer, principal.Subject}]
		switch {
		case !known:
			return Caller{}, ReasonUnknownUser
		case !principal.HasScope(ScopeRead):
			return Caller{}, ReasonNoScope
		}

		return Caller{
			Kind:       identity.KindUser,
			Scope:      slices.Clone(person.Repos),
			Login:      person.Login,
			MayPropose: principal.HasScope(ScopePropose),
		}, ""
	case identity.KindService:
		agent, known := p.agents[[2]string{principal.Issuer, principal.ClientID}]
		switch {
		case !known:
			return Caller{}, ReasonUnknownAgent
		case p.revoked[agent.GrantID]:
			return Caller{}, ReasonGrantRevoked
		case !p.now().Before(agent.GrantExpires):
			return Caller{}, ReasonGrantExpired
		}
		if reason := unproven(agent.Workload, principal.Workload, p.now()); reason != "" {
			return Caller{}, reason
		}

		// An agent sees the repositories of its owners that Lore's own
		// App is installed in, and no others.
		var scope Scope
		for _, repo := range p.installed {
			if owner, _, _ := strings.Cut(repo, "/"); slices.Contains(agent.Owners, owner) {
				scope = append(scope, repo)
			}
		}

		return Caller{Kind: identity.KindService, Scope: scope, Tools: slices.Clone(agent.Tools)}, ""
	default:
		return Caller{}, mcpkit.ReasonInvalidPrincipal
	}
}
