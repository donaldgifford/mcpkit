package doczshape

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// The errors the host's read code returns, in Docz's wording. A hidden
// repository, one the caller may not read and one that does not exist are
// all errRepoNotFound.
var (
	errRepoNotFound      = errors.New("repo not found")
	errDocNotFound       = errors.New("document not found")
	errTypeNotFound      = errors.New("type not found")
	errPageNotFound      = errors.New("page not found")
	errIndexNotFound     = errors.New("index not found")
	errChangelogNotFound = errors.New("changelog not found")
	errSearchUnavailable = errors.New("search unavailable")
	errInternal          = errors.New("internal error")
)

// The document types the synthetic repositories use.
const (
	kindRFC  = "rfc"
	kindADR  = "adr"
	kindImpl = "impl"
)

// The two page paths answered from the repository itself.
const (
	pageIndex     = "index"
	pageChangelog = "changelog"
)

// Store is the host's data and the read code over it. Every read takes the
// caller's subject and answers only from repositories that caller may
// read. It is safe for concurrent use.
type Store struct {
	mu        sync.Mutex
	repos     []repository
	searchOff bool
	failing   bool
	reads     int
}

type repository struct {
	owner, name   string
	defaultBranch string
	docsDir       string
	sha           string
	hidden        bool
	// readers are the token subjects that may read the repository.
	readers   []string
	types     []TypeDTO
	docs      []document
	pages     []page
	index     string
	changelog string
}

type document struct {
	id, kind, title, status, author, created, path, markdown string
	phases                                                   []Phase
	questions                                                []string
}

type page struct {
	path, title, markdown string
}

func (r *repository) label() string { return r.owner + "/" + r.name }

// SetSearch turns the search backend on or off. Off is how the host runs
// with no search service configured.
func (s *Store) SetSearch(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.searchOff = !on
}

// Fail makes every read fail as if the database were down.
func (s *Store) Fail(failing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.failing = failing
}

// Reads returns how many reads reached the store.
func (s *Store) Reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.reads
}

// begin counts one read and returns the lock's release. Every read holds
// the lock for its whole length, so a result is a consistent view.
func (s *Store) begin() (release func(), err error) {
	s.mu.Lock()
	s.reads++
	if s.failing {
		s.mu.Unlock()

		return nil, errInternal
	}

	return s.mu.Unlock, nil
}

// repo returns the repository called label when caller may read it. The
// caller holds s.mu.
func (s *Store) repo(caller, label string) (*repository, error) {
	owner, name, ok := strings.Cut(label, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, errRepoNotFound
	}
	for i := range s.repos {
		r := &s.repos[i]
		if r.owner != owner || r.name != name {
			continue
		}
		if r.hidden || !slices.Contains(r.readers, caller) {
			return nil, errRepoNotFound
		}

		return r, nil
	}

	return nil, errRepoNotFound
}

// resolveType returns the canonical name of a type given its name or ID
// prefix.
func (r *repository) resolveType(token string) (string, bool) {
	for i := range r.types {
		if strings.EqualFold(token, r.types[i].Name) || strings.EqualFold(token, r.types[i].IDPrefix) {
			return r.types[i].Name, true
		}
	}

	return "", false
}

// document resolves a document ID the way Docz does: the type from the
// ID's prefix, then the document, which must be of that type. The caller
// holds s.mu.
func (s *Store) document(caller, label, id string) (*repository, *document, error) {
	r, err := s.repo(caller, label)
	if err != nil {
		return nil, nil, err
	}
	prefix, _, ok := strings.Cut(id, "-")
	if !ok || prefix == "" {
		return nil, nil, errTypeNotFound
	}
	canonical, ok := r.resolveType(prefix)
	if !ok {
		return nil, nil, errTypeNotFound
	}
	for i := range r.docs {
		if r.docs[i].id == id && r.docs[i].kind == canonical {
			return r, &r.docs[i], nil
		}
	}

	return nil, nil, errDocNotFound
}

func (s *Store) listRepos(caller string) (ListReposOut, error) {
	release, err := s.begin()
	if err != nil {
		return ListReposOut{}, err
	}
	defer release()

	out := ListReposOut{Repos: []RepoEntry{}}
	var text strings.Builder
	for i := range s.repos {
		r := &s.repos[i]
		if r.hidden || !slices.Contains(r.readers, caller) {
			continue
		}
		names := make([]string, len(r.types))
		for j := range r.types {
			names[j] = r.types[j].Name
		}
		out.Repos = append(out.Repos, RepoEntry{
			Repo:          r.label(),
			DefaultBranch: r.defaultBranch,
			DocsDir:       r.docsDir,
			LastSyncedSHA: r.sha,
			Types:         slices.Clone(r.types),
		})
		fmt.Fprintf(&text, "%s (types: %s)\n", r.label(), strings.Join(names, ", "))
	}
	if len(out.Repos) == 0 {
		text.WriteString("no repositories\n")
	}
	out.text = text.String()

	return out, nil
}

func (s *Store) listDocs(caller string, in ListDocsIn) (ListDocsOut, error) {
	release, err := s.begin()
	if err != nil {
		return ListDocsOut{}, err
	}
	defer release()

	r, err := s.repo(caller, in.Repo)
	if err != nil {
		return ListDocsOut{}, err
	}
	var kind string
	if in.Type != "" {
		canonical, ok := r.resolveType(in.Type)
		if !ok {
			return ListDocsOut{}, errTypeNotFound
		}
		kind = canonical
	}

	out := ListDocsOut{Docs: []DocumentDTO{}}
	var text strings.Builder
	for i := range r.docs {
		d := &r.docs[i]
		if kind != "" && d.kind != kind {
			continue
		}
		if in.Status != "" && !strings.EqualFold(d.status, in.Status) {
			continue
		}
		out.Docs = append(out.Docs, summarize(r, d))
		fmt.Fprintf(&text, "%s %s [%s]\n", d.id, d.title, d.status)
	}
	if len(out.Docs) == 0 {
		text.WriteString("no documents\n")
	}
	out.text = text.String()

	return out, nil
}

func (s *Store) getDoc(caller string, in DocIn) (DocOut, error) {
	release, err := s.begin()
	if err != nil {
		return DocOut{}, err
	}
	defer release()

	r, d, err := s.document(caller, in.Repo, in.ID)
	if err != nil {
		return DocOut{}, err
	}

	return DocOut{DocumentDTO: summarize(r, d), Markdown: d.markdown, Fields: fieldsOf(d)}, nil
}

func (s *Store) implProgress(caller string, in DocIn) (ProgressOut, error) {
	release, err := s.begin()
	if err != nil {
		return ProgressOut{}, err
	}
	defer release()

	r, d, err := s.document(caller, in.Repo, in.ID)
	if err != nil {
		return ProgressOut{}, err
	}
	if d.phases == nil {
		// Only an implementation plan has phases.
		return ProgressOut{}, errDocNotFound
	}

	out := ProgressOut{
		Repo: r.label(), DocID: d.id, Title: d.title,
		Phases:        slices.Clone(d.phases),
		OpenQuestions: append([]string{}, d.questions...),
	}
	for i := range d.phases {
		out.Done += d.phases[i].Done
		out.Total += d.phases[i].Total
	}

	return out, nil
}

func (s *Store) getPage(caller string, in PageIn) (PageOut, error) {
	release, err := s.begin()
	if err != nil {
		return PageOut{}, err
	}
	defer release()

	r, err := s.repo(caller, in.Repo)
	if err != nil {
		return PageOut{}, err
	}
	switch in.Path {
	case pageIndex:
		if r.index == "" {
			return PageOut{}, errIndexNotFound
		}

		return PageOut{Repo: r.label(), Path: pageIndex, Title: "Index", Markdown: r.index, GitSHA: r.sha}, nil
	case pageChangelog:
		if r.changelog == "" {
			return PageOut{}, errChangelogNotFound
		}

		return PageOut{Repo: r.label(), Path: pageChangelog, Title: "Changelog", Markdown: r.changelog, GitSHA: r.sha}, nil
	}
	for i := range r.pages {
		if r.pages[i].path == in.Path {
			p := &r.pages[i]

			return PageOut{Repo: r.label(), Path: p.path, Title: p.title, Markdown: p.markdown, GitSHA: r.sha}, nil
		}
	}

	return PageOut{}, errPageNotFound
}

func (s *Store) searchDocs(caller string, in *SearchIn) (SearchOut, error) {
	release, err := s.begin()
	if err != nil {
		// Docz reports a failed search as the search being unavailable.
		return SearchOut{}, errSearchUnavailable
	}
	defer release()

	if s.searchOff {
		return SearchOut{}, errSearchUnavailable
	}

	out := SearchOut{Hits: []Hit{}}
	query := strings.ToLower(in.Query)
	for i := range s.repos {
		r := &s.repos[i]
		// The caller's readable set is the filter, so a hit never crosses
		// the authorization boundary.
		if r.hidden || !slices.Contains(r.readers, caller) || (in.Repo != "" && in.Repo != r.label()) {
			continue
		}
		for j := range r.docs {
			if d := &r.docs[j]; d.matches(query, in) {
				out.Hits = append(out.Hits, Hit{Repo: r.label(), DocID: d.id, Title: d.title, Snippet: firstLine(d.markdown)})
			}
		}
	}
	out.EstimatedTotal = len(out.Hits)
	if in.Limit > 0 && int64(len(out.Hits)) > in.Limit {
		out.Hits = out.Hits[:in.Limit]
	}

	var text strings.Builder
	fmt.Fprintf(&text, "%d hits\n", out.EstimatedTotal)
	for i := range out.Hits {
		h := &out.Hits[i]
		fmt.Fprintf(&text, "%s %s %s: %s\n", h.Repo, h.DocID, h.Title, h.Snippet)
	}
	out.text = text.String()

	return out, nil
}

// matches reports whether the document contains the lower-case query and
// passes the search's filters.
func (d *document) matches(query string, in *SearchIn) bool {
	if !strings.Contains(strings.ToLower(d.title+" "+d.markdown), query) {
		return false
	}
	if in.Type != "" && in.Type != d.kind {
		return false
	}

	return in.Status == "" || strings.EqualFold(in.Status, d.status)
}

// readDocument returns the two representations of a document resource:
// its markdown and its typed fields as JSON. Every failure is the same
// errDocNotFound, as Docz tells them apart no more than its REST API does.
func (s *Store) readDocument(caller, uri string) (markdown, fields string, err error) {
	release, err := s.begin()
	if err != nil {
		return "", "", errDocNotFound
	}
	defer release()

	owner, name, kind, id, ok := parseResourceURI(uri)
	if !ok {
		return "", "", errDocNotFound
	}
	r, d, err := s.document(caller, owner+"/"+name, id)
	if err != nil {
		return "", "", errDocNotFound
	}
	// A document is reachable under its own type's URI and no other.
	if canonical, known := r.resolveType(kind); !known || canonical != d.kind {
		return "", "", errDocNotFound
	}
	encoded, err := json.Marshal(fieldsOf(d))
	if err != nil {
		return "", "", errDocNotFound
	}

	return d.markdown, string(encoded), nil
}

// parseResourceURI splits docz://owner/name/type/id. Every part is
// required.
func parseResourceURI(uri string) (owner, name, kind, id string, ok bool) {
	rest, found := strings.CutPrefix(uri, resourceScheme)
	if !found {
		return "", "", "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 4 || slices.Contains(parts, "") {
		return "", "", "", "", false
	}

	return parts[0], parts[1], parts[2], parts[3], true
}

func summarize(r *repository, d *document) DocumentDTO {
	return DocumentDTO{
		Repo: r.label(), DocID: d.id, Type: d.kind, Title: d.title, Status: d.status,
		Author: d.author, Created: d.created, Path: d.path, GitSHA: r.sha,
	}
}

func fieldsOf(d *document) Fields {
	return Fields{Kind: d.kind, Status: d.status, Sections: strings.Count(d.markdown, "\n## ")}
}

func firstLine(markdown string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(markdown), "\n")

	return strings.TrimLeft(line, "# ")
}
