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
// A test passes its *testing.T to [NewNetwork], [NewIssuer] and
// [Issuer.AccessToken], which fail the test on error and clean up when it
// ends. Code that is not a test, such as a runnable example, uses
// [StartNetwork], [StartIssuer] and [Issuer.SignAccessToken], which return
// errors, and calls [Network.Close] itself.
//
// [WithBearer] gives a caller's token to an HTTP client without giving it
// its own connections, so a test can alternate callers on one connection.
//
// A [WorkloadCA] is the authority of a SPIFFE trust domain. It issues
// X.509-SVIDs that [Network.ClientWithCertificate] presents, so a test
// can call as one workload or another. Every server on the network asks
// for a client certificate and verifies none: that is left to the code
// under test. [Network.Passthrough] puts a TCP forwarder in front of a
// server, as a load balancer that does not terminate TLS would be.
//
// Every key is generated per test and never leaves the process. Nothing here
// is suitable for production use.
package mcptest
