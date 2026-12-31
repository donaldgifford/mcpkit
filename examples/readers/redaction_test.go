package readers_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit/examples/readers"
)

// Sentinels are planted where a leak would start. None may appear in
// anything a caller receives or in an audit event.
const (
	sentinelHiddenTitle = "SENTINEL-HIDDEN-TITLE"
	sentinelHiddenText  = "SENTINEL-HIDDEN-TEXT"
	sentinelBackend     = "SENTINEL-BACKEND-ERROR"
	sentinelPassword    = "SENTINEL-PASSWORD"
	// These two are the caller's own input. Echoing them back to the
	// caller is harmless; recording them in the audit trail is not.
	sentinelArgument = "SENTINEL-ARGUMENT"
	sentinelToolName = "SENTINEL-TOOL-NAME"
)

// wireTap records every response the client receives: status, headers and
// body.
type wireTap struct {
	base http.RoundTripper

	mu       sync.Mutex
	captured bytes.Buffer
}

func (w *wireTap) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := w.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	body, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))

	w.mu.Lock()
	defer w.mu.Unlock()

	fmt.Fprintf(&w.captured, "%s\n", resp.Status)
	if err := resp.Header.Write(&w.captured); err != nil {
		return nil, err
	}
	w.captured.Write(body)
	w.captured.WriteByte('\n')

	return resp, nil
}

func (w *wireTap) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.captured.String()
}

// TestNothingSensitiveLeavesTheServer provokes every kind of refusal and
// failure, then scans all the responses, the errors the client saw and the
// audit trail for planted secrets and for the tokens themselves.
func TestNothingSensitiveLeavesTheServer(t *testing.T) {
	t.Parallel()

	docs := readers.NewDocStore(
		readers.Membership{reader(readers.ReaderA): {"alpha"}},
		readers.Document{Repo: "alpha", ID: "runbook", Title: "Alpha runbook", Text: "alpha text"},
		readers.Document{Repo: "alpha", ID: "broken", Title: "Broken", Text: "unreachable"},
		readers.Document{Repo: "beta", ID: "design", Title: sentinelHiddenTitle, Text: sentinelHiddenText},
	)
	docs.Fail("alpha", "broken", errors.New(sentinelBackend+": dial postgres://svc:"+sentinelPassword+"@db.internal/alpha"))
	f := newFixture(t, docs, nil)

	tap := &wireTap{base: f.client.Transport}
	f.client = &http.Client{Transport: tap, CheckRedirect: f.client.CheckRedirect, Timeout: f.client.Timeout}

	valid := f.issuer.AccessToken(t, docsToken(readers.ReaderA))
	expiredSpec := docsToken(readers.ReaderA)
	expiredSpec.TTL = -time.Minute
	expired := f.issuer.AccessToken(t, expiredSpec)
	idToken := f.issuer.IDToken(t, docsToken(readers.ReaderA))
	wrongAudience := f.issuer.AccessToken(t, guardianToken(readers.ReaderA))
	tokens := []string{valid, expired, idToken, wrongAudience}

	session := f.connectWith(t, readers.DocsURL, valid)
	var clientErrors []string
	note := func(err error) {
		if err != nil {
			clientErrors = append(clientErrors, err.Error())
		}
	}

	// A control: the caller's own document does come back, so the tap and
	// the scan below can see response bodies.
	own, err := session.CallTool(t.Context(), getDocument("alpha", "runbook"))
	if err != nil || own.IsError {
		t.Fatalf("CallTool(own) = %+v, %v; want the document", own, err)
	}

	for _, params := range []*sdk.CallToolParams{
		getDocument("beta", "design"),  // hidden
		getDocument("alpha", "broken"), // the backend fails
		{Name: "get_document", Arguments: map[string]any{"repo": 7, "id": sentinelArgument}}, // malformed
		{Name: sentinelToolName}, // unknown tool
	} {
		result, callErr := session.CallTool(t.Context(), params)
		note(callErr)
		if callErr == nil && !result.IsError {
			t.Errorf("CallTool(%s %v) succeeded, want a refusal", params.Name, params.Arguments)
		}
	}
	for _, uri := range []string{"docs://beta/design", "docs://alpha/broken"} {
		_, readErr := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri})
		if readErr == nil {
			t.Errorf("ReadResource(%s) succeeded, want a refusal", uri)
		}
		note(readErr)
	}
	for _, token := range []string{expired, idToken, wrongAudience} {
		call := &rawCall{url: readers.DocsURL, token: token, tool: "get_document", arguments: map[string]any{}}
		if got := call.send(t.Context(), t, f.client); got.status != http.StatusUnauthorized {
			t.Errorf("POST with a bad token status = %d, want 401", got.status)
		}
	}

	seenByClient := tap.String() + strings.Join(clientErrors, "\n")
	if !strings.Contains(seenByClient, "alpha text") {
		t.Fatal("the capture does not hold the caller's own document, so the scan below proves nothing")
	}
	events := f.audit.all()
	if len(events) != 7 {
		t.Errorf("audit events = %d, want 7: one per dispatched call", len(events))
	}
	audited := fmt.Sprintf("%+v", events)

	secrets := make([]string, 0, 4+2*len(tokens))
	secrets = append(secrets, sentinelHiddenTitle, sentinelHiddenText, sentinelBackend, sentinelPassword)
	for _, token := range tokens {
		// The whole token, and its signature on its own.
		secrets = append(secrets, token, token[strings.LastIndex(token, ".")+1:])
	}
	for _, secret := range secrets {
		if strings.Contains(seenByClient, secret) {
			t.Errorf("a response or client error contains %q", abbreviate(secret))
		}
		if strings.Contains(audited, secret) {
			t.Errorf("the audit trail contains %q", abbreviate(secret))
		}
	}
	for _, input := range []string{sentinelArgument, sentinelToolName} {
		if strings.Contains(audited, input) {
			t.Errorf("the audit trail contains caller input %q", input)
		}
	}

	// The failure is still traceable: the client holds a reference that
	// names an audit event.
	failed, err := session.CallTool(t.Context(), getDocument("alpha", "broken"))
	if err != nil {
		t.Fatalf("CallTool(broken) error = %v", err)
	}
	_, reference, found := strings.Cut(text(t, failed), "(reference ")
	reference = strings.TrimSuffix(reference, ")")
	if !found || reference == "" {
		t.Fatalf("failure text = %q, want a reference to the audit event", text(t, failed))
	}
	matched := false
	for _, event := range f.audit.all() {
		matched = matched || event.ID == reference
	}
	if !matched {
		t.Errorf("no audit event has the ID %q the client was given", reference)
	}
}

// abbreviate keeps a long secret, such as a token, out of test output.
func abbreviate(secret string) string {
	if len(secret) > 32 {
		return secret[:12] + "..."
	}

	return secret
}
