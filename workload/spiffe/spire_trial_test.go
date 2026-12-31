//go:build spire

package spiffe_test

// This file is the live half of the workload trial. It runs only with
// the "spire" build tag, inside the container of the disposable SPIRE
// agent that scripts/spire-trial.sh starts. Nothing here runs in the
// ordinary test suite. What it records is in INV-0007.
//
// The test process is the host: SPIRE attests it by its user and gives
// it the host's identity. It starts copies of itself as other users.
// SPIRE attests each by its user too, so each copy is a different
// workload although it is the same program with the same token.

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/donaldgifford/mcpkit/mcptest"
)

const (
	// envSocket is the address of the SPIRE agent's Workload API.
	envSocket = "MCPKIT_SPIRE_SOCKET"
	// envEndpoint is set for a copy of the test started as a workload:
	// the MCP endpoint it calls.
	envEndpoint = "MCPKIT_SPIRE_ENDPOINT"
	// envToken is the access token a workload calls with.
	envToken = "MCPKIT_SPIRE_TOKEN"
	// envRotate, when set, has a workload stay until SPIRE replaces its
	// SVID and its old one expires.
	envRotate = "MCPKIT_SPIRE_ROTATE"

	trialDomain = "mcpkit.test"
	trialHost   = "spiffe://mcpkit.test/host"
	trialA      = "spiffe://mcpkit.test/agent-a"
	trialB      = "spiffe://mcpkit.test/agent-b"

	// The users scripts/spire-trial.sh registers workloads for, and one
	// it registers nothing for.
	uidA       = 1001
	uidB       = 1002
	uidUnknown = 1003

	// reportPrefix marks the line a workload reports on.
	reportPrefix = "mcpkit-spire-trial: "

	// identityWait is how long a process waits for SPIRE to give it an
	// identity before concluding that it has none.
	identityWait = 10 * time.Second
	// rotationWait is how long a workload waits for SPIRE to replace its
	// SVID. scripts/spire-trial.sh asks for SVIDs that live a minute.
	rotationWait = 2 * time.Minute
)

// report is what a workload says about its calls.
type report struct {
	// Own is the identity SPIRE gave the workload, or none.
	Own string `json:"own"`
	// Seen is the workload the host's handler saw, when a call was made
	// and served.
	Seen string `json:"seen"`
	// Refused is what the client was told when the call was denied.
	Refused string `json:"refused,omitempty"`

	// The rest is reported by a workload that stays for a rotation.

	// Rotated is whether SPIRE replaced the SVID with one of another
	// serial number for the same identity.
	Rotated bool `json:"rotated,omitempty"`
	// SeenRotated is Seen for a call on a new connection with the new
	// SVID.
	SeenRotated string `json:"seen_rotated,omitempty"`
	// SeenOld is Seen for a call on a new connection that presents the
	// replaced SVID while it is still valid.
	SeenOld string `json:"seen_old,omitempty"`
	// ExpiredStatus is the HTTP status of a request on a new connection
	// that presents the replaced SVID after it expired.
	ExpiredStatus int `json:"expired_status,omitempty"`
}

// source connects to the Workload API as this process and waits for an
// identity.
func source(ctx context.Context) (*workloadapi.X509Source, error) {
	ctx, cancel := context.WithTimeout(ctx, identityWait)
	defer cancel()

	return workloadapi.NewX509Source(ctx, workloadapi.WithClientOptions(workloadapi.WithAddr(os.Getenv(envSocket))))
}

// trial is the host of the live trial: the endpoint on a loopback
// listener, serving with the host's own SVID.
type trial struct {
	*mounted

	source   *workloadapi.X509Source
	endpoint string
	hostID   spiffeid.ID
}

// startTrial starts the host. When bound is set, its policy serves that
// workload only.
func startTrial(t *testing.T, bound string) *trial {
	t.Helper()
	if os.Getenv(envSocket) == "" {
		t.Fatalf("%s is not set: run scripts/spire-trial.sh", envSocket)
	}

	x509Source, err := source(t.Context())
	if err != nil {
		t.Fatalf("the host has no identity: %v", err)
	}
	t.Cleanup(func() {
		if err := x509Source.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	own, err := x509Source.GetX509SVID()
	if err != nil {
		t.Fatalf("GetX509SVID() error = %v", err)
	}
	if own.ID.String() != trialHost {
		t.Fatalf("the host is %s, want %s", own.ID, trialHost)
	}

	// SPIRE's certificates are valid at the real time, so this resource
	// verifies at the real time. The issuer stays the synthetic one.
	tr := &trial{
		mounted: &mounted{network: mcptest.NewNetwork(t), clock: mcptest.NewClock(time.Now()), audit: &auditLog{}, bound: bound},
		source:  x509Source,
		hostID:  own.ID,
	}
	tr.token = oneToken(t, mcptest.NewIssuer(t, tr.network, issuerURL, tr.clock))

	// The listener asks for a certificate and accepts any, like a host
	// that also serves callers without one. The verifier decides.
	serverTLS := tlsconfig.TLSServerConfig(x509Source)
	serverTLS.ClientAuth = tls.RequestClientCert
	listener, err := tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	address := listener.Addr().String()
	tr.endpoint = "https://" + address + "/mcp"

	mux := http.NewServeMux()
	mux.Handle("/mcp", tr.mounted.endpoint(t, x509Source, time.Now, address))
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Serve() error = %v", err)
		}
	})

	return tr
}

// as runs a copy of this test binary as another user and returns what it
// reports. SPIRE decides which workload the copy is from that user. The
// extra environment is added to the copy's.
func (tr *trial) as(t *testing.T, uid uint32, extra ...string) report {
	t.Helper()

	// The binary is this test's own, started again with one test
	// selected.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run", "^TestSpireTrialWorkload$", "-test.count=1")
	cmd.Env = append(os.Environ(), envEndpoint+"="+tr.endpoint, envToken+"="+tr.token)
	cmd.Env = append(cmd.Env, extra...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid}}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the workload run as user %d failed: %v\n%s", uid, err, out)
	}

	for line := range strings.Lines(string(out)) {
		text, found := strings.CutPrefix(strings.TrimSpace(line), reportPrefix)
		if !found {
			continue
		}
		var got report
		if err := json.Unmarshal([]byte(text), &got); err != nil {
			t.Fatalf("report %s does not decode: %v", text, err)
		}

		return got
	}
	t.Fatalf("the workload run as user %d reported nothing:\n%s", uid, out)

	return report{}
}

// TestSpireTrial is the live trial. Two processes that differ only in
// the user they run as, and so in the identity SPIRE gives them, call the
// host with the same token. The handler and the audit name each as
// itself. A process SPIRE gives nothing, a caller with no certificate and
// a caller whose certificate SPIRE did not issue are never seen as
// either.
func TestSpireTrial(t *testing.T) {
	tr := startTrial(t, "")

	for _, tt := range []struct {
		name string
		uid  uint32
		want string
	}{
		{name: "the first workload", uid: uidA, want: trialA},
		{name: "the second workload", uid: uidB, want: trialB},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := tr.as(t, tt.uid)
			if got.Own != tt.want {
				t.Errorf("SPIRE gave user %d the identity %q, want %q", tt.uid, got.Own, tt.want)
			}
			if got.Seen != tt.want {
				t.Errorf("the handler saw %q, want %q", got.Seen, tt.want)
			}
			if audited := tr.audit.last(); audited != tt.want {
				t.Errorf("the audit names workload %q, want %q", audited, tt.want)
			}
		})
	}

	t.Run("a process SPIRE has no entry for gets no identity", func(t *testing.T) {
		if got := tr.as(t, uidUnknown); got.Own != none || got.Seen != "" {
			t.Errorf("report = %+v, want no identity and no call", got)
		}
	})

	t.Run("a caller with no certificate is no workload", func(t *testing.T) {
		client := &http.Client{Transport: &http.Transport{
			TLSClientConfig: tlsconfig.TLSClientConfig(tr.source, tlsconfig.AuthorizeID(tr.hostID)),
		}}
		if got := tr.ask(t, tr.endpoint, client); got != none {
			t.Errorf("the handler saw %q, want %q", got, none)
		}
	})

	t.Run("a certificate SPIRE did not issue is refused", func(t *testing.T) {
		// The same trust domain name and the first workload's ID, from
		// an authority made here.
		forged := mcptest.NewWorkloadCA(t, trialDomain, tr.clock).SVID(t, "/agent-a", time.Hour)
		clientTLS := tlsconfig.TLSClientConfig(tr.source, tlsconfig.AuthorizeID(tr.hostID))
		clientTLS.Certificates = []tls.Certificate{*forged}
		client := mcptest.WithBearer(&http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}, tr.token)

		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, tr.endpoint, http.NoBody)
		if err != nil {
			t.Fatalf("NewRequest() error = %v", err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Do() error = %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusForbidden || resp.Header.Get("WWW-Authenticate") != "" {
			t.Errorf(
				"status = %d with challenge %q, want %d and no challenge",
				resp.StatusCode,
				resp.Header.Get("WWW-Authenticate"),
				http.StatusForbidden,
			)
		}
	})
}

// TestSpireTrialWorkload is not a test of its own. It is what
// [TestSpireTrial] starts as another user: it takes whatever identity
// SPIRE gives this process, calls the host with it, and reports.
func TestSpireTrialWorkload(t *testing.T) {
	endpoint := os.Getenv(envEndpoint)
	if endpoint == "" {
		t.Skip("started only by TestSpireTrial")
	}

	x509Source, err := source(t.Context())
	if err != nil {
		// No identity is a result, not a failure: the host decides what
		// it expected.
		say(t, &report{Own: none})

		return
	}
	defer x509Source.Close()
	own, err := x509Source.GetX509SVID()
	if err != nil {
		t.Fatalf("GetX509SVID() error = %v", err)
	}

	address := strings.TrimSuffix(strings.TrimPrefix(endpoint, "https://"), "/mcp")
	if _, _, err := net.SplitHostPort(address); err != nil {
		t.Fatalf("endpoint %q: %v", endpoint, err)
	}
	hostID := tlsconfig.AuthorizeID(spiffeid.RequireFromString(trialHost))
	// connecting returns a client that makes its own connections, so
	// each use is a new handshake with whatever certificate it presents.
	connecting := func(config *tls.Config) *http.Client {
		return &http.Client{Transport: &http.Transport{TLSClientConfig: config, DisableKeepAlives: true}}
	}
	current := connecting(tlsconfig.MTLSClientConfig(x509Source, x509Source, hostID))
	m := &mounted{token: os.Getenv(envToken)}

	out := report{Own: own.ID.String()}
	out.Seen, out.Refused = m.try(t, endpoint, current)
	if os.Getenv(envRotate) == "" {
		say(t, &out)

		return
	}

	// Stay until SPIRE replaces the SVID. The source follows the agent,
	// so the same client presents the new one on its next connection.
	deadline := time.Now().Add(rotationWait)
	for own.Certificates[0].SerialNumber.Cmp(latest(t, x509Source).Certificates[0].SerialNumber) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("SPIRE did not replace the SVID within %s", rotationWait)
		}
		time.Sleep(time.Second)
	}
	out.Rotated = latest(t, x509Source).ID == own.ID
	out.SeenRotated, _ = m.try(t, endpoint, current)

	// The replaced SVID, presented on purpose. Rotation does not revoke
	// it: it is good until it expires, and not after.
	oldTLS := tlsconfig.TLSClientConfig(x509Source, hostID)
	oldTLS.Certificates = []tls.Certificate{{Certificate: raw(own.Certificates), PrivateKey: own.PrivateKey, Leaf: own.Certificates[0]}}
	old := connecting(oldTLS)
	out.SeenOld, _ = m.try(t, endpoint, old)

	time.Sleep(time.Until(own.Certificates[0].NotAfter.Add(2 * time.Second)))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, http.NoBody)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	resp, err := mcptest.WithBearer(old, m.token).Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer resp.Body.Close()
	out.ExpiredStatus = resp.StatusCode

	say(t, &out)
}

// latest returns the SVID the source holds now.
func latest(t *testing.T, x509Source *workloadapi.X509Source) *x509svid.SVID {
	t.Helper()

	svid, err := x509Source.GetX509SVID()
	if err != nil {
		t.Fatalf("GetX509SVID() error = %v", err)
	}

	return svid
}

// raw returns a chain as TLS presents it.
func raw(chain []*x509.Certificate) [][]byte {
	out := make([][]byte, 0, len(chain))
	for _, certificate := range chain {
		out = append(out, certificate.Raw)
	}

	return out
}

// TestSpireTrialGrant is the live trial of a grant bound to a workload.
// The host's policy serves the first workload only. Both workloads call
// with the same token, and the first stays while SPIRE replaces its SVID.
func TestSpireTrialGrant(t *testing.T) {
	tr := startTrial(t, trialA)

	t.Run("the other workload is denied with the same token", func(t *testing.T) {
		got := tr.as(t, uidB)
		if got.Own != trialB || got.Seen != "" || got.Refused == "" {
			t.Errorf("report = %+v, want %s denied", got, trialB)
		}
		if strings.Contains(got.Refused, reasonWrongWorkload) || strings.Contains(got.Refused, "spiffe://") {
			t.Errorf("the refusal %q tells the caller the policy's reason or a workload", got.Refused)
		}
		if reason, audited := tr.audit.lastReason(), tr.audit.last(); reason != reasonWrongWorkload || audited != trialB {
			t.Errorf("audit = %q for workload %q, want %q for %q", reason, audited, reasonWrongWorkload, trialB)
		}
	})

	t.Run("a caller with no certificate is denied", func(t *testing.T) {
		client := &http.Client{Transport: &http.Transport{
			TLSClientConfig: tlsconfig.TLSClientConfig(tr.source, tlsconfig.AuthorizeID(tr.hostID)),
		}}
		if seen, refusal := tr.try(t, tr.endpoint, client); seen != "" || refusal == "" {
			t.Errorf("the handler saw %q (refusal %q), want the call denied", seen, refusal)
		}
		if reason, audited := tr.audit.lastReason(), tr.audit.last(); reason != reasonWrongWorkload || audited != "" {
			t.Errorf("audit = %q for workload %q, want %q for none", reason, audited, reasonWrongWorkload)
		}
	})

	t.Run("the bound workload is served across a rotation", func(t *testing.T) {
		got := tr.as(t, uidA, envRotate+"=1")
		if got.Own != trialA || got.Seen != trialA || got.Refused != "" {
			t.Errorf("report = %+v, want %s served", got, trialA)
		}
		if !got.Rotated || got.SeenRotated != trialA {
			t.Errorf("rotated = %t and the handler then saw %q, want a new SVID seen as %q", got.Rotated, got.SeenRotated, trialA)
		}
		// Rotation is not revocation.
		if got.SeenOld != trialA {
			t.Errorf("with the replaced SVID before it expired the handler saw %q, want %q", got.SeenOld, trialA)
		}
		if got.ExpiredStatus != http.StatusForbidden {
			t.Errorf("status with the replaced SVID after it expired = %d, want %d", got.ExpiredStatus, http.StatusForbidden)
		}
	})
}

// say writes a report where the host reads it.
func say(t *testing.T, r *report) {
	t.Helper()

	var line bytes.Buffer
	line.WriteString(reportPrefix)
	if err := json.NewEncoder(&line).Encode(r); err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	fmt.Print(line.String())
}
