package resource

import (
	"context"
	"crypto/tls"
	"time"

	"github.com/donaldgifford/mcpkit/identity"
)

// WorkloadVerifier verifies the workload at the other end of a request's
// TLS connection. workload/spiffe implements it for X.509-SVIDs; the
// interface keeps this package free of any SPIFFE dependency.
//
// It is given the connection's TLS state and nothing else of the request,
// so the only evidence it can use is the certificate the peer proved it
// holds the key for. A header or an argument that names a workload is not
// evidence, and an implementation has no way to read one.
//
// What a [Config] with a WorkloadVerifier does:
//
//   - A caller that presented no certificate is served, with no workload
//     on its principal. Whether an operation needs one is the host
//     policy's to decide, by denying a principal whose Workload is nil.
//   - A caller that presented a certificate which verifies has the
//     workload on its principal.
//   - A caller that presented a certificate which does not verify is
//     refused with 403. It is never served as if it had presented nothing.
//
// The workload is whoever terminated TLS with this process. Behind a
// proxy that terminates TLS, that is the proxy and never the client
// behind it.
//
// Implementations must be safe for concurrent use.
type WorkloadVerifier interface {
	// VerifyPeer verifies state.PeerCertificates as of now and returns
	// the workload they prove. It must verify the certificates itself:
	// the TLS layer may have been configured to request a certificate
	// without checking it. It is called on every request, so evidence
	// that expires on a connection that stays open stops being accepted.
	VerifyPeer(ctx context.Context, state *tls.ConnectionState, now time.Time) (*identity.VerifiedWorkload, error)
}
