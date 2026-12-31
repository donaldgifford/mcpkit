// Package spiffe verifies the workload that sent a request from the
// X.509-SVID it presented on its TLS connection.
//
// It is optional. A host that wants workload evidence on its principals
// builds a [Verifier] over the trust bundles it accepts and gives it to
// the resource protection:
//
//	verifier, err := spiffe.NewVerifier(bundles)
//	protection, err := resource.New(&resource.Config{
//		// ...
//		Workload: verifier,
//	})
//
// The bundles are an x509bundle.Source from go-spiffe: a fixed
// x509bundle.Set, or a workloadapi.X509Source that follows a SPIRE agent
// as its authorities rotate. This package links go-spiffe's verification
// code only. The Workload API client, and gRPC with it, are linked by the
// host that chooses to use them.
//
// # What the host's TLS must do
//
// The listener that serves the resource has to ask the client for a
// certificate. tls.RequestClientCert is enough, and lets callers without
// one share the endpoint; go-spiffe's tlsconfig.MTLSServerConfig also
// works and turns away anyone without an SVID before a request is read.
// Either way the [Verifier] checks the presented chain itself on every
// request, so a listener that requests a certificate without verifying it
// cannot make an unverified one count.
//
// # What it proves
//
// A verified workload is whoever completed the TLS handshake with this
// process. Through a load balancer that passes TCP through, that is the
// client. Behind anything that terminates TLS, it is that proxy, or
// nobody if the proxy presents no SVID of its own: the client's identity
// does not survive the hop, and a header in which the proxy reports it is
// not evidence. A host behind such a proxy should not set a Verifier and
// should deny whatever needs a workload.
//
// A JWT-SVID is not handled here and is not an OAuth access token.
package spiffe
