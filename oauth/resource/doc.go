// Package resource protects an MCP endpoint as an OAuth 2.0 resource
// server.
//
// A [Protection] verifies the bearer access token on each request before
// the MCP payload is read, binds the verified caller to the request context
// as an identity.Principal, and serves the RFC 9728 protected resource
// metadata that lets a client find the authorization server.
//
// Verification accepts only signed JWT access tokens from an exactly
// matched, configured issuer, for an exactly matched audience. An OpenID
// Connect ID token is refused even when its audience overlaps. Signing keys
// are fetched over HTTPS, cached for a bounded time and never trusted past
// that time during an issuer outage.
//
// # Issuer profiles
//
// Each [Issuer] names a [Profile], which is how that issuer marks an
// access token and identifies the client. [ProfileRFC9068] is the standard
// JWT access token profile. [ProfileKeycloak] is Keycloak's. An issuer with
// no reliable marker cannot be configured, because nothing would separate
// its access tokens from its ID tokens.
//
// A token whose "aud" names this resource is accepted whatever else it
// names. Keeping one token to one resource is the issuer's job.
//
// # A host's own verifier
//
// A host that already verifies its tokens sets [Config.Verifier] in place
// of Issuers. The challenge, the metadata, the scope gate and the binding
// of the principal stay here. Every check on the token itself is then the
// host's, including telling an access token from an ID token.
//
// # Workload evidence
//
// [Config.Workload] is an optional [WorkloadVerifier]. After the token
// verifies, it is shown the certificate the caller presented on its TLS
// connection, and the workload it returns goes on the principal. It is
// asked on every request, at the protection's clock, and is given the
// connection state only: no header can be evidence. Package
// workload/spiffe is the implementation for X.509-SVIDs.
//
//   - A caller that presents no certificate has no workload, and the
//     verifier is not asked. Whether that caller is served is the host's
//     policy to decide.
//   - A certificate that does not verify is answered 403 with no
//     challenge and [OutcomeWorkloadRefused]. The caller is not served as
//     one without a workload.
//   - A workload never comes from a token. What a host's own
//     [Config.Verifier] puts on a principal's Workload is dropped.
//
// The workload is whoever completed TLS with this process. Behind a proxy
// that terminates TLS that is the proxy, not the client.
//
// # Observing
//
// [Config.Observer] is told the outcome of every credential check, with
// the issuer's alias and never the token or its subject.
//
// The package contains no login UI, no token issuance and no storage.
package resource
