package boop

import (
	"context"
	"errors"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/boop/internal/boopapi"
	"github.com/donaldgifford/mcpkit/examples/boop/internal/boopmcp"
	"github.com/donaldgifford/mcpkit/identity"
)

// service is the adapter between the generated contract and the store.
// It is the only code that knows both sets of models. Each method takes
// the caller from the context the runtime verified, never from an input.
type service struct {
	store *Store
}

// The compiler checks that the adapter is complete: a tool added to the
// binding file adds a method here before the host builds again.
var _ boopmcp.Service = (*service)(nil)

// errNoCaller means a call arrived without a verified principal, which
// the runtime does not allow. The adapter refuses anyway.
var errNoCaller = errors.New("boop: no verified caller")

func callerFrom(ctx context.Context) (Caller, error) {
	principal, ok := identity.FromContext(ctx)
	if !ok {
		return Caller{}, errNoCaller
	}

	return Caller{Issuer: principal.Issuer, Subject: principal.Subject}, nil
}

//nolint:gocritic // the generated interface takes the input by value
func (s *service) ListFindings(ctx context.Context, input boopmcp.ListFindingsInput) (boopmcp.ListFindingsOutput, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return boopmcp.FindingList{}, err
	}

	page, err := s.store.listFindings(caller, paramsFrom(&input))
	switch {
	case errors.Is(err, errNotVisible):
		return boopmcp.FindingList{}, mcpkit.ErrNotFound
	case errors.Is(err, errCursor):
		// The store's reason is safe to show: it says nothing about what
		// the caller cannot see.
		return boopmcp.FindingList{}, mcpkit.Invalid("cursor must be the next_cursor of a page with the same filters")
	case err != nil:
		return boopmcp.FindingList{}, err
	}

	return findingListFrom(&page), nil
}

func (s *service) GetRepositorySecurity(
	ctx context.Context, input boopmcp.GetRepositorySecurityInput,
) (boopmcp.GetRepositorySecurityOutput, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return boopmcp.RepositorySecurity{}, err
	}

	security, visible := s.store.security(caller, input.ID)
	if !visible {
		return boopmcp.RepositorySecurity{}, mcpkit.ErrNotFound
	}

	return securityFrom(&security), nil
}

// paramsFrom turns a tool's input into the filters the store takes. The
// generated code has already refused a limit outside 1 to 200, so it
// fits an int.
func paramsFrom(in *boopmcp.ListFindingsInput) *boopapi.ListFindingsParams {
	out := &boopapi.ListFindingsParams{
		Owner:      in.Owner,
		Repo:       in.Repo,
		Kind:       in.Kind,
		Severity:   in.Severity,
		State:      in.State,
		Source:     in.Source,
		Advisory:   in.Advisory,
		Purl:       in.Purl,
		Kev:        in.Kev,
		FixState:   in.FixState,
		Bucket:     in.Bucket,
		Unattached: in.Unattached,
		Cursor:     in.Cursor,
	}
	if in.Limit != nil {
		limit := int(*in.Limit)
		out.Limit = &limit
	}

	return out
}

func findingListFrom(in *boopapi.FindingList) boopmcp.FindingList {
	return boopmcp.FindingList{Items: findingsFrom(in.Items), NextCursor: in.NextCursor}
}

// findingsFrom maps a required list. The contract promises a list, so
// one the host left nil is sent empty and never as null.
func findingsFrom(in []boopapi.Finding) []boopmcp.Finding {
	out := make([]boopmcp.Finding, 0, len(in))
	for i := range in {
		out = append(out, findingFrom(&in[i]))
	}

	return out
}

func findingFrom(in *boopapi.Finding) boopmcp.Finding {
	out := boopmcp.Finding{
		AdvisoryID:  in.AdvisoryId,
		Bucket:      in.Bucket,
		Distro:      in.Distro,
		FirstSeenAt: in.FirstSeenAt,
		FixState:    in.FixState,
		ID:          in.Id,
		Kev:         in.Kev,
		Kind:        in.Kind,
		LastSeenAt:  in.LastSeenAt,
		Owner:       in.Owner,
		Purl:        in.Purl,
		PurlBase:    in.PurlBase,
		RepoID:      in.RepoId,
		RuleID:      in.RuleId,
		Severity:    in.Severity,
		Slug:        in.Slug,
		Sources:     in.Sources,
		State:       in.State,
		Title:       in.Title,
		Version:     in.Version,
	}
	if out.Sources == nil {
		out.Sources = []string{}
	}
	if in.FixedBy != nil {
		out.FixedBy = &boopmcp.FixedBy{Branch: in.FixedBy.Branch, PrNumber: wide(in.FixedBy.PrNumber)}
	}

	return out
}

func securityFrom(in *boopapi.RepositorySecurity) boopmcp.RepositorySecurity {
	out := boopmcp.RepositorySecurity{
		Buckets:    make([]boopmcp.SecurityBucket, 0, len(in.Buckets)),
		ComputedAt: in.ComputedAt,
		DbVersion:  in.DbVersion,
		RepoID:     in.RepoId,
	}
	for i := range in.Buckets {
		b := &in.Buckets[i]
		out.Buckets = append(out.Buckets, boopmcp.SecurityBucket{
			Bucket: b.Bucket,
			Counts: boopmcp.EffectCounts{
				Critical: int64(b.Counts.Critical),
				High:     int64(b.Counts.High),
				Low:      int64(b.Counts.Low),
				Medium:   int64(b.Counts.Medium),
				Total:    int64(b.Counts.Total),
				Unknown:  int64(b.Counts.Unknown),
			},
			Top: findingsFrom(b.Top),
		})
	}

	return out
}

// wide widens an optional int. The host's models use int where the
// contract gives an integer no format, and the generated ones use int64.
func wide(in *int) *int64 {
	if in == nil {
		return nil
	}
	out := int64(*in)

	return &out
}
