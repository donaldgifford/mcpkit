package lore

import (
	"slices"
	"time"

	"github.com/donaldgifford/mcpkit/identity"
)

// The verbs lore_get_policy answers for. None of them is a tool here.
const (
	VerbPropose = "propose"
	VerbConfirm = "confirm"
	VerbExecute = "execute"
)

// The reasons a verdict gives. They are a fixed set.
const (
	VerdictProposalScope   = "proposal_scope"
	VerdictNoProposalScope = "no_proposal_scope"
	VerdictPermitted       = "explicitly_permitted"
	VerdictNotPermitted    = "not_permitted"
	VerdictHumanOnly       = "human_ui_only"
	VerdictPeoplePropose   = "people_do_not_execute"
	VerdictNoProposal      = "no_proposal"
	VerdictNotConfirmed    = "not_confirmed"
	VerdictExpired         = "proposal_expired"
	VerdictHeadMoved       = "head_moved"
	VerdictPolicyAndGrant  = "policy_and_grant"
)

// Verdict is whether a caller could perform one verb on one pull request
// now, and why. It is an answer to a question: nothing was performed.
type Verdict struct {
	Verb    string
	Allowed bool
	Reason  string
}

// verdicts answers the policy design's table for one caller and one pull
// request. It is a function of the facts it is given and reads nothing
// itself: the caller was resolved by the policy, and the thread and the
// proposal were read through the caller's scope.
//
//   - Proposing is for a person whose token carries the proposal scope,
//     and for an agent only when its ceiling says so.
//   - Confirming happens in Lore's own UI and is never allowed here.
//   - Executing is never for a person's agent. An agent may, when its
//     ceiling has the verb and a person confirmed a proposal that has not
//     expired and names the head the pull request still has.
func verdicts(caller *Caller, thread *Thread, proposal *Proposal, now time.Time) []Verdict {
	return []Verdict{
		propose(caller),
		{Verb: VerbConfirm, Reason: VerdictHumanOnly},
		execute(caller, thread, proposal, now),
	}
}

func propose(caller *Caller) Verdict {
	v := Verdict{Verb: VerbPropose}
	switch {
	case caller.Kind == identity.KindUser && caller.MayPropose:
		v.Allowed, v.Reason = true, VerdictProposalScope
	case caller.Kind == identity.KindUser:
		v.Reason = VerdictNoProposalScope
	case slices.Contains(caller.Tools, ToolPropose):
		v.Allowed, v.Reason = true, VerdictPermitted
	default:
		v.Reason = VerdictNotPermitted
	}

	return v
}

func execute(caller *Caller, thread *Thread, proposal *Proposal, now time.Time) Verdict {
	v := Verdict{Verb: VerbExecute}
	switch {
	case caller.Kind != identity.KindService:
		v.Reason = VerdictPeoplePropose
	case !slices.Contains(caller.Tools, ToolApprove):
		v.Reason = VerdictNotPermitted
	case proposal == nil:
		v.Reason = VerdictNoProposal
	case !proposal.Confirmed:
		v.Reason = VerdictNotConfirmed
	case !now.Before(proposal.ExpiresAt):
		v.Reason = VerdictExpired
	case proposal.HeadSHA != thread.HeadSHA:
		v.Reason = VerdictHeadMoved
	default:
		v.Allowed, v.Reason = true, VerdictPolicyAndGrant
	}

	return v
}
