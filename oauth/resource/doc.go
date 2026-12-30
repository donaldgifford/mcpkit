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
// The package contains no login UI, no token issuance and no storage.
package resource
