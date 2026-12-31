package doczshape

import "strconv"

// The tool inputs. The field names, required fields and descriptions are
// Docz's.

// ListDocsIn is list_docs's input.
type ListDocsIn struct {
	Repo   string `json:"repo"             jsonschema:"the repository as owner/name"`
	Type   string `json:"type,omitempty"   jsonschema:"a document type by name, id prefix, or alias; every type when omitted"`
	Status string `json:"status,omitempty" jsonschema:"keep only documents with this status"`
}

// DocIn is get_doc's and get_impl_progress's input.
type DocIn struct {
	Repo string `json:"repo" jsonschema:"the repository as owner/name"`
	ID   string `json:"id"   jsonschema:"the document id from its frontmatter, such as IMPL-0018"`
}

// SearchIn is search_docs's input.
type SearchIn struct {
	Query  string `json:"query"            jsonschema:"the search terms"`
	Repo   string `json:"repo,omitempty"   jsonschema:"keep hits from this repository (owner/name)"`
	Type   string `json:"type,omitempty"   jsonschema:"keep hits of this document type"`
	Status string `json:"status,omitempty" jsonschema:"keep hits with this status"`
	Author string `json:"author,omitempty" jsonschema:"keep hits by this author"`
	Source string `json:"source,omitempty" jsonschema:"doc for documents, page for published pages"`
	Limit  int64  `json:"limit,omitempty"  jsonschema:"at most this many hits"`
}

// PageIn is get_page's input.
type PageIn struct {
	Repo string `json:"repo" jsonschema:"the repository as owner/name"`
	Path string `json:"path" jsonschema:"index, changelog, or a published page's path"`
}

// The tool outputs. The top-level field names are Docz's. The nested
// shapes are simplified: Docz's were not traced (INV-0002).

// TypeDTO is one document type of a repository.
type TypeDTO struct {
	Name     string `json:"name"`
	IDPrefix string `json:"id_prefix"`
	Dir      string `json:"dir"`
}

// RepoEntry is one list_repos entry.
type RepoEntry struct {
	Repo          string    `json:"repo"`
	DefaultBranch string    `json:"default_branch"`
	DocsDir       string    `json:"docs_dir"`
	LastSyncedSHA string    `json:"last_synced_sha"`
	Types         []TypeDTO `json:"types"`
}

// ListReposOut is list_repos's output.
type ListReposOut struct {
	Repos []RepoEntry `json:"repos"`

	text string
}

// DocumentDTO is a document without its text.
type DocumentDTO struct {
	Repo    string `json:"repo"`
	DocID   string `json:"doc_id"`
	Type    string `json:"type"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Author  string `json:"author"`
	Created string `json:"created"`
	Path    string `json:"path"`
	GitSHA  string `json:"git_sha"`
}

// ListDocsOut is list_docs's output.
type ListDocsOut struct {
	Docs []DocumentDTO `json:"docs"`

	text string
}

// Fields is the typed parse of a document.
type Fields struct {
	Kind     string `json:"kind"`
	Status   string `json:"status"`
	Sections int    `json:"sections"`
}

// DocOut is get_doc's output.
type DocOut struct {
	DocumentDTO

	Markdown string `json:"markdown"`
	Fields   Fields `json:"fields"`
}

// PageOut is get_page's output.
type PageOut struct {
	Repo     string `json:"repo"`
	Path     string `json:"path"`
	Title    string `json:"title"`
	Markdown string `json:"markdown"`
	GitSHA   string `json:"git_sha"`
}

// Hit is one search result.
type Hit struct {
	Repo    string `json:"repo"`
	DocID   string `json:"doc_id"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
}

// SearchOut is search_docs's output.
type SearchOut struct {
	Hits           []Hit `json:"hits"`
	EstimatedTotal int   `json:"estimated_total"`

	text string
}

// Phase is one phase of an implementation plan.
type Phase struct {
	Title string `json:"title"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

// ProgressOut is get_impl_progress's output.
type ProgressOut struct {
	Repo          string   `json:"repo"`
	DocID         string   `json:"doc_id"`
	Title         string   `json:"title"`
	Done          int      `json:"done"`
	Total         int      `json:"total"`
	Phases        []Phase  `json:"phases"`
	OpenQuestions []string `json:"open_questions"`
}

// Each output supplies the text block sent beside its structured content,
// as Docz's tools do. The SDK-direct handler builds the block from this
// method; mcpkit calls it through mcpkit.ResultTexter.

// ResultText lists the repositories, one per line.
func (o ListReposOut) ResultText() string { return o.text }

// ResultText lists the documents, one per line.
func (o ListDocsOut) ResultText() string { return o.text }

// ResultText is the document's markdown.
func (o DocOut) ResultText() string { return o.Markdown } //nolint:gocritic // a value receiver so the value type implements ResultTexter

// ResultText is the page's markdown.
func (o PageOut) ResultText() string { return o.Markdown } //nolint:gocritic // see DocOut.ResultText

// ResultText lists the hits, one per line.
func (o SearchOut) ResultText() string { return o.text }

// ResultText is the plan's progress in one line.
func (o ProgressOut) ResultText() string { //nolint:gocritic // see DocOut.ResultText
	return o.DocID + ": " + strconv.Itoa(o.Done) + " of " + strconv.Itoa(o.Total) + " tasks done\n"
}
