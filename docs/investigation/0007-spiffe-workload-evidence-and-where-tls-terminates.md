---
id: INV-0007
title: "SPIFFE workload evidence and where TLS terminates"
status: Concluded
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0007: SPIFFE workload evidence and where TLS terminates

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [What the verifier takes as evidence](#what-the-verifier-takes-as-evidence)
  - [What resource protection does with it](#what-resource-protection-does-with-it)
  - [Where TLS terminates](#where-tls-terminates)
  - [Two workloads under SPIRE](#two-workloads-under-spire)
  - [A grant bound to one workload](#a-grant-bound-to-one-workload)
  - [Expiry, revocation and rotation](#expiry-revocation-and-rotation)
  - [Controls](#controls)
  - [What the dependency costs](#what-the-dependency-costs)
  - [Not verified](#not-verified)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Can a host tell two workloads apart from the X.509-SVIDs on their TLS connections when both send the same OAuth access token, and does it fail closed when that evidence is missing or does not verify? Which workload does the host see when something between the client and the host terminates TLS?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

The host can name the workload that completed the TLS handshake with it and nothing more. Two clients that connect directly are two workloads. Behind anything that terminates TLS the host sees that proxy or nobody, and no header can restore the client's identity.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

[IMPL-0001](../impl/0001-delivery.md) Phase 6 asks for two SPIFFE identities verified in an isolated environment and a statement of where TLS terminates. [DESIGN-0003](../design/0003-policy-and-workloads.md) lists the surviving identity across a hop as an open question and plans the pilot on an isolated Talos workload.

No cluster was used. The agent that did this work may not deploy to one, so the environment is a disposable SPIRE server and agent in local Docker. What that leaves unverified is listed under [Not verified](#not-verified).

**Triggered by:** IMPL-0001 Phase 6

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Add an optional verifier, `workload/spiffe`, that checks the certificate chain a peer presented against the trust bundles the host accepts, at the host's clock, on every request. Resource protection calls it after the token verifies and records the result on the principal.
2. With a synthetic authority, present certificates that must not count: another trust domain, an authority with the right name and the wrong key, a self-signed certificate, one domain vouching for another's workload, an expired SVID, no SPIFFE ID, two names, a name that is not a SPIFFE ID, and a trust domain's own ID.
3. With the same synthetic authority, send one client with one token to one resource four ways: directly, through a TCP forwarder, through a TLS-terminating proxy with its own SVID, and through one with none. Send forged identity headers every time.
4. Start a real SPIRE server and agent. Register a host and two workloads that the agent tells apart by the user a process runs as. Run the host and both workloads inside the agent's container, each fetching its own SVID from the Workload API, and call the host with one token.
5. Break the code and the setup on purpose and confirm the tests fail.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| SPIRE | `ghcr.io/spiffe/spire-server:1.17.0` and `ghcr.io/spiffe/spire-agent:1.17.0` |
| Trust domain | `mcpkit.test`, keys in memory, created for the run and deleted with the containers |
| Node attestation | Join token |
| Workload attestation | `unix`, selector `unix:uid`: user 0 is the host, 1001 is `agent-a`, 1002 is `agent-b`, 1003 has no entry |
| SVID lifetime | 60 seconds |
| Library | `github.com/spiffe/go-spiffe/v2` v2.11.0 |
| mcpkit | branch `feat/impl-0001-delivery`, `workload/spiffe` |
| Host | macOS, Docker Desktop 29.10.2, linux/arm64 containers |
| Network | One container, loopback only. No port published. |
| Evidence | Synthetic for steps 2 and 3. Live against a local disposable SPIRE for step 4. No cluster, mesh or ingress. |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### What the verifier takes as evidence

The verifier reads the peer's certificate chain from the TLS connection state and nothing else. Its interface receives no request, so it cannot read a header. It verifies the chain itself with go-spiffe against the bundle of the trust domain the certificate names, and ignores what the TLS layer concluded. A listener that asks for a certificate without checking it therefore cannot make an unverified one count.

Every certificate in step 2 was accepted by the listener and refused by the verifier. An SVID that expired while its connection stayed open was refused on the next request, and a new SVID for the same ID on a new connection was accepted.

### What resource protection does with it

| The connection carries | Result |
| --- | --- |
| No TLS, or no client certificate | The principal has no workload. The verifier is not called. |
| A certificate that verifies | The principal's workload is the SPIFFE ID, trust domain, proof type and expiry. |
| A certificate that does not verify | 403 with no challenge, outcome `workload_refused`. The call is not audited as a tool call because it never reaches the runtime. |

The third row is deliberate. A caller that presents bad evidence is turned away, not served as a caller with none.

The token is verified first, so a caller without a valid token learns nothing about the workload check. A workload is never taken from a token: a host's own token verifier cannot set one, and whatever it sets is replaced.

Requiring a workload is the host's policy, not the runtime's. A host that needs one denies a principal without it, as the grant below does.

### Where TLS terminates

One client holding the SVID of workload `a` and one token called one resource four ways. Every request also carried `X-Forwarded-Client-Cert` and `X-Spiffe-Id` headers naming workload `a`.

| Path | Workload the handler and the audit saw |
| --- | --- |
| Directly | `a` |
| Through a load balancer that passes TCP through | `a` |
| Through a proxy that terminates TLS and has its own SVID | the proxy |
| Through a proxy that terminates TLS and presents nothing | none |

The host sees whoever completed the TLS handshake with it. The client's identity does not survive a hop that terminates TLS, and the headers changed nothing in any row.

DESIGN-0003 allows evidence through an authenticated, explicitly trusted hop that strips external identity headers. mcpkit does not implement that. Behind a terminating proxy a host should leave the verifier unset and deny what needs a workload.

### Two workloads under SPIRE

The test process ran as user 0 and SPIRE gave it `spiffe://mcpkit.test/host`. It served the endpoint with that SVID and verified peers against the bundle from the Workload API. It then started copies of itself as other users with the same token.

| Caller | SPIRE gave it | The handler and the audit saw |
| --- | --- | --- |
| Process run as user 1001 | `spiffe://mcpkit.test/agent-a` | `spiffe://mcpkit.test/agent-a` |
| Process run as user 1002 | `spiffe://mcpkit.test/agent-b` | `spiffe://mcpkit.test/agent-b` |
| Process run as user 1003 | nothing after 10 seconds | no call made |
| No client certificate | not applicable | none |
| Certificate naming `agent-a` from an authority made by the test | not applicable | 403, no challenge |

The two workloads are the same binary with the same token. Only the kernel's account of who is calling the agent differs.

### A grant bound to one workload

`examples/lore` is the host. Its policy already gave a service agent a grant with an expiry and a revocation. The grant can now name one workload by SPIFFE ID, and the agent's token is then honored only on a connection that workload was verified on. The match is exact: not a prefix, not a trust domain, not the same path in another accepted trust domain.

One token string was used on every connection.

| The agent's token arrives | Result | Audit reason and workload |
| --- | --- | --- |
| From the bound workload, directly or through TCP passthrough | Served | `agent_grant`, the bound workload |
| From another workload of the same trust domain | Denied | `wrong_workload`, the other workload |
| From a workload of the same name in another accepted trust domain | Denied | `wrong_workload`, that workload |
| With no certificate | Denied | `no_workload`, none |
| From the bound workload behind a terminating proxy with its own SVID | Denied | `wrong_workload`, the proxy |
| From the bound workload behind a terminating proxy that presents nothing | Denied | `no_workload`, none |
| With a certificate naming the bound workload from an authority with the wrong key | 403 before the policy | Not audited as a call |

No denied call read the store, and the refusal the caller gets names neither the reason nor a workload. A person, and an agent whose grant is not bound, are served without a certificate as before.

### Expiry, revocation and rotation

| Event | Result |
| --- | --- |
| The SVID expires while its connection is open and the token is still valid | The next request on that connection is refused, and so is a new connection with it |
| A new SVID for the same workload, same token | Served |
| The grant is revoked while the bound workload has a connection open | Denied `grant_revoked` on that connection |
| The grant expires, with a new token and a new SVID | Denied `grant_expired` |
| The host binds the grant to a new workload | The old workload is denied `wrong_workload` on its open connection, and the new one is served |

Evidence that is fresh does not keep a grant alive, and a grant that is alive does not make stale evidence count.

The live trial repeated the core of this under SPIRE with a one-rule policy in the test, not Lore's. With the host serving `agent-a` only, the process run as user 1002 was denied with the same token and audited as `agent-b`, and a caller with no certificate was denied. The process run as user 1001 stayed until SPIRE replaced its 60 second SVID, and was served again on a new connection with the new one.

One result is worth stating on its own. The replaced SVID was still accepted on a new connection until it expired, and answered 403 afterwards. Rotation is not revocation: an SVID is good for its whole lifetime, and only that lifetime and the grant's revocation bound a stolen key.

### Controls

Each of these made the named tests fail, and was then reverted.

| Change | What failed |
| --- | --- |
| Serve a certificate that does not verify as no workload | The refusal tests in `oauth/resource` and `workload/spiffe` |
| Trust the certificate's name without verifying the chain | The forged, expired and not-evidence cases |
| Keep a workload a token verifier supplied | The principal test in `oauth/resource` |
| Start the second workload as the first one's user | The live trial: SPIRE, the handler and the audit all named `agent-a` |
| Ignore the binding in Lore's policy | The grant tests and the policy table |
| Match the workload by prefix, or by path without the trust domain | The policy table |
| Let a caller with no workload pass | The no-certificate and proxy rows |
| Ignore evidence that has run out | The policy table |
| Switch off the binding in the live trial | The live trial: the other workload and the caller with no certificate were served |

### What the dependency costs

`workload/spiffe` links go-spiffe's verification packages only. `scripts/deps-check.sh` fails if it links gRPC, or if any other runtime package links go-spiffe. The Workload API client and gRPC are linked by the live trial's test file and by a host that chooses to follow a SPIRE agent.

Adding go-spiffe raised the minimum versions of `golang.org/x/sync`, `x/mod`, `x/oauth2`, `x/sys`, `x/text`, `x/tools` and `google.golang.org/protobuf` in `go.mod`. It also lists `golang.org/x/net`, gRPC, its generated status protos and `go-winio` as indirect requirements. The `go` directive did not change.

### Not verified

- A Talos or any other Kubernetes cluster. DESIGN-0003 plans the pilot there. Workload attestation was by user ID in one container, not by the Kubernetes attestor.
- A real mesh or ingress hop. The proxies in step 3 are Go's reverse proxy and a TCP forwarder in the test process.
- Node attestation other than a join token, federation between trust domains, and rotation of the trust domain's own authority.
- SPIRE releases other than 1.17.0.
- A JWT-SVID. The verifier does not handle one.
- Lore's own policy against SPIRE-issued certificates. The live trial used a one-rule policy; Lore's was tested with the synthetic authority.
- Revocation of a single SVID before it expires. Nothing here can do it, and SPIRE does not offer it.
- A grant stored anywhere. The policy is in memory and the grant is a fixture.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

The host names each of two workloads from its own X.509-SVID when both use one token, with a synthetic authority and with certificates issued by a real SPIRE agent. A certificate that does not verify is refused, and a caller without one is no workload. The host sees only the peer that terminated TLS with it. A grant bound to one workload is denied to every other caller holding the same token, and ends with its own expiry or revocation whatever the evidence.

**Answer:** Yes for direct connections and TCP passthrough. No for a client behind a proxy that terminates TLS: the host sees the proxy or nobody.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

- Put a host that needs workload evidence where clients' TLS connections reach it unterminated, or behind a load balancer that passes TCP through.
- Behind a terminating proxy, leave `Config.Workload` unset and deny the operations that need a workload. Do not read the workload from a header.
- Have the listener request a client certificate. `tls.RequestClientCert` lets callers without one share the endpoint.
- Bind a service agent's grant to the exact SPIFFE ID of its workload, and keep SVID lifetimes short: a replaced SVID stays good until it expires.
- Repeat the trial on the isolated Talos workload with the Kubernetes attestor and the real ingress before relying on this in a deployment. That needs someone allowed to deploy there.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [DESIGN-0003](../design/0003-policy-and-workloads.md): the workload roadmap and the proxy termination rule
- [workload/spiffe](../../workload/spiffe/doc.go): the verifier and its statement of what a verified workload is
- [workload/spiffe/e2e_test.go](../../workload/spiffe/e2e_test.go): the four paths
- [examples/lore/workload_test.go](../../examples/lore/workload_test.go): the grant bound to a workload
- [scripts/spire-trial.sh](../../scripts/spire-trial.sh): the reproducible live trial, run with `just spire-trial`
- [workload/spiffe/spire_trial_test.go](../../workload/spiffe/spire_trial_test.go): the live assertions
- [SPIFFE X.509-SVID](https://github.com/spiffe/spiffe/blob/main/standards/X509-SVID.md): the certificate profile
- [SPIRE unix workload attestor](https://github.com/spiffe/spire/blob/v1.17.0/doc/plugin_agent_workloadattestor_unix.md): how the agent told the processes apart

<!--docz:references:end-->
