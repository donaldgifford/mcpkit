package guardian

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strconv"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/guardian/internal/guardianmcp"
	"github.com/donaldgifford/mcpkit/identity"
)

// service is the adapter between the generated contract and the fleet.
// It is the only code that knows both. Each method takes the caller from
// the context the runtime verified, never from an input.
type service struct {
	fleet *Fleet
}

// The compiler checks that the adapter is complete: a tool added to the
// binding file adds a method here before the host builds again.
var _ guardianmcp.Service = (*service)(nil)

// errNoCaller means a call arrived without a verified principal, which
// the runtime does not allow. The adapter refuses anyway.
var errNoCaller = errors.New("guardian: no verified caller")

func callerFrom(ctx context.Context) (Caller, error) {
	principal, ok := identity.FromContext(ctx)
	if !ok {
		return Caller{}, errNoCaller
	}

	return Caller{Issuer: principal.Issuer, Subject: principal.Subject}, nil
}

func (s *service) GetComplianceSummary(ctx context.Context, _ guardianmcp.GetComplianceSummaryInput) (guardianmcp.GetComplianceSummaryOutput, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return guardianmcp.Summary{}, err
	}
	totals := s.fleet.totals(caller)

	parked := make([]guardianmcp.ReasonCount, 0, len(totals.Parked))
	var parkedTotal int64
	for reason, count := range totals.Parked {
		parked = append(parked, guardianmcp.ReasonCount{Reason: reason, Count: count})
		parkedTotal += count
	}
	slices.SortFunc(parked, func(a, b guardianmcp.ReasonCount) int { return cmp.Compare(a.Reason, b.Reason) })

	measured := totals.Compliant + totals.NonCompliant
	out := guardianmcp.Summary{
		Tracked: totals.Tracked,
		Parked:  parkedTotal,
		Compliance: guardianmcp.Posture{
			Assigned:     measured,
			Compliant:    totals.Compliant,
			NonCompliant: totals.NonCompliant,
			// Null on an empty denominator, as the contract says: a
			// caller who sees nothing has no percentage, not a zero.
			Percent:  ratio(totals.Compliant, measured),
			Coverage: ratio(measured, measured),
		},
		ControlsFailing:    totals.ControlsFailing,
		RemediationBacklog: totals.Backlog,
		ParkedByReason:     parked,
		// Required lists are sent empty, never null.
		FindingAge:   []guardianmcp.AgeCount{},
		OpenPrsByAge: []guardianmcp.AgeCount{},
	}
	if !totals.LastEvaluated.IsZero() {
		out.LastEvaluatedAt = &totals.LastEvaluated
		out.Evaluated24h = totals.Tracked
	}

	return out, nil
}

// ratio returns part of whole as a percentage floored to one decimal, or
// nil when whole is zero.
func ratio(part, whole int64) *float64 {
	if whole == 0 {
		return nil
	}
	percent := math.Floor(float64(part)/float64(whole)*1000) / 10

	return &percent
}

func (s *service) ListRepositoryControls(
	ctx context.Context, input guardianmcp.ListRepositoryControlsInput,
) (guardianmcp.ListRepositoryControlsOutput, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return guardianmcp.RepositoryControlList{}, err
	}

	repo, visible := s.fleet.repository(caller, input.ID)
	if !visible {
		// The same answer for a repository that is not there and one the
		// caller may not see.
		return guardianmcp.RepositoryControlList{}, mcpkit.ErrNotFound
	}

	items := make([]guardianmcp.RepositoryControl, 0, len(repo.Controls))
	for i := range repo.Controls {
		items = append(items, controlFrom(&repo, &repo.Controls[i]))
	}

	return guardianmcp.RepositoryControlList{Items: items}, nil
}

func controlFrom(repo *Repository, c *Control) guardianmcp.RepositoryControl {
	status := "pass"
	if c.Bucket != BucketCompliant {
		status = "fail"
	}
	evaluated := c.EvaluatedAt

	out := guardianmcp.RepositoryControl{
		ControlID:     c.Slug,
		Version:       c.Version,
		Revision:      c.Slug + "@" + strconv.FormatInt(c.Version, 10),
		State:         "active",
		Decision:      "baseline",
		Source:        "policy/baseline.hcl",
		RequestedMode: "evaluate",
		EffectiveMode: "evaluate",
		ModeSource:    "baseline",
		Epoch:         1,
		Bucket:        c.Bucket,
		Status:        &c.Bucket,
		EvaluatedAt:   &evaluated,
		Rules: []guardianmcp.RuleResult{{
			RuleID:    c.RuleID,
			Status:    status,
			Remediate: c.Proposed != nil,
			Evidence:  c.Evidence,
		}},
	}
	if c.Proposed != nil {
		out.Remediation = &guardianmcp.Remediation{
			RepositoryID:   repo.ID,
			Org:            repo.Org,
			Repository:     repo.Name,
			ControlID:      c.Slug,
			Kind:           "api",
			IntentRevision: "sha256:synthetic",
			CreatedAt:      evaluated,
			Proposal:       []guardianmcp.ProposedChange{{Key: c.Proposed.Key, Op: "set", Before: c.Proposed.Before, After: c.Proposed.After}},
			Steps:          []guardianmcp.RemediationStep{},
		}
	}

	return out
}
