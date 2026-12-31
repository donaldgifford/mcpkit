package boop

import (
	"time"

	"github.com/donaldgifford/mcpkit/examples/boop/internal/boopapi"
)

// The synthetic repositories. LargeID does not fit a float64 exactly,
// which is how the fixture shows that a 64-bit id survives the trip.
const (
	WebID   int64 = 301
	LargeID int64 = 1<<53 + 1
	ShopID  int64 = 401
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
	ownerAcme   = "acme"
	ownerGlobex = "globex"

	kindVulnerability = "vulnerability"
	fixFixed          = "fixed"
	fixNotFixed       = "not-fixed"
	fixUnknown        = "unknown"

	sourceGrype = "grype"
	sourceTrivy = "trivy"

	// AdvisoryShared is in a repository of each owner.
	AdvisoryShared = "CVE-2026-0001"
)

// SyntheticStore returns a small store with two owners. Alice sees acme
// and Bob sees globex, so each gets a different answer to the same
// question. One finding is tied to no repository, and nobody here is an
// operator, so nobody is shown it.
func SyntheticStore(issuerURL string) *Store {
	computed := time.Date(2026, 12, 29, 8, 30, 0, 0, time.UTC)
	seen := computed.Add(-48 * time.Hour)

	s := NewStore()
	s.Grant(Caller{Issuer: issuerURL, Subject: Alice}, ownerAcme)
	s.Grant(Caller{Issuer: issuerURL, Subject: Bob}, ownerGlobex)
	s.AddRepositories(
		Repository{ID: WebID, Owner: ownerAcme, ComputedAt: &computed, DBVersion: "2026-12-29T06:00:00Z"},
		// The findings of this one were never put in buckets.
		Repository{ID: LargeID, Owner: ownerAcme},
		Repository{ID: ShopID, Owner: ownerGlobex, ComputedAt: &computed, DBVersion: "2026-12-29T06:00:00Z"},
	)

	finding := func(id, repo int64, owner, slug, kind, severity, title string) boopapi.Finding {
		return boopapi.Finding{
			Id: id, RepoId: &repo, Owner: &owner, Slug: &slug,
			Kind: kind, Severity: severity, State: StateOpen, FixState: fixUnknown, Title: title,
			Sources: []string{sourceTrivy}, FirstSeenAt: seen, LastSeenAt: computed,
		}
	}
	vulnerable := func(f boopapi.Finding, advisory, purlBase, version, fixState, bucket string) boopapi.Finding {
		purl := purlBase + "@" + version
		f.AdvisoryId, f.Purl, f.PurlBase, f.Version = &advisory, &purl, &purlBase, &version
		f.FixState = fixState
		if bucket != "" {
			f.Bucket = &bucket
		}

		return f
	}

	leftPad := vulnerable(
		finding(1, WebID, ownerAcme, "acme/web", kindVulnerability, SeverityCritical, "left-pad: remote code execution"),
		AdvisoryShared, "pkg:npm/left-pad", "1.0.0", fixFixed, BucketOpenPR,
	)
	leftPad.Kev = true
	leftPad.Sources = []string{sourceGrype, sourceTrivy}
	prNumber := 12
	leftPad.FixedBy = &boopapi.FixedBy{Branch: "renovate/left-pad-1.x", PrNumber: &prNumber}

	yaml := vulnerable(
		finding(2, WebID, ownerAcme, "acme/web", kindVulnerability, SeverityHigh, "yaml: denial of service"),
		"CVE-2026-0002", "pkg:npm/yaml", "2.1.0", fixFixed, BucketWaitingUpdate,
	)
	yaml.FixedBy = &boopapi.FixedBy{Branch: "renovate/yaml-2.x"}

	tar := vulnerable(
		finding(3, WebID, ownerAcme, "acme/web", kindVulnerability, SeverityHigh, "tar: path traversal"),
		"CVE-2026-0003", "pkg:npm/tar", "6.0.0", fixNotFixed, BucketNoFix,
	)

	secret := finding(4, WebID, ownerAcme, "acme/web", "secret", SeverityMedium, "API key in config/dev.env")
	ruleSecret := "generic-api-key"
	secret.RuleId = &ruleSecret
	secret.Sources = []string{"gitleaks"}

	resolved := vulnerable(
		finding(5, WebID, ownerAcme, "acme/web", kindVulnerability, SeverityLow, "ms: slow regular expression"),
		"CVE-2026-0004", "pkg:npm/ms", "2.0.0", fixFixed, "",
	)
	resolved.State = StateResolved

	misconfig := finding(LargeID+2, LargeID, ownerAcme, "acme/api", "misconfig", SeverityMedium, "Dockerfile runs as root")
	ruleRoot := "DS002"
	misconfig.RuleId = &ruleRoot

	shop := vulnerable(
		finding(7, ShopID, ownerGlobex, "globex/shop", kindVulnerability, SeverityCritical, "left-pad: remote code execution"),
		AdvisoryShared, "pkg:npm/left-pad", "1.0.1", fixNotFixed, BucketNotProposed,
	)
	shop.Kev = true

	unattached := boopapi.Finding{
		Id: 8, Kind: "license", Severity: SeverityUnknown, State: StateOpen, FixState: fixUnknown,
		Title: "imported licence finding", Sources: []string{"import"}, FirstSeenAt: seen, LastSeenAt: computed,
	}

	s.AddFindings(leftPad, yaml, tar, secret, resolved, misconfig, shop, unattached)

	return s
}
