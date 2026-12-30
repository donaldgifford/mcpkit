package readers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/mcptest"
)

// runIssuer is the disposable issuer [Run] starts.
const runIssuer = "https://id.example.test/realms/lab"

// Run starts both resources and a disposable issuer on loopback listeners,
// makes the calls a client would make, and writes what happened to w.
//
// Everything is in process: the keys and certificates are generated for
// the run, the hostnames resolve only inside it, and the data is
// synthetic. The output is the same on every run.
func Run(ctx context.Context, w io.Writer) (err error) {
	network, err := mcptest.StartNetwork()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, network.Close()) }()

	clock := mcptest.NewClock(time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC))
	issuer, err := mcptest.StartIssuer(ctx, network, runIssuer, clock)
	if err != nil {
		return err
	}

	docs, controls := SyntheticData(runIssuer)
	audit := &auditCount{}
	mux := http.NewServeMux()
	err = Mount(mux, &Options{
		IssuerURL:  runIssuer,
		HTTPClient: network.Client(),
		Now:        clock.Now,
		Audit:      audit,
	}, docs, controls)
	if err != nil {
		return err
	}
	if err := network.Start(ctx, mux, "docs.example.test", "guardian.example.test"); err != nil {
		return err
	}

	r := &runner{ctx: ctx, w: w, issuer: issuer, client: network.Client()}
	defer r.close()

	r.printf("Two read-only MCP resources that trust one issuer. All data is synthetic.\n")
	r.docs()
	r.guardian()
	r.printf("\naudit: %d calls dispatched, %d denied by policy\n", audit.calls.Load(), audit.denied.Load())
	r.printf("storage: %d document reads, %d control reads\n", docs.Reads(), controls.Reads())

	return r.err
}

// auditCount is an AuditSink that counts events. A real sink would write
// them somewhere durable.
type auditCount struct {
	calls  atomic.Int64
	denied atomic.Int64
}

func (a *auditCount) Record(_ context.Context, event *mcpkit.AuditEvent) {
	a.calls.Add(1)
	if event.Decision == mcpkit.DecisionDeny {
		a.denied.Add(1)
	}
}

// runner makes the calls and writes the transcript. The first failure
// stops the output and is returned by [Run].
type runner struct {
	ctx      context.Context //nolint:containedctx // one run, one context
	w        io.Writer
	issuer   *mcptest.Issuer
	client   *http.Client
	sessions []*sdk.ClientSession
	err      error
}

// holds describes the access token of subject for one resource.
func holds(subject, audience string, scopes ...string) *mcptest.TokenSpec {
	return &mcptest.TokenSpec{
		Subject:  subject,
		ClientID: "example-agent",
		Audience: []string{audience},
		Scopes:   scopes,
	}
}

func (r *runner) docs() {
	readerA := holds(ReaderA, DocsURL, DocsScope)

	r.printf("\ndocs.example.test\n")
	r.line("no token", r.refusal(DocsURL, ""))

	a := r.connect(DocsURL, readerA)
	r.line("reader-a: get_document alpha/runbook", r.document(a, "alpha", "runbook"))
	r.line("reader-a: get_document beta/design", r.document(a, "beta", "design"))
	r.line("reader-a: read docs://alpha/runbook", r.read(a, "docs://alpha/runbook"))
	r.line("reader-a: read docs://beta/design", r.read(a, "docs://beta/design"))

	b := r.connect(DocsURL, holds(ReaderB, DocsURL, DocsScope))
	r.line("reader-b: get_document beta/design", r.document(b, "beta", "design"))

	r.line("reader-a's ID token", r.refusal(DocsURL, r.sign(r.issuer.SignIDToken, readerA)))
	r.line("reader-a without docs:read",
		r.refusal(DocsURL, r.sign(r.issuer.SignAccessToken, holds(ReaderA, DocsURL, "profile:read"))))
}

func (r *runner) guardian() {
	r.printf("\nguardian.example.test\n")
	r.line("reader-a's Docs token",
		r.refusal(GuardianURL, r.sign(r.issuer.SignAccessToken, holds(ReaderA, DocsURL, DocsScope))))

	a := r.connect(GuardianURL, holds(AuditorA, GuardianURL, GuardianScope))
	r.line("auditor-a: get_summary", r.summary(a))
	b := r.connect(GuardianURL, holds(AuditorB, GuardianURL, GuardianScope))
	r.line("auditor-b: get_summary", r.summary(b))

	r.line("auditor-a: list_findings alpha", r.findings(a, "alpha"))
	granted := r.connect(GuardianURL, holds(AuditorA, GuardianURL, GuardianScope, FindingsScope))
	r.line("auditor-a with compliance:findings: list_findings alpha", r.findings(granted, "alpha"))
	r.line("auditor-a with compliance:findings: list_findings beta", r.findings(granted, "beta"))
}

func (r *runner) printf(format string, args ...any) {
	if r.err != nil {
		return
	}
	_, r.err = fmt.Fprintf(r.w, format, args...)
}

func (r *runner) line(label, outcome string) {
	r.printf("  %-56s %s\n", label, outcome)
}

// fail records the first failure and returns a placeholder outcome.
func (r *runner) fail(err error) string {
	if r.err == nil {
		r.err = err
	}

	return "failed"
}

func (r *runner) close() {
	for _, session := range r.sessions {
		// The run is over and its output is written; a close error has
		// nothing to add.
		_ = session.Close() //nolint:errcheck // see above
	}
}

func (r *runner) sign(sign func(*mcptest.TokenSpec) (string, error), spec *mcptest.TokenSpec) string {
	token, err := sign(spec)
	if err != nil {
		r.fail(err)
	}

	return token
}

// connect opens an MCP session as the holder of spec.
func (r *runner) connect(resourceURL string, spec *mcptest.TokenSpec) *sdk.ClientSession {
	if r.err != nil {
		return nil
	}

	client := sdk.NewClient(&sdk.Implementation{Name: "readers-example", Version: "v0.0.0"}, nil)
	session, err := client.Connect(r.ctx, &sdk.StreamableClientTransport{
		Endpoint:             resourceURL,
		HTTPClient:           mcptest.WithBearer(r.client, r.sign(r.issuer.SignAccessToken, spec)),
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		r.fail(err)

		return nil
	}
	r.sessions = append(r.sessions, session)

	return session
}

var challengeParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

// refusal sends a request the resource must refuse and describes the
// refusal. An empty token sends no credential.
func (r *runner) refusal(resourceURL, token string) string {
	if r.err != nil {
		return ""
	}

	req, err := http.NewRequestWithContext(r.ctx, http.MethodPost, resourceURL, strings.NewReader("{}"))
	if err != nil {
		return r.fail(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return r.fail(err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			r.fail(closeErr)
		}
	}()
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return r.fail(fmt.Errorf("%s answered %d to a request it must refuse", resourceURL, resp.StatusCode))
	}

	params := make(map[string]string)
	for _, match := range challengeParam.FindAllStringSubmatch(resp.Header.Get("WWW-Authenticate"), -1) {
		params[match[1]] = match[2]
	}
	if code := params["error"]; code != "" {
		return fmt.Sprintf("%d %s", resp.StatusCode, code)
	}

	return fmt.Sprintf("%d, metadata at %s", resp.StatusCode, params["resource_metadata"])
}

// call runs a tool and decodes its output into out. It returns a
// description of the refusal when the tool reports one.
func (r *runner) call(session *sdk.ClientSession, name string, arguments map[string]any, out any) (refused string, ok bool) {
	if r.err != nil {
		return "", false
	}

	result, err := session.CallTool(r.ctx, &sdk.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		return r.fail(err), false
	}
	if result.IsError {
		message := "error"
		if len(result.Content) > 0 {
			if block, isText := result.Content[0].(*sdk.TextContent); isText {
				// A denial ends with a reference to its audit event,
				// which differs on every run.
				message, _, _ = strings.Cut(block.Text, " (reference ")
			}
		}

		return message, false
	}

	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return r.fail(err), false
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return r.fail(err), false
	}

	return "", true
}

func (r *runner) document(session *sdk.ClientSession, repo, id string) string {
	var doc Document
	if refused, ok := r.call(session, "get_document", map[string]any{"repo": repo, "id": id}, &doc); !ok {
		return refused
	}

	return "ok: " + doc.Title
}

func (r *runner) summary(session *sdk.ClientSession) string {
	var summary Summary
	if refused, ok := r.call(session, "get_summary", map[string]any{}, &summary); !ok {
		return refused
	}

	return fmt.Sprintf("ok: %v %d passing, %d failing", summary.Repositories, summary.Passing, summary.Failing)
}

func (r *runner) findings(session *sdk.ClientSession, repo string) string {
	var findings Findings
	if refused, ok := r.call(session, "list_findings", map[string]any{"repository": repo}, &findings); !ok {
		return refused
	}

	return fmt.Sprintf("ok: %v", findings.Controls)
}

func (r *runner) read(session *sdk.ClientSession, uri string) string {
	if r.err != nil {
		return ""
	}

	result, err := session.ReadResource(r.ctx, &sdk.ReadResourceParams{URI: uri})
	var wire *jsonrpc.Error
	switch {
	case errors.As(err, &wire):
		// Hidden, missing and failed reads all look like this.
		return "not found"
	case err != nil:
		return r.fail(err)
	case len(result.Contents) != 1:
		return r.fail(fmt.Errorf("read %s: got %d contents, want 1", uri, len(result.Contents)))
	}

	return fmt.Sprintf("ok: %d bytes of %s", len(result.Contents[0].Text), result.Contents[0].MIMEType)
}
