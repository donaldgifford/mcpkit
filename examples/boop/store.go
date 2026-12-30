package boop

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/donaldgifford/mcpkit/examples/boop/internal/boopapi"
)

// The operations a Store counts.
const (
	OpFindings = "findings"
	OpSecurity = "security"
)

// The values of the contract's open enums that the fixture uses.
const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityLow      = "low"
	SeverityUnknown  = "unknown"

	StateOpen     = "open"
	StateResolved = "resolved"

	BucketOpenPR        = "fixed-by-open-pr"
	BucketWaitingUpdate = "fixed-by-waiting-update"
	BucketNotProposed   = "fix-not-proposed"
	BucketNoFix         = "no-fix"
)

// defaultLimit is the page size the contract gives a list with no limit.
const defaultLimit = 50

// topFindings is how many findings a security bucket lists.
const topFindings = 5

var (
	// errNotVisible is the answer both for something that does not exist
	// and for something the caller may not see.
	errNotVisible = errors.New("boop: not found")
	// errCursor is the answer to a cursor that was not issued for the
	// filters it came back with.
	errCursor = errors.New("boop: the cursor does not belong to these filters")
)

// Caller is who a read is for. The issuer is part of the identity: the
// same subject from another issuer is another caller.
type Caller struct {
	Issuer  string
	Subject string
}

// Repository is one repository Boop watches.
type Repository struct {
	ID    int64
	Owner string
	// ComputedAt is nil until the repository's findings were put in
	// buckets.
	ComputedAt *time.Time
	DBVersion  string
}

// Store is an in-memory stand-in for Boop's read path. It takes and
// returns Boop's own generated models. Every read is scoped to the owners
// its caller was granted, and every read is counted, so a test can tell a
// refused call that reached the store from one that did not.
type Store struct {
	mu       sync.Mutex
	repos    map[int64]Repository
	findings []boopapi.Finding
	grants   map[Caller][]string
	calls    map[string]int
	callers  []Caller
	lookups  []int64
	queries  []boopapi.ListFindingsParams
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{
		repos:  make(map[int64]Repository),
		grants: make(map[Caller][]string),
		calls:  make(map[string]int),
	}
}

// AddRepositories adds or replaces repositories.
func (s *Store) AddRepositories(repos ...Repository) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range repos {
		s.repos[repos[i].ID] = repos[i]
	}
}

// AddFindings adds findings. A finding belongs to the repository its
// RepoId names; one with none is tied to no repository.
func (s *Store) AddFindings(findings ...boopapi.Finding) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.findings = append(s.findings, findings...)
}

// Grant lets caller see the repositories of owners.
func (s *Store) Grant(caller Caller, owners ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.grants[caller] = append(s.grants[caller], owners...)
}

// Calls returns how many times an operation reached the store.
func (s *Store) Calls(operation string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.calls[operation]
}

// Callers returns who each read was for, in order.
func (s *Store) Callers() []Caller {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.callers)
}

// Lookups returns the repository ids that were asked for, in order.
func (s *Store) Lookups() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.lookups)
}

// Queries returns the filters of each findings read, in order.
func (s *Store) Queries() []boopapi.ListFindingsParams {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.queries)
}

// count records one read. The caller holds s.mu.
func (s *Store) count(operation string, caller Caller) {
	s.calls[operation]++
	s.callers = append(s.callers, caller)
}

// seesOwner reports whether caller was granted owner. Owners compare
// without regard to case, as the contract says. The caller holds s.mu.
func (s *Store) seesOwner(caller Caller, owner string) bool {
	return slices.ContainsFunc(s.grants[caller], func(granted string) bool { return strings.EqualFold(granted, owner) })
}

// visible returns the repository with this id if caller may see it. The
// caller holds s.mu.
func (s *Store) visible(caller Caller, id int64) (Repository, bool) {
	repo, exists := s.repos[id]
	if !exists || !s.seesOwner(caller, repo.Owner) {
		return Repository{}, false
	}

	return repo, true
}

// listFindings returns one page of the findings caller may see that match
// the filters, most severe first.
func (s *Store) listFindings(caller Caller, params *boopapi.ListFindingsParams) (boopapi.FindingList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.count(OpFindings, caller)
	s.queries = append(s.queries, *params)

	// Naming an owner or a repository the caller cannot see is the same
	// as naming one that does not exist.
	if params.Owner != nil && !s.seesOwner(caller, *params.Owner) {
		return boopapi.FindingList{}, errNotVisible
	}
	if params.Repo != nil {
		if _, ok := s.visible(caller, *params.Repo); !ok {
			return boopapi.FindingList{}, errNotVisible
		}
	}
	offset, err := offsetOf(params)
	if err != nil {
		return boopapi.FindingList{}, err
	}

	matched := make([]boopapi.Finding, 0, len(s.findings))
	for i := range s.findings {
		f := &s.findings[i]
		// A finding tied to no repository is listed to operators only,
		// and the fixture has none.
		if f.RepoId == nil {
			continue
		}
		if _, ok := s.visible(caller, *f.RepoId); ok && matches(params, f) {
			matched = append(matched, *f)
		}
	}
	slices.SortFunc(matched, mostSevereFirst)

	limit := defaultLimit
	if params.Limit != nil {
		limit = *params.Limit
	}
	page := boopapi.FindingList{Items: []boopapi.Finding{}}
	if offset < len(matched) {
		end := min(offset+limit, len(matched))
		page.Items = matched[offset:end]
		if end < len(matched) {
			next := cursorFor(params, end)
			page.NextCursor = &next
		}
	}

	return page, nil
}

// matches reports whether a finding passes every filter that was given.
func matches(p *boopapi.ListFindingsParams, f *boopapi.Finding) bool {
	// Asking for the findings tied to no repository leaves none of these.
	// A package filter with no version is compared with the finding's
	// package without its version.
	return !given(p.Unattached) && is(p.Kev, &f.Kev) && among(p.Source, f.Sources) && (is(p.Purl, f.Purl) || is(p.Purl, f.PurlBase)) &&
		fold(p.Owner, f.Owner) && is(p.Repo, f.RepoId) && is(p.Kind, &f.Kind) && is(p.Severity, &f.Severity) &&
		is(p.State, &f.State) && is(p.Advisory, f.AdvisoryId) && is(p.FixState, &f.FixState) && is(p.Bucket, f.Bucket)
}

// is reports whether a filter that was given equals a value that is
// there. A filter that was not given passes everything.
func is[T comparable](want, got *T) bool {
	return want == nil || (got != nil && *got == *want)
}

// fold is [is] for an owner, which compares without regard to case.
func fold(want, got *string) bool {
	return want == nil || (got != nil && strings.EqualFold(*want, *got))
}

// among reports whether a filter that was given is one of the values.
func among(want *string, got []string) bool {
	return want == nil || slices.Contains(got, *want)
}

// given reports whether a flag was given and is true.
func given(flag *bool) bool {
	return flag != nil && *flag
}

// rank orders the contract's severities. An unknown one sorts last.
func rank(severity string) int {
	return slices.Index([]string{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}, severity)
}

func mostSevereFirst(a, b boopapi.Finding) int { //nolint:gocritic // the signature slices.SortFunc wants
	return cmp.Or(cmp.Compare(rank(b.Severity), rank(a.Severity)), cmp.Compare(a.Id, b.Id))
}

// cursorFor returns the cursor of the page that starts at offset. It
// carries a digest of the filters, so that it is refused with others.
func cursorFor(p *boopapi.ListFindingsParams, offset int) string {
	return strconv.Itoa(offset) + "." + digest(p)
}

// offsetOf returns where the page a cursor names starts: zero with no
// cursor.
func offsetOf(p *boopapi.ListFindingsParams) (int, error) {
	if p.Cursor == nil {
		return 0, nil
	}
	at, filters, found := strings.Cut(*p.Cursor, ".")
	offset, err := strconv.Atoi(at)
	if !found || err != nil || offset < 0 || filters != digest(p) {
		return 0, errCursor
	}

	return offset, nil
}

// digest identifies a set of filters, leaving out the two that say which
// page is wanted.
func digest(p *boopapi.ListFindingsParams) string {
	filters := *p
	filters.Cursor, filters.Limit = nil, nil

	h := fnv.New64a()
	// Neither encoding these fields nor writing to a hash can fail.
	raw, _ := json.Marshal(&filters) //nolint:errcheck,errchkjson // see above
	_, _ = h.Write(raw)

	return fmt.Sprintf("%016x", h.Sum64())
}

// security returns a repository's open findings in the four buckets. It
// reports false both for a repository that does not exist and for one
// caller may not see, so the two cannot be told apart.
func (s *Store) security(caller Caller, id int64) (boopapi.RepositorySecurity, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.count(OpSecurity, caller)
	s.lookups = append(s.lookups, id)

	repo, ok := s.visible(caller, id)
	if !ok {
		return boopapi.RepositorySecurity{}, false
	}

	out := boopapi.RepositorySecurity{RepoId: repo.ID, ComputedAt: repo.ComputedAt}
	if repo.DBVersion != "" {
		out.DbVersion = &repo.DBVersion
	}
	for _, name := range []string{BucketOpenPR, BucketWaitingUpdate, BucketNotProposed, BucketNoFix} {
		bucket := boopapi.SecurityBucket{Bucket: name, Top: []boopapi.Finding{}}
		advisories := make(map[string]string)
		for i := range s.findings {
			f := &s.findings[i]
			if !is(&id, f.RepoId) || f.State != StateOpen || !is(&name, f.Bucket) {
				continue
			}
			bucket.Top = append(bucket.Top, *f)
			if f.AdvisoryId != nil {
				advisories[*f.AdvisoryId] = f.Severity
			}
		}
		slices.SortFunc(bucket.Top, mostSevereFirst)
		bucket.Top = bucket.Top[:min(len(bucket.Top), topFindings)]
		bucket.Counts = countsOf(advisories)
		out.Buckets = append(out.Buckets, bucket)
	}

	return out, true
}

// countsOf counts distinct advisories by the severity each was given.
func countsOf(advisories map[string]string) boopapi.EffectCounts {
	counts := boopapi.EffectCounts{Total: len(advisories)}
	for _, severity := range advisories {
		switch severity {
		case SeverityCritical:
			counts.Critical++
		case SeverityHigh:
			counts.High++
		case SeverityMedium:
			counts.Medium++
		case SeverityLow:
			counts.Low++
		default:
			counts.Unknown++
		}
	}

	return counts
}
