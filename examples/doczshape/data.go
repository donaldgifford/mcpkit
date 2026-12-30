package doczshape

// The token subjects of the synthetic callers.
const (
	// Alice reads the handbook and the bare repository.
	Alice = "user:github:alice"
	// Bob reads only the private repository.
	Bob = "user:github:bob"
)

// SyntheticStore returns a store holding made-up repositories:
//
//   - acme/handbook, which Alice reads: three document types, an RFC, an
//     ADR and an implementation plan, one published page, an index and a
//     changelog.
//   - acme/private, which only Bob reads.
//   - acme/archived, which Alice could read but is hidden.
//   - acme/bare, which Alice reads and which has no index or changelog.
func SyntheticStore() *Store {
	const (
		owner    = "acme"
		firstRFC = "RFC-0001"
		alice    = "Alice Example"
		docsDir  = "docs"
		branch   = "main"
	)
	types := []TypeDTO{
		{Name: kindRFC, IDPrefix: "RFC", Dir: kindRFC},
		{Name: kindADR, IDPrefix: "ADR", Dir: kindADR},
		{Name: kindImpl, IDPrefix: "IMPL", Dir: kindImpl},
	}

	return &Store{repos: []repository{
		{
			owner: owner, name: "handbook", defaultBranch: branch, docsDir: docsDir,
			sha: "1111111111111111111111111111111111111111", readers: []string{Alice}, types: types,
			docs: []document{
				{
					id:       firstRFC,
					kind:     kindRFC,
					title:    "Adopt a paved road",
					status:   "Accepted",
					author:   alice,
					created:  "2026-01-05",
					path:     "docs/rfc/0001-adopt-a-paved-road.md",
					markdown: "# RFC-0001: Adopt a paved road\n\n## Summary\n\nOne supported way to ship a service.\n\n## Motivation\n\nFewer one-off pipelines.\n",
				},
				{
					id: "ADR-0001", kind: kindADR, title: "Use one deploy tool", status: "Proposed",
					author: alice, created: "2026-01-12", path: "docs/adr/0001-use-one-deploy-tool.md",
					markdown: "# ADR-0001: Use one deploy tool\n\n## Decision\n\nThe paved road deploys with one tool.\n",
				},
				{
					id: "IMPL-0001", kind: kindImpl, title: "Paved road rollout", status: "In Progress",
					author: alice, created: "2026-02-02", path: "docs/impl/0001-paved-road-rollout.md",
					markdown:  "# IMPL-0001: Paved road rollout\n\n## Phase 1\n\nPilot with two teams.\n\n## Phase 2\n\nEveryone else.\n",
					phases:    []Phase{{Title: "Phase 1: Pilot", Done: 3, Total: 3}, {Title: "Phase 2: Rollout", Done: 1, Total: 4}},
					questions: []string{"Who owns the migration guide?"},
				},
			},
			pages:     []page{{path: "guides/setup", title: "Setup", markdown: "# Setup\n\nInstall the paved road CLI.\n"}},
			index:     "# Acme handbook\n\nStart with RFC-0001.\n",
			changelog: "# Changelog\n\n- Added RFC-0001.\n",
		},
		{
			owner: owner, name: "private", defaultBranch: branch, docsDir: docsDir,
			sha: "2222222222222222222222222222222222222222", readers: []string{Bob}, types: types,
			docs: []document{{
				id: firstRFC, kind: kindRFC, title: "Acquire a paved road vendor", status: "Draft",
				author: "Bob Example", created: "2026-03-01", path: "docs/rfc/0001-acquire-a-vendor.md",
				markdown: "# RFC-0001: Acquire a paved road vendor\n\n## Summary\n\nNot for wide circulation.\n",
			}},
		},
		{
			owner: owner, name: "archived", defaultBranch: branch, docsDir: docsDir,
			sha: "3333333333333333333333333333333333333333", readers: []string{Alice}, types: types, hidden: true,
			docs: []document{{
				id: firstRFC, kind: kindRFC, title: "An archived paved road", status: "Superseded",
				author: alice, created: "2025-06-01", path: "docs/rfc/0001-archived.md",
				markdown: "# RFC-0001: An archived paved road\n",
			}},
		},
		{
			owner: owner, name: "bare", defaultBranch: "trunk", docsDir: "documentation",
			sha: "4444444444444444444444444444444444444444", readers: []string{Alice}, types: types[:1],
		},
	}}
}
