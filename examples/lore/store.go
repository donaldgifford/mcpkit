package lore

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The reads a Store counts.
const (
	OpSearch   = "search"
	OpInbox    = "inbox"
	OpQueue    = "queue"
	OpThread   = "thread"
	OpProposal = "proposal"
)

// The states of a pull request the fixture uses.
const (
	StateOpen   = "open"
	StateMerged = "merged"
)

// Thread is one pull request as Lore indexes it.
type Thread struct {
	// Repo is "owner/name".
	Repo   string
	Number int64
	Title  string
	Author string
	State  string
	Labels []string
	// HeadSHA is the head commit now. A proposal names the head it was
	// made for, and is stale once this has moved.
	HeadSHA string
	// ReviewRequested are the people asked to review it.
	ReviewRequested []string
}

// Proposal is a write somebody asked for and nobody has performed. The
// fields are the ones the policy design says a proposal persists.
type Proposal struct {
	ID string
	// ActorIssuer and ActorSubject are who proposed it.
	ActorIssuer  string
	ActorSubject string
	Repo         string
	Number       int64
	// HeadSHA is the exact head the proposal is for.
	HeadSHA string
	// Action is what was proposed, such as "approve".
	Action    string
	Rationale string
	ExpiresAt time.Time
	// Confirmed is set by a person in Lore's own UI, never through MCP.
	Confirmed      bool
	IdempotencyKey string
}

// Scope is the repositories one caller may see. Every read of the store
// takes one and applies it before anything is counted or cut to a page.
type Scope []string

func (s Scope) has(repo string) bool { return slices.Contains(s, repo) }

// Store is an in-memory stand-in for Lore's index and its proposal
// store. It has no method that writes: threads and proposals are put in
// when it is built, and the fixture only reads them. Every read is
// counted, so a test can tell a refused call that reached the store from
// one that did not.
type Store struct {
	mu        sync.Mutex
	threads   []Thread
	proposals []Proposal
	reads     map[string]int
}

// NewStore returns a store holding threads and proposals.
func NewStore(threads []Thread, proposals []Proposal) *Store {
	s := &Store{threads: slices.Clone(threads), proposals: slices.Clone(proposals), reads: make(map[string]int)}
	slices.SortFunc(s.threads, func(a, b Thread) int {
		return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Number, b.Number))
	})

	return s
}

// Reads returns how many times an operation reached the store.
func (s *Store) Reads(operation string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.reads[operation]
}

// TotalReads returns how many reads of any kind reached the store.
func (s *Store) TotalReads() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	total := 0
	for _, n := range s.reads {
		total += n
	}

	return total
}

// Proposals returns a copy of every proposal, for a test to compare
// before and after.
func (s *Store) Proposals() []Proposal {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.proposals)
}

// scoped returns the threads in scope that keep accepts, in the store's
// order. The caller holds s.mu.
func (s *Store) scoped(scope Scope, keep func(*Thread) bool) []Thread {
	var out []Thread
	for i := range s.threads {
		if t := &s.threads[i]; scope.has(t.Repo) && keep(t) {
			out = append(out, *t)
		}
	}

	return out
}

// search returns the first limit threads in scope whose title contains
// query, and how many there are in all. The count is of what the caller
// may see: the scope is applied first, so neither the page nor the total
// says anything about a thread outside it.
func (s *Store) search(scope Scope, query string, limit int) (hits []Thread, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.reads[OpSearch]++
	query = strings.ToLower(query)
	matched := s.scoped(scope, func(t *Thread) bool { return strings.Contains(strings.ToLower(t.Title), query) })

	return matched[:min(limit, len(matched))], len(matched)
}

// inbox returns the open threads in scope that login was asked to review.
func (s *Store) inbox(scope Scope, login string) []Thread {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.reads[OpInbox]++

	return s.scoped(scope, func(t *Thread) bool { return t.State == StateOpen && slices.Contains(t.ReviewRequested, login) })
}

// queue returns the open threads in scope by one of authors that do not
// carry the label without.
func (s *Store) queue(scope Scope, authors []string, without string) []Thread {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.reads[OpQueue]++

	return s.scoped(scope, func(t *Thread) bool {
		return t.State == StateOpen && slices.Contains(authors, t.Author) && !slices.Contains(t.Labels, without)
	})
}

// thread returns one thread. It reports false both for a thread that
// does not exist and for one outside scope, so the two cannot be told
// apart.
func (s *Store) thread(scope Scope, repo string, number int64) (Thread, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.reads[OpThread]++
	found := s.scoped(scope, func(t *Thread) bool { return t.Repo == repo && t.Number == number })
	if len(found) != 1 {
		return Thread{}, false
	}

	return found[0], true
}

// proposal returns the proposal for a thread, if there is one. The
// caller has already been shown the thread.
func (s *Store) proposal(repo string, number int64) (Proposal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.reads[OpProposal]++
	for i := range s.proposals {
		if p := &s.proposals[i]; p.Repo == repo && p.Number == number {
			return *p, true
		}
	}

	return Proposal{}, false
}
