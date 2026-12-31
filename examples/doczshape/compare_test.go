package doczshape_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/donaldgifford/mcpkit/examples/doczshape"
)

// request is one HTTP request sent, unchanged, to both hosts.
type request struct {
	// method defaults to POST and path to the MCP endpoint.
	method string
	path   string
	// token names one of the world's tokens. Empty sends no Authorization
	// header.
	token  string
	origin string
	// rpc is the JSON-RPC method. Empty sends no body.
	rpc string
	// name is the tool or the resource URI of a call or a read.
	name string
	args map[string]any
}

const (
	rpcCallTool     = "tools/call"
	rpcReadResource = "resources/read"
	rpcListTools    = "tools/list"
	protocolVersion = "2026-07-28"
)

func (r *request) build(t *testing.T, tokens map[string]string) *http.Request {
	t.Helper()

	method := r.method
	if method == "" {
		method = http.MethodPost
	}
	path := r.path
	if path == "" {
		path = "/mcp"
	}

	var body io.Reader = http.NoBody
	if r.rpc != "" {
		params := map[string]any{"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    protocolVersion,
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}}
		switch r.rpc {
		case rpcCallTool:
			params["name"] = r.name
			params["arguments"] = r.args
		case rpcReadResource:
			params["uri"] = r.name
		}
		payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": r.rpc, "params": params})
		if err != nil {
			t.Fatalf("encoding the request: %v", err)
		}
		body = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(t.Context(), method, "https://"+hostName+path, body)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	if r.rpc != "" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", protocolVersion)
		req.Header.Set("Mcp-Method", r.rpc)
		if r.rpc == rpcCallTool || r.rpc == rpcReadResource {
			req.Header.Set("Mcp-Name", r.name)
		}
	}
	if r.token != "" {
		token, known := tokens[r.token]
		if !known {
			t.Fatalf("the world has no token called %q", r.token)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if r.origin != "" {
		req.Header.Set("Origin", r.origin)
	}

	return req
}

// comparedHeaders are the response headers that are part of the contract.
// Any other header is not compared.
var comparedHeaders = []string{"Allow", "Cache-Control", "Retry-After"}

// send performs req against one host and returns the answer in the form
// that is compared: the status, the contract headers, the body and how
// many reads reached the store.
func (s *side) send(t *testing.T, req *http.Request) map[string]any {
	t.Helper()

	readsBefore := s.store.Reads()
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s error = %v", req.Method, req.URL, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("Body.Close() error = %v", closeErr)
		}
	}()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response body: %v", err)
	}

	headers := map[string]any{}
	for _, name := range comparedHeaders {
		if value := resp.Header.Get(name); value != "" {
			headers[name] = value
		}
	}
	mediaType := ""
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err = mime.ParseMediaType(contentType)
		if err != nil {
			t.Fatalf("Content-Type %q: %v", contentType, err)
		}
		headers["Content-Type"] = mediaType
	}
	if challenge := resp.Header.Get("WWW-Authenticate"); challenge != "" {
		headers["WWW-Authenticate"] = parseChallenge(challenge)
	}

	return map[string]any{
		"status":     json.Number(fmt.Sprint(resp.StatusCode)),
		"headers":    headers,
		"body":       normalize(decodeBody(t, mediaType, raw)),
		"storeReads": json.Number(fmt.Sprint(s.store.Reads() - readsBefore)),
	}
}

var challengeParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

// parseChallenge splits a WWW-Authenticate value into its scheme and
// parameters, so that parameter order is not compared.
func parseChallenge(challenge string) map[string]any {
	scheme, _, _ := strings.Cut(challenge, " ")
	parsed := map[string]any{"scheme": scheme}
	for _, match := range challengeParam.FindAllStringSubmatch(challenge, -1) {
		parsed[match[1]] = match[2]
	}

	return parsed
}

// decodeBody returns the body as decoded JSON when it is JSON, with or
// without server-sent event framing, and as text otherwise.
func decodeBody(t *testing.T, mediaType string, raw []byte) any {
	t.Helper()

	payload := raw
	switch mediaType {
	case "application/json":
	case "text/event-stream":
		var data [][]byte
		for line := range bytes.Lines(raw) {
			if rest, found := bytes.CutPrefix(line, []byte("data:")); found {
				data = append(data, bytes.TrimSpace(rest))
			}
		}
		if len(data) != 1 {
			t.Fatalf("event stream carries %d messages, want 1: %s", len(data), raw)
		}
		payload = data[0]
	default:
		return strings.TrimSpace(string(raw))
	}

	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("body is not JSON: %v: %s", err, raw)
	}

	return decoded
}

var reference = regexp.MustCompile(`\(reference [A-Z0-9]+\)`)

// normalize removes what may differ without the contract differing: the
// order of a catalog listing, the order of a schema's required list and
// the random audit reference in an error text. The order of a result's
// content blocks is contract and is left alone.
func normalize(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			child = normalize(child)
			if list, ok := child.([]any); ok {
				switch key {
				case "tools", "resourceTemplates":
					sort.SliceStable(list, func(i, j int) bool { return nameOf(list[i]) < nameOf(list[j]) })
				case "required":
					sort.SliceStable(list, func(i, j int) bool { return fmt.Sprint(list[i]) < fmt.Sprint(list[j]) })
				}
			}
			v[key] = child
		}

		return v
	case []any:
		for i := range v {
			v[i] = normalize(v[i])
		}

		return v
	case string:
		return reference.ReplaceAllString(v, "(reference <id>)")
	default:
		return value
	}
}

func nameOf(entry any) string {
	object, _ := entry.(map[string]any)
	name, _ := object["name"].(string)

	return name
}

// difference is one place where the two answers are not the same.
type difference struct {
	// pointer is the JSON pointer of the place in the compared form.
	pointer string
	legacy  string
	kit     string
}

const absent = "<absent>"

// compare returns every difference between the two answers.
func compare(pointer string, legacy, kit any) []difference {
	legacyObject, legacyIsObject := legacy.(map[string]any)
	kitObject, kitIsObject := kit.(map[string]any)
	if legacyIsObject && kitIsObject {
		keys := make([]string, 0, len(legacyObject)+len(kitObject))
		for key := range legacyObject {
			keys = append(keys, key)
		}
		for key := range kitObject {
			if _, both := legacyObject[key]; !both {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)

		found := make([]difference, 0, len(keys))
		for _, key := range keys {
			escaped := strings.NewReplacer("~", "~0", "/", "~1").Replace(key)
			found = append(found, compareMember(pointer+"/"+escaped, legacyObject, kitObject, key)...)
		}

		return found
	}

	legacyList, legacyIsList := legacy.([]any)
	kitList, kitIsList := kit.([]any)
	if legacyIsList && kitIsList {
		found := make([]difference, 0, max(len(legacyList), len(kitList)))
		for i := range max(len(legacyList), len(kitList)) {
			at := fmt.Sprintf("%s/%d", pointer, i)
			switch {
			case i >= len(legacyList):
				found = append(found, difference{pointer: at, legacy: absent, kit: render(kitList[i])})
			case i >= len(kitList):
				found = append(found, difference{pointer: at, legacy: render(legacyList[i]), kit: absent})
			default:
				found = append(found, compare(at, legacyList[i], kitList[i])...)
			}
		}

		return found
	}

	if render(legacy) == render(kit) {
		return nil
	}

	return []difference{{pointer: pointer, legacy: render(legacy), kit: render(kit)}}
}

func compareMember(pointer string, legacy, kit map[string]any, key string) []difference {
	legacyValue, inLegacy := legacy[key]
	kitValue, inKit := kit[key]
	switch {
	case !inLegacy:
		return []difference{{pointer: pointer, legacy: absent, kit: render(kitValue)}}
	case !inKit:
		return []difference{{pointer: pointer, legacy: render(legacyValue), kit: absent}}
	default:
		return compare(pointer, legacyValue, kitValue)
	}
}

// render is the canonical JSON of a compared value.
func render(value any) string {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return fmt.Sprintf("<unencodable: %v>", err)
	}

	return strings.TrimSuffix(encoded.String(), "\n")
}

// both sends one request to each host and returns the two answers.
func (w *world) both(t *testing.T, r *request) (legacy, kit map[string]any) {
	t.Helper()

	return w.sides[doczshape.ModeLegacy].send(t, r.build(t, w.tokens)), w.sides[doczshape.ModeMCPKit].send(t, r.build(t, w.tokens))
}
