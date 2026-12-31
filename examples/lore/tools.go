package lore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
)

// The tools. The names are the ones Lore's gateway design gives them.
const (
	ToolSearch    = "lore_search"
	ToolInbox     = "lore_list_inbox"
	ToolListQueue = "lore_list_queue"
	ToolGetPolicy = "lore_get_policy"
)

// QueueRenovate is the one triage queue the fixture defines: open pull
// requests by a Renovate bot that nobody has handed to a person.
const QueueRenovate = "renovate-open"

const (
	defaultHits = 20
	maxHits     = 50

	labelNeedsHuman = "needs-human-review"
)

// renovateBots are the authors whose pull requests the queue lists.
var renovateBots = []string{"boop-bot[bot]", "renovate[bot]"}

// ThreadHit is a pull request as a tool returns it.
type ThreadHit struct {
	Repo   string   `json:"repo"   jsonschema:"The repository, as owner/name."`
	Number int64    `json:"number" jsonschema:"The pull request number."`
	Title  string   `json:"title"`
	Author string   `json:"author"`
	State  string   `json:"state"  jsonschema:"open or merged."`
	Labels []string `json:"labels"`
}

// SearchInput is the input of lore_search.
type SearchInput struct {
	Query string `json:"query"           jsonschema:"Words to look for in pull request titles."`
	Limit *int   `json:"limit,omitempty" jsonschema:"The most hits to return. At least 1. At most 50. Default: 20."`
}

// SearchOutput is the output of lore_search.
type SearchOutput struct {
	Hits  []ThreadHit `json:"hits"`
	Total int         `json:"total" jsonschema:"How many pull requests the caller may see match, whatever the limit."`
}

// ThreadsOutput is the output of lore_list_inbox and lore_list_queue.
type ThreadsOutput struct {
	Threads []ThreadHit `json:"threads"`
}

// QueueInput is the input of lore_list_queue.
type QueueInput struct {
	Queue string `json:"queue" jsonschema:"The name of a triage queue."`
}

// PolicyInput is the input of lore_get_policy.
type PolicyInput struct {
	Repo   string `json:"repo"   jsonschema:"The repository, as owner/name."`
	Number int64  `json:"number" jsonschema:"The pull request number."`
}

// PolicyVerdict is one verb of a lore_get_policy answer.
type PolicyVerdict struct {
	Verb    string `json:"verb"    jsonschema:"propose, confirm or execute."`
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"  jsonschema:"A short code saying why."`
}

// ProposalView is the proposal a lore_get_policy answer was made with.
type ProposalView struct {
	ID        string    `json:"id"`
	Action    string    `json:"action"`
	HeadSHA   string    `json:"head_sha"   jsonschema:"The head commit the proposal is for."`
	Confirmed bool      `json:"confirmed"`
	ExpiresAt time.Time `json:"expires_at"`
}

// PolicyOutput is the output of lore_get_policy.
type PolicyOutput struct {
	Repo     string          `json:"repo"`
	Number   int64           `json:"number"`
	HeadSHA  string          `json:"head_sha"           jsonschema:"The head commit the pull request has now."`
	Verdicts []PolicyVerdict `json:"verdicts"`
	Proposal *ProposalView   `json:"proposal,omitempty" jsonschema:"The proposal for this pull request, when there is one."`
}

// tools holds what the handlers read.
type tools struct {
	store  *Store
	policy *Policy
	now    func() time.Time
}

// errNoCaller means a call arrived that the policy does not allow, which
// the runtime does not let through. The handlers refuse anyway.
var errNoCaller = errors.New("lore: the caller is not allowed")

// caller returns what the policy knows about who is calling. It is asked
// on every call, so a grant revoked a moment ago already counts.
func (t *tools) caller(ctx context.Context) (Caller, error) {
	principal, ok := identity.FromContext(ctx)
	if !ok {
		return Caller{}, errNoCaller
	}
	caller, ok := t.policy.Caller(&principal)
	if !ok {
		return Caller{}, errNoCaller
	}

	return caller, nil
}

// register adds the tools to a registry. The two list tools are each for
// one kind of caller, which is what gives a person's agent and a service
// agent different catalogs. Every tool is a read: the runtime accepts no
// other effect, so Lore's proposing tool and its write tools are not
// here.
func (t *tools) register(r *mcpkit.Registry) error {
	read := func(name, description, permission string, kinds ...identity.Kind) *mcpkit.Tool {
		return &mcpkit.Tool{
			Name: name, Description: description, Permission: permission,
			Effect: mcpkit.EffectRead, ClosedWorld: true, Kinds: kinds,
		}
	}

	return errors.Join(
		mcpkit.AddTool(r, read(ToolSearch, "Search the pull requests you may see by title.", PermissionThreads), t.search),
		mcpkit.AddTool(r, read(ToolInbox, "List the open pull requests you were asked to review.", PermissionInbox, identity.KindUser), t.inbox),
		mcpkit.AddTool(r, read(ToolListQueue, "List a named triage queue.", PermissionQueue, identity.KindService), t.queue),
		mcpkit.AddTool(r, read(ToolGetPolicy,
			"Say which writes policy would allow you on one pull request now, and why not. Nothing is written.", PermissionThreads), t.getPolicy),
	)
}

func (t *tools) search(ctx context.Context, input SearchInput) (SearchOutput, error) {
	limit := defaultHits
	if input.Limit != nil {
		limit = *input.Limit
	}
	if limit < 1 || limit > maxHits {
		return SearchOutput{}, mcpkit.Invalid(fmt.Sprintf("limit must be between 1 and %d", maxHits))
	}
	caller, err := t.caller(ctx)
	if err != nil {
		return SearchOutput{}, err
	}

	hits, total := t.store.search(caller.Scope, input.Query, limit)

	return SearchOutput{Hits: hitsFrom(hits), Total: total}, nil
}

func (t *tools) inbox(ctx context.Context, _ struct{}) (ThreadsOutput, error) {
	caller, err := t.caller(ctx)
	if err != nil {
		return ThreadsOutput{}, err
	}

	return ThreadsOutput{Threads: hitsFrom(t.store.inbox(caller.Scope, caller.Login))}, nil
}

func (t *tools) queue(ctx context.Context, input QueueInput) (ThreadsOutput, error) {
	caller, err := t.caller(ctx)
	if err != nil {
		return ThreadsOutput{}, err
	}
	if input.Queue != QueueRenovate {
		return ThreadsOutput{}, mcpkit.ErrNotFound
	}

	return ThreadsOutput{Threads: hitsFrom(t.store.queue(caller.Scope, renovateBots, labelNeedsHuman))}, nil
}

func (t *tools) getPolicy(ctx context.Context, input PolicyInput) (PolicyOutput, error) {
	caller, err := t.caller(ctx)
	if err != nil {
		return PolicyOutput{}, err
	}

	thread, visible := t.store.thread(caller.Scope, input.Repo, input.Number)
	if !visible {
		// The same answer for a pull request that is not there and one
		// the caller may not see.
		return PolicyOutput{}, mcpkit.ErrNotFound
	}
	out := PolicyOutput{Repo: thread.Repo, Number: thread.Number, HeadSHA: thread.HeadSHA}

	var proposal *Proposal
	if found, ok := t.store.proposal(thread.Repo, thread.Number); ok {
		proposal = &found
		out.Proposal = &ProposalView{
			ID: found.ID, Action: found.Action, HeadSHA: found.HeadSHA, Confirmed: found.Confirmed, ExpiresAt: found.ExpiresAt,
		}
	}
	for _, v := range verdicts(&caller, &thread, proposal, t.now()) {
		out.Verdicts = append(out.Verdicts, PolicyVerdict(v))
	}

	return out, nil
}

// hitsFrom maps threads to what a tool returns. A list with nothing in
// it is sent empty, never as null.
func hitsFrom(threads []Thread) []ThreadHit {
	out := make([]ThreadHit, 0, len(threads))
	for i := range threads {
		t := &threads[i]
		labels := t.Labels
		if labels == nil {
			labels = []string{}
		}
		out = append(out, ThreadHit{Repo: t.Repo, Number: t.Number, Title: t.Title, Author: t.Author, State: t.State, Labels: labels})
	}

	return out
}
