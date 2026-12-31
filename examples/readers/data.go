package readers

// The synthetic callers. Each is a subject at the shared issuer.
const (
	// ReaderA belongs to repository alpha at Docs.
	ReaderA = "reader-a"
	// ReaderB belongs to repository beta at Docs.
	ReaderB = "reader-b"
	// AuditorA belongs to repository alpha at Guardian.
	AuditorA = "auditor-a"
	// AuditorB belongs to repositories beta and gamma at Guardian.
	AuditorB = "auditor-b"
)

// The synthetic repositories.
const (
	repoAlpha = "alpha"
	repoBeta  = "beta"
	repoGamma = "gamma"
)

// SyntheticData returns stores filled with made-up documents and controls
// for callers issued by issuerURL.
//
// Across all repositories there are 10 passing and 3 failing controls. No
// caller belongs to all of them, so a summary with those totals means the
// scoping failed.
func SyntheticData(issuerURL string) (*DocStore, *ControlStore) {
	at := func(subject string) Reader { return Reader{Issuer: issuerURL, Subject: subject} }

	docs := NewDocStore(
		Membership{
			at(ReaderA): {repoAlpha},
			at(ReaderB): {repoBeta},
		},
		Document{
			Repo:  repoAlpha,
			ID:    "runbook",
			Title: "Alpha runbook",
			Text:  "# Alpha runbook\n\nRestart the alpha service one node at a time.\n",
		},
		Document{
			Repo:  repoBeta,
			ID:    "design",
			Title: "Beta design",
			Text:  "# Beta design\n\nBeta keeps orders in a single table.\n",
		},
	)

	controls := NewControlStore(
		Membership{
			at(AuditorA): {repoAlpha},
			at(AuditorB): {repoBeta, repoGamma},
		},
		Controls{Repo: repoAlpha, Passing: 3, Failing: []string{"branch-protection"}},
		Controls{Repo: repoBeta, Passing: 2, Failing: []string{"codeowners", "secret-scanning"}},
		Controls{Repo: repoGamma, Passing: 5},
	)

	return docs, controls
}
