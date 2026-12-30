package guardian

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

// The operations a Fleet counts.
const (
	OpSummary  = "summary"
	OpControls = "controls"
)

// The posture buckets the fixture uses.
const (
	BucketCompliant    = "compliant"
	BucketNonCompliant = "non_compliant"
)

// Caller is who a read is for. The issuer is part of the identity: the
// same subject from another issuer is another caller.
type Caller struct {
	Issuer  string
	Subject string
}

// Repository is one repository and its control assignments.
type Repository struct {
	ID   int64
	Org  string
	Name string
	// ParkReason is empty for an active repository.
	ParkReason string
	Controls   []Control
}

// Control is one control assigned to a repository, with its result.
type Control struct {
	Slug        string
	Version     int64
	Bucket      string
	RuleID      string
	Evidence    map[string]any
	EvaluatedAt time.Time
	// Proposed is the change a remediation would make, or nil.
	Proposed *Change
}

// Change is one proposed change to a repository setting.
type Change struct {
	Key    string
	Before any
	After  any
}

// Totals is a caller's fleet summary.
type Totals struct {
	Tracked         int64
	Parked          map[string]int64
	Compliant       int64
	NonCompliant    int64
	ControlsFailing int64
	Backlog         int64
	// LastEvaluated is the zero time when nothing was evaluated.
	LastEvaluated time.Time
}

// Fleet is an in-memory stand-in for Repo Guardian's store. Every read is
// scoped to the organizations its caller was granted, and every read is
// counted, so a test can tell a refused call that reached the store from
// one that did not.
type Fleet struct {
	mu      sync.Mutex
	repos   map[int64]Repository
	grants  map[Caller][]string
	calls   map[string]int
	callers []Caller
	lookups []int64
}

// NewFleet returns an empty fleet.
func NewFleet() *Fleet {
	return &Fleet{
		repos:  make(map[int64]Repository),
		grants: make(map[Caller][]string),
		calls:  make(map[string]int),
	}
}

// Add adds or replaces repositories.
func (f *Fleet) Add(repos ...Repository) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for i := range repos {
		f.repos[repos[i].ID] = repos[i]
	}
}

// Grant lets caller see the repositories of orgs.
func (f *Fleet) Grant(caller Caller, orgs ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.grants[caller] = append(f.grants[caller], orgs...)
}

// Calls returns how many times an operation reached the fleet.
func (f *Fleet) Calls(operation string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls[operation]
}

// Callers returns who each read was for, in order.
func (f *Fleet) Callers() []Caller {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.callers)
}

// Lookups returns the repository ids that were asked for, in order.
func (f *Fleet) Lookups() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.lookups)
}

// count records one read. The caller holds f.mu.
func (f *Fleet) count(operation string, caller Caller) {
	f.calls[operation]++
	f.callers = append(f.callers, caller)
}

// sees reports whether caller may see repo. The caller holds f.mu.
func (f *Fleet) sees(caller Caller, repo *Repository) bool {
	return slices.Contains(f.grants[caller], repo.Org)
}

// totals summarizes the repositories caller may see.
func (f *Fleet) totals(caller Caller) Totals {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.count(OpSummary, caller)

	t := Totals{Parked: make(map[string]int64)}
	failing := make(map[string]struct{})
	for id := range f.repos {
		repo := f.repos[id]
		if !f.sees(caller, &repo) {
			continue
		}
		if repo.ParkReason != "" {
			t.Parked[repo.ParkReason]++

			continue
		}
		t.Tracked++
		for i := range repo.Controls {
			c := &repo.Controls[i]
			if c.EvaluatedAt.After(t.LastEvaluated) {
				t.LastEvaluated = c.EvaluatedAt
			}
			if c.Bucket == BucketCompliant {
				t.Compliant++

				continue
			}
			t.NonCompliant++
			failing[c.Slug] = struct{}{}
			if c.Proposed != nil {
				t.Backlog++
			}
		}
	}
	t.ControlsFailing = int64(len(failing))

	return t
}

// repository returns a repository with its controls ordered by slug. It
// reports false both for a repository that does not exist and for one
// caller may not see, so the two cannot be told apart.
func (f *Fleet) repository(caller Caller, id int64) (Repository, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.count(OpControls, caller)
	f.lookups = append(f.lookups, id)

	repo, exists := f.repos[id]
	if !exists || !f.sees(caller, &repo) {
		return Repository{}, false
	}
	repo.Controls = slices.Clone(repo.Controls)
	slices.SortFunc(repo.Controls, func(a, b Control) int { return cmp.Compare(a.Slug, b.Slug) })

	return repo, true
}
