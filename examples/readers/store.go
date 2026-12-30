package readers

import (
	"context"
	"slices"
	"sync"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
)

// Reader identifies who is reading. A subject is unique only within its
// issuer, so both are part of the key.
type Reader struct {
	Issuer  string
	Subject string
}

// readerFrom returns the verified caller of the request in ctx.
func readerFrom(ctx context.Context) (Reader, bool) {
	principal, ok := identity.FromContext(ctx)
	if !ok {
		return Reader{}, false
	}

	return Reader{Issuer: principal.Issuer, Subject: principal.Subject}, true
}

// Membership records which repositories each reader may see.
type Membership map[Reader][]string

func (m Membership) allows(reader Reader, repo string) bool {
	return slices.Contains(m[reader], repo)
}

// readCounter counts reads per reader. A test uses it to prove that a
// rejected call never reached storage.
type readCounter struct {
	mu    sync.Mutex
	reads map[Reader]int64
}

func (c *readCounter) add(reader Reader) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.reads == nil {
		c.reads = make(map[Reader]int64)
	}
	c.reads[reader]++
}

// Reads returns how many times the store has been asked for anything.
func (c *readCounter) Reads() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	var total int64
	for _, n := range c.reads {
		total += n
	}

	return total
}

// ReadsBy returns how many times the store has been asked for anything on
// behalf of reader, whether or not the read found something.
func (c *readCounter) ReadsBy(reader Reader) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.reads[reader]
}

// Document is one synthetic document.
type Document struct {
	Repo  string `json:"repo"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// DocStore is an in-memory document service that scopes every read to the
// repositories the reader belongs to.
type DocStore struct {
	readCounter

	members Membership
	docs    map[string]Document

	mu       sync.Mutex
	paused   chan struct{}
	failures map[string]error
}

// NewDocStore returns a store holding docs, readable as members allows.
func NewDocStore(members Membership, docs ...Document) *DocStore {
	store := &DocStore{members: members, docs: make(map[string]Document, len(docs))}
	for _, doc := range docs {
		store.docs[doc.Repo+"/"+doc.ID] = doc
	}

	return store
}

// Document returns one document. A document in a repository the reader
// does not belong to is reported exactly like one that does not exist.
func (s *DocStore) Document(ctx context.Context, reader Reader, repo, id string) (Document, error) {
	s.add(reader)

	s.mu.Lock()
	paused := s.paused
	failure := s.failures[repo+"/"+id]
	s.mu.Unlock()

	if paused != nil {
		select {
		case <-paused:
		case <-ctx.Done():
			return Document{}, ctx.Err()
		}
	}

	doc, found := s.docs[repo+"/"+id]
	if !found || !s.members.allows(reader, repo) {
		return Document{}, mcpkit.ErrNotFound
	}
	if failure != nil {
		return Document{}, failure
	}

	return doc, nil
}

// Pause makes every later read wait, as a slow backend would, until resume
// is called or the read's context ends. It exists to demonstrate
// cancellation.
func (s *DocStore) Pause() (resume func()) {
	paused := make(chan struct{})

	s.mu.Lock()
	s.paused = paused
	s.mu.Unlock()

	return sync.OnceFunc(func() {
		s.mu.Lock()
		s.paused = nil
		s.mu.Unlock()
		close(paused)
	})
}

// Fail makes reads of one document return err, as a broken backend would.
// It exists to demonstrate that a backend's error text stays on the server.
func (s *DocStore) Fail(repo, id string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.failures == nil {
		s.failures = make(map[string]error)
	}
	s.failures[repo+"/"+id] = err
}

// Controls is the compliance state of one repository.
type Controls struct {
	Repo    string
	Passing int
	// Failing names each control that is not met.
	Failing []string
}

// Summary is the compliance state of the repositories a reader may see.
type Summary struct {
	Repositories []string `json:"repositories"`
	Passing      int      `json:"passing"`
	Failing      int      `json:"failing"`
}

// Findings are the failing controls of one repository.
type Findings struct {
	Repository string   `json:"repository"`
	Controls   []string `json:"controls"`
}

// ControlStore is an in-memory compliance service with the same scoping
// rule as [DocStore].
type ControlStore struct {
	readCounter

	members  Membership
	controls []Controls
}

// NewControlStore returns a store holding controls, readable as members
// allows.
func NewControlStore(members Membership, controls ...Controls) *ControlStore {
	return &ControlStore{members: members, controls: controls}
}

// Summary totals the controls of the repositories the reader belongs to.
// Repositories the reader does not belong to contribute nothing.
func (s *ControlStore) Summary(_ context.Context, reader Reader) Summary {
	s.add(reader)

	summary := Summary{Repositories: []string{}}
	for _, c := range s.controls {
		if !s.members.allows(reader, c.Repo) {
			continue
		}
		summary.Repositories = append(summary.Repositories, c.Repo)
		summary.Passing += c.Passing
		summary.Failing += len(c.Failing)
	}

	return summary
}

// Findings returns the failing controls of one repository. A repository
// the reader does not belong to is reported exactly like one that does not
// exist.
func (s *ControlStore) Findings(_ context.Context, reader Reader, repo string) (Findings, error) {
	s.add(reader)

	for _, c := range s.controls {
		if c.Repo == repo && s.members.allows(reader, repo) {
			return Findings{Repository: repo, Controls: slices.Clone(c.Failing)}, nil
		}
	}

	return Findings{}, mcpkit.ErrNotFound
}
