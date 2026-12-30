// Package lore is a host with two catalogs: one for a person's agent and
// one for a service agent. It follows the policy design in
// docs/design/0003-policy-and-workloads.md, with Lore as the example that
// design uses.
//
// The tools are written by hand; there is no contract to generate from.
// Both kinds of caller search pull requests and ask what policy would
// allow. Only a person's agent has the person's inbox, and only a service
// agent has a triage queue. The split is made by the runtime: a tool
// limited to one kind is not listed to the other, and is answered as if
// it did not exist.
//
// [Policy] is the host's own authorizer, and nothing is allowed by a
// scope alone:
//
//   - A person is someone Lore knows, by issuer and subject. They see
//     the repositories they were given.
//   - A service agent is a declared client with owners, a ceiling of
//     tools and a grant. It sees its owners' repositories that Lore's App
//     is installed in. A grant that was revoked or has expired denies the
//     next call, on an open connection too.
//   - A grant can be bound to one workload, by SPIFFE ID. The agent's
//     token is then honored only on a connection that workload was
//     verified on, which takes a verifier in [Options]: the same token
//     from another workload, or from none, is denied.
//   - Everyone else is denied, with a reason from a fixed set and the
//     revision of the policy, and the store is not read.
//
// The authorizer decides whether a caller may use a tool. It is not told
// which repository a call is about, so each handler asks the policy for
// the caller's [Scope] and gives it to the store, which applies it before
// it counts or cuts a page.
//
// # Proposals
//
// The proposals are fixtures: the store is built with them and has no
// method that writes. lore_get_policy answers, for one pull request,
// whether the caller could propose, confirm or execute a write now, and
// why not. It performs nothing. A person's agent may propose and never
// execute, confirming happens in Lore's own UI, and a service agent may
// execute only a proposal that a person confirmed, that has not expired
// and that names the head the pull request still has.
//
// Lore's design also has a tool that stores a proposal and tools that
// write as Lore's App. They are not here, because the runtime accepts no
// effect but a read. A tool that stores something cannot be registered
// as a read without telling clients it changes nothing.
//
// It is a fixture. SOURCE.md records the design it follows. Nothing here
// calls Lore or GitHub.
package lore
