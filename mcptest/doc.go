// Package mcptest provides disposable fixtures for testing an MCP resource
// end to end without any external service.
//
// A [Network] is a private TLS network: an ephemeral certificate authority,
// servers reachable by canonical hostnames such as docs.example.test, and an
// HTTP client that trusts only that authority and can reach only those
// servers. An [Issuer] is a disposable authorization server that publishes
// its metadata and signing keys on the network and mints access tokens and
// ID tokens. A [Clock] makes token lifetimes deterministic.
//
// Every key is generated per test and never leaves the process. Nothing here
// is suitable for production use.
package mcptest
