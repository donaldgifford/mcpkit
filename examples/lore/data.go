package lore

import "time"

// The synthetic people. Alice exists at both issuers, as two people.
const (
	Alice = "alice"
	Bob   = "bob"
	// Carol is known to the issuer and never signed in to Lore.
	Carol = "carol"
)

// The synthetic service clients.
const (
	// AgentBoop works on acme's repositories and may approve.
	AgentBoop = "boop-triage"
	// AgentShop works on globex's and may propose. Its ceiling has no
	// queue.
	AgentShop = "shop-triage"
	// AgentUndeclared is a service client the policy was told nothing
	// about.
	AgentUndeclared = "ci-bot"

	// GrantBoop is the grant AgentBoop runs under.
	GrantBoop = "grant-boop-triage"
	grantShop = "grant-shop-triage"
)

// PolicyRevision names the synthetic policy.
const PolicyRevision = "lored.hcl@3"

// GrantLifetime is how long after the start the agents' grants end.
const GrantLifetime = 24 * time.Hour

// The synthetic repositories.
const (
	RepoWeb    = "acme/web"
	RepoAPI    = "acme/api"
	RepoShop   = "globex/shop"
	RepoPortal = "initech/portal"
)

const (
	botBoop    = "boop-bot[bot]"
	loginAlice = "alice-gh"

	actionApprove = "approve"

	// titleLeftPad is the same update in three repositories.
	titleLeftPad = "Update left-pad to 1.0.1"
)

// SyntheticStore returns a few pull requests in four repositories and
// four proposals, each in a different state at start.
func SyntheticStore(issuer string, start time.Time) *Store {
	week := start.Add(7 * 24 * time.Hour)
	proposal := func(id string, number int64, head string, confirmed bool, expires time.Time) Proposal {
		return Proposal{
			ID: id, ActorIssuer: issuer, ActorSubject: Alice, Repo: RepoWeb, Number: number, HeadSHA: head, Action: actionApprove,
			Rationale: "a patch update with passing checks", ExpiresAt: expires, Confirmed: confirmed, IdempotencyKey: id + "-key",
		}
	}

	return NewStore(
		[]Thread{
			{
				Repo:            RepoWeb,
				Number:          1,
				Title:           titleLeftPad,
				Author:          botBoop,
				State:           StateOpen,
				HeadSHA:         "aaa111",
				ReviewRequested: []string{loginAlice},
			},
			{
				Repo:    RepoWeb,
				Number:  2,
				Title:   "Update yaml to 2.2.0",
				Author:  botBoop,
				State:   StateOpen,
				HeadSHA: "bbb222",
				Labels:  []string{labelNeedsHuman},
			},
			{Repo: RepoWeb, Number: 3, Title: "Fix the login redirect", Author: loginAlice, State: StateOpen, HeadSHA: "ccc333"},
			{Repo: RepoWeb, Number: 4, Title: "Update tar to 6.2.1", Author: botBoop, State: StateOpen, HeadSHA: "ddd444"},
			{Repo: RepoWeb, Number: 5, Title: "Update ms to 2.1.3", Author: botBoop, State: StateMerged, HeadSHA: "eee555"},
			{
				Repo:            RepoAPI,
				Number:          7,
				Title:           "Update grpc to 1.80.0",
				Author:          botBoop,
				State:           StateOpen,
				HeadSHA:         "fff666",
				ReviewRequested: []string{loginAlice},
			},
			{
				Repo:            RepoShop,
				Number:          1,
				Title:           titleLeftPad,
				Author:          botBoop,
				State:           StateOpen,
				HeadSHA:         "abc123",
				ReviewRequested: []string{"bob-gh"},
			},
			{Repo: RepoPortal, Number: 9, Title: titleLeftPad, Author: "renovate[bot]", State: StateOpen, HeadSHA: "def456"},
		},
		[]Proposal{
			// Confirmed, for the head the pull request still has.
			proposal("proposal-1", 1, "aaa111", true, week),
			// Confirmed, and the head has moved since.
			proposal("proposal-2", 2, "bbb000", true, week),
			// Waiting for a person.
			proposal("proposal-3", 3, "ccc333", false, week),
			// Confirmed, and expired an hour before the start.
			proposal("proposal-4", 4, "ddd444", true, start.Add(-time.Hour)),
		},
	)
}

// SyntheticPolicy returns the policy for the synthetic store. Alice at
// issuer sees acme, Bob sees globex, and the Alice of otherIssuer is
// somebody else, who sees initech. Lore's App is installed in one
// repository of acme and one of globex, so each agent sees one.
func SyntheticPolicy(issuer, otherIssuer string, start time.Time, now func() time.Time) *Policy {
	p := NewPolicy(PolicyRevision, []string{RepoWeb, RepoShop}, now)
	p.AddPeople(
		Person{Issuer: issuer, Subject: Alice, Login: loginAlice, Repos: []string{RepoWeb, RepoAPI}},
		Person{Issuer: issuer, Subject: Bob, Login: "bob-gh", Repos: []string{RepoShop}},
		Person{Issuer: otherIssuer, Subject: Alice, Login: "alice-initech", Repos: []string{RepoPortal}},
	)
	expires := start.Add(GrantLifetime)
	p.AddAgents(
		Agent{
			Issuer: issuer, ClientID: AgentBoop, Owners: []string{"acme"},
			Tools: []string{ToolRead, ToolQueue, ToolApprove}, GrantID: GrantBoop, GrantExpires: expires,
		},
		Agent{
			Issuer: issuer, ClientID: AgentShop, Owners: []string{"globex"},
			Tools: []string{ToolRead, ToolPropose}, GrantID: grantShop, GrantExpires: expires,
		},
	)

	return p
}
