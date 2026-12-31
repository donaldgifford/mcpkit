# Concepts

The words mcpkit's documents and code use, and where each one comes from.
Some are the Model Context Protocol's. Most are mcpkit's own, or a host's, and
the protocol knows nothing about them.

Three layers are involved:

- **MCP** is the protocol: a client lists a server's tools and resources and
  calls them.
- **The SDK** is the official
  [Go SDK](https://github.com/modelcontextprotocol/go-sdk). It implements the
  protocol and leaves authentication and authorization to the server.
- **mcpkit** sits on the SDK. It decides who a caller is, what they may do,
  and records it. The **host** is the service that mounts mcpkit and supplies
  its own data and policy.

## Where each idea comes from

| Idea | MCP and the SDK | mcpkit |
| --- | --- | --- |
| Tool | A named operation a client can call, with typed input and output. | The same, registered with a permission and an effect. |
| Who is calling | An OAuth access token. The SDK hands it to a function the server writes. | A verified principal with a kind, built by the protector. |
| What a caller may do | Nothing. | A permission on each tool, decided by the host's authorizer on every call. |
| Whether a call changes something | Hints on a tool that a client may show. Nothing enforces them. | An effect declared at registration. Only `read` is accepted. |
| Confirming before a change | A client may ask its user to approve a call, and a server may ask the user a question through the client. | Proposals, which are a host's pattern. Not built as tools. |
| A caller with no person behind it | An OAuth client with a token of its own. Not told apart from any other. | A service agent: a principal of kind `service`. |
| Which workload is calling | Nothing. | Optional evidence from the caller's TLS certificate. |

## Callers

**Principal.** A verified caller: the issuer that signed its token, the
subject, the OAuth client, the kind, the scopes, and a workload when there is
evidence of one. The same subject from two issuers is two principals. Only
code inside mcpkit can create one.

**Kind.** Whether a principal is a person or a service. A person is kind
`user`: someone acting through an OAuth client. A service is kind `service`:
an OAuth client acting for itself, with no person as its subject. The host
lists which client IDs are services.

**Person's agent.** An AI client working for a signed-in person. It calls with
that person's token, so it is a principal of kind `user` and can do no more
than the person may.

**Service agent.** An AI client working for itself, such as a triage bot. It
is a principal of kind `service`. Being listed as a service gets it nothing by
default: the host's policy has to declare it and give it a grant.

**Workload.** The running process that made the connection, named by a
SPIFFE ID. mcpkit takes it only from the certificate the caller presented on
its TLS connection, never from a token or a header. It is whoever completed
TLS with the host, so behind a proxy that terminates TLS it is the proxy. A
token is still required: a workload is evidence added to a verified caller.

## Trust

**Issuer.** The authorization server that signs access tokens, such as
Keycloak. mcpkit verifies tokens from the issuers a host configures. It does
not issue tokens.

**Resource.** One protected MCP endpoint, named by its URL. A token is good
for a resource only if its audience names it.

**Protector.** The part of a mounted endpoint that verifies the credential on
every request before anything else runs. `oauth/resource` is mcpkit's. There
is no anonymous mode: an endpoint cannot be mounted without one.

**Scope.** What an OAuth token says its holder was granted, as a list of
strings. It comes from the issuer. A host's policy may map scopes to
permissions, or ignore them and decide another way.

## Policy

**Permission.** The name a tool or resource is registered with, such as
`threads.read`. It is what policy is asked about. A caller never sends one.

**Authorizer.** The host's policy: one function that is asked, on every call,
whether this principal may use this permission. It denies by default, and an
error from it denies. mcpkit ships one that maps scopes to permissions. A host
can supply its own.

**Catalog.** The tools and resources one caller can see. A tool can be limited
to one kind, and a caller of another kind does not see it listed and is
answered as if it did not exist.

**Grant.** A host's record that a service agent may act, with an expiry, and
revocable at any time. A grant can be bound to one workload, and the agent's
token is then honored only on a connection that workload made. Grants belong
to the host. mcpkit stores none.

**Ceiling.** The most a service agent may ever be granted. Policy can narrow
it and never widen it.

**Audit event.** One record per call: who called, which tool, the decision
and its reason, and the revision of the policy that decided. It never holds a
token.

## Changing things

**Effect.** What a tool does to the world, declared when it is registered. A
tool argument cannot change it, and policy sees it on every call. The only
effect mcpkit accepts today is `read`. The hints MCP defines for clients are
set from it.

**Write.** Any effect other than `read`. No tool can have one yet. A write is
refused at registration, in policy and in the generator. Writes stay off until
recovery is designed and tested: a durable record of the intent before the
change, a key that makes a retry safe, and a way to settle a call whose
outcome is unknown.

**Proposal.** A host's pattern for a change that needs a person's consent. An
agent proposes the change instead of making it. The host stores the proposal,
a person confirms it in the host's own interface, and only then may it be
carried out, after checking that nothing it depends on has moved. It is not
part of MCP. `examples/lore` has proposals as fixtures and a tool that says
what would be allowed. Nothing creates or carries one out.

## Generating

**Contract.** A service's OpenAPI document.

**Binding file.** The file that names a contract and the operations to expose
as tools, with a permission for each. The generator reads it.

**Bindings.** What the generator writes: an interface for the host to
implement, a function that registers the tools, and a contract test. They
contain no authentication. That is chosen where the host mounts the endpoint.

## Where to read more

- [RFC-0001](rfc/0001-mcpkit.md): the problem and the scope
- [DESIGN-0001](design/0001-runtime.md): the registry, effects and the catalog
- [DESIGN-0002](design/0002-oauth-oidc.md): issuers, resources and token
  verification
- [DESIGN-0003](design/0003-policy-and-workloads.md): principals, policy,
  proposals and workloads
- [DESIGN-0004](design/0004-generator.md): contracts and bindings
- [INV-0007](investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md):
  what a verified workload is, and where TLS terminates
- [INV-0008](investigation/0008-broker-and-authzd-integration-after-the-workload-proof.md):
  why writes are off
