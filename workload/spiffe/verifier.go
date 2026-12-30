package spiffe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"time"

	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// ProofX509SVID is the [identity.VerifiedWorkload] proof type of a
// workload verified here.
const ProofX509SVID = "x509-svid"

// Verifier verifies X.509-SVIDs against the bundles of the trust domains
// a host accepts. It is safe for concurrent use if its bundle source is.
type Verifier struct {
	bundles x509bundle.Source
}

var _ resource.WorkloadVerifier = (*Verifier)(nil)

// NewVerifier returns a verifier that accepts an SVID of any trust domain
// bundles has a bundle for, and of no other.
func NewVerifier(bundles x509bundle.Source) (*Verifier, error) {
	if bundles == nil {
		return nil, errors.New("spiffe: a bundle source is required")
	}

	return &Verifier{bundles: bundles}, nil
}

// VerifyPeer implements resource.WorkloadVerifier. It verifies the chain
// the peer presented against the bundle of the trust domain its SPIFFE ID
// names, as of now, and returns the workload. It uses nothing the TLS
// layer concluded about the chain, so it refuses a certificate the
// listener accepted without checking.
func (v *Verifier) VerifyPeer(_ context.Context, state *tls.ConnectionState, now time.Time) (*identity.VerifiedWorkload, error) {
	if state == nil || len(state.PeerCertificates) == 0 {
		return nil, errors.New("spiffe: the peer presented no certificate")
	}
	if now.IsZero() {
		// The zero time would make go-spiffe fall back to the wall
		// clock, which is not what a caller with a clock asked for.
		return nil, errors.New("spiffe: the time to verify at is required")
	}

	id, _, err := x509svid.Verify(state.PeerCertificates, v.bundles, x509svid.WithTime(now))
	if err != nil {
		return nil, fmt.Errorf("spiffe: %w", err)
	}
	if id.Path() == "" {
		// A trust domain's own ID names an authority, not a workload.
		return nil, errors.New("spiffe: the certificate names a trust domain, not a workload")
	}

	return &identity.VerifiedWorkload{
		SPIFFEID:    id.String(),
		TrustDomain: id.TrustDomain().Name(),
		ProofType:   ProofX509SVID,
		NotAfter:    state.PeerCertificates[0].NotAfter,
	}, nil
}
