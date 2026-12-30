package guardian

import "time"

// The synthetic repositories. LargeID does not fit a float64 exactly,
// which is how the fixture shows that a 64-bit id survives the trip.
const (
	HandbookID int64 = 101
	LargeID    int64 = 1<<53 + 1
	SiteID     int64 = 201
	ShopID     int64 = 202
)

// The synthetic callers.
const (
	Alice = "alice"
	Bob   = "bob"
	// Carol is known to the issuer and was granted nothing.
	Carol = "carol"
)

// Names the synthetic data repeats.
const (
	evidenceKind         = "evidence_kind"
	evidenceVersion      = "evidence_version"
	slugBranchProtection = "branch-protection"
	ruleBranchProtected  = "branch.protected"
)

// SyntheticFleet returns a small fleet in two organizations. Alice sees
// acme and Bob sees globex, so each gets a different answer to the same
// question.
func SyntheticFleet(issuerURL string) *Fleet {
	evaluated := time.Date(2026, 12, 29, 8, 30, 0, 0, time.UTC)

	f := NewFleet()
	f.Grant(Caller{Issuer: issuerURL, Subject: Alice}, "acme")
	f.Grant(Caller{Issuer: issuerURL, Subject: Bob}, "globex")
	f.Add(
		Repository{
			ID: HandbookID, Org: "acme", Name: "handbook",
			Controls: []Control{
				{
					Slug: "codeowners", Version: 2, Bucket: BucketNonCompliant, RuleID: "file.exists",
					Evidence:    map[string]any{evidenceKind: "file.exists", evidenceVersion: 1, "path": "CODEOWNERS", "found": false},
					EvaluatedAt: evaluated,
					Proposed:    &Change{Key: "file:CODEOWNERS", Before: nil, After: "* @acme/docs"},
				},
				{
					Slug: slugBranchProtection, Version: 3, Bucket: BucketCompliant, RuleID: ruleBranchProtected,
					Evidence:    map[string]any{evidenceKind: ruleBranchProtected, evidenceVersion: 1, "branch": "main"},
					EvaluatedAt: evaluated.Add(-time.Hour),
				},
			},
		},
		Repository{
			ID: LargeID, Org: "acme", Name: "api",
			Controls: []Control{{
				Slug: slugBranchProtection, Version: 3, Bucket: BucketCompliant, RuleID: ruleBranchProtected,
				Evidence:    map[string]any{evidenceKind: ruleBranchProtected, evidenceVersion: 1, "branch": "trunk"},
				EvaluatedAt: evaluated.Add(-2 * time.Hour),
			}},
		},
		Repository{ID: SiteID, Org: "globex", Name: "site", ParkReason: "archived"},
		Repository{
			ID: ShopID, Org: "globex", Name: "shop",
			Controls: []Control{{
				Slug: slugBranchProtection, Version: 3, Bucket: BucketNonCompliant, RuleID: ruleBranchProtected,
				Evidence:    map[string]any{evidenceKind: "framework", evidenceVersion: 1, "reason": "branch not found"},
				EvaluatedAt: evaluated.Add(-3 * time.Hour),
			}},
		},
	)

	return f
}
