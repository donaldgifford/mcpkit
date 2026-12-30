package boop

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit/examples/boop/internal/boopapi"
	"github.com/donaldgifford/mcpkit/examples/boop/internal/boopmcp"
)

// The contract's Finding is one generated type, whichever tool returns
// it: the list of one tool and the buckets of the other share it.
var (
	_ []boopmcp.Finding = boopmcp.ListFindingsOutput{}.Items
	_ []boopmcp.Finding = boopmcp.SecurityBucket{}.Top
)

// shape records how a type encodes to JSON: one entry per property, by
// its path, saying what it holds and whether it may be left out. It
// leaves out what two generators may differ in without changing the
// JSON: the Go names, the width of an integer and the name of a type.
func shape(t reflect.Type, path string, out map[string]string) {
	switch {
	case t == reflect.TypeFor[time.Time]():
		out[path] += "time"
	case t.Kind() == reflect.Pointer:
		out[path] += "nullable "
		shape(t.Elem(), path, out)
	case t.Kind() == reflect.Slice:
		out[path] += "list of "
		shape(t.Elem(), path, out)
	case t.Kind() == reflect.Struct:
		out[path] += "object"
		for field := range t.Fields() {
			name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
			at := path + "." + name
			// omitempty and omitzero both mean the property may be absent.
			if strings.Contains(options, "omit") {
				out[at] = "optional "
			}
			shape(field.Type, at, out)
		}
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64:
		out[path] += "integer"
	default:
		out[path] += t.Kind().String()
	}
}

func shapeOf[T any]() map[string]string {
	out := make(map[string]string)
	shape(reflect.TypeFor[T](), "", out)

	return out
}

// TestTheTwoModelsDescribeTheSameJSON compares the models Boop generates
// with oapi-codegen and the ones mcpkit generates from the same contract:
// the same properties, each holding the same kind of value, nullable and
// optional in the same places. It is what makes a host's existing models
// usable behind the generated bindings.
func TestTheTwoModelsDescribeTheSameJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		host, mcp map[string]string
		// properties is how many the pair has, nested ones included, so
		// that a comparison of nothing with nothing does not pass.
		properties int
	}{
		{name: "FindingList", host: shapeOf[boopapi.FindingList](), mcp: shapeOf[boopmcp.FindingList](), properties: 25},
		{name: "RepositorySecurity", host: shapeOf[boopapi.RepositorySecurity](), mcp: shapeOf[boopmcp.RepositorySecurity](), properties: 36},
		{name: "the filters of listFindings", host: shapeOf[boopapi.ListFindingsParams](), mcp: shapeOf[boopmcp.ListFindingsInput](), properties: 14},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The root is not a property.
			if got := len(tt.host) - 1; got != tt.properties {
				t.Errorf("the host's model has %d properties, want %d", got, tt.properties)
			}
			for _, path := range slices.Sorted(maps.Keys(tt.host)) {
				if got, ok := tt.mcp[path]; !ok || got != tt.host[path] {
					t.Errorf("%s is %q in the host's model and %q in the generated one", path, tt.host[path], got)
				}
			}
			for _, path := range slices.Sorted(maps.Keys(tt.mcp)) {
				if _, ok := tt.host[path]; !ok {
					t.Errorf("%s is in the generated model and not in the host's", path)
				}
			}
		})
	}
}

// canonical returns JSON with the members of every object in one order,
// and numbers as they were written. The order of members is the one thing
// two encodings of the same value may differ in.
func canonical(t *testing.T, raw []byte) string {
	t.Helper()

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("%s is not JSON: %v", raw, err)
	}

	return string(encode(t, value))
}

func encode(t *testing.T, value any) []byte {
	t.Helper()

	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("Marshal(%T) error = %v", value, err)
	}

	return raw
}

// strict decodes JSON into a model and refuses a member the model does
// not have.
func strict[T any](t *testing.T, raw []byte) T {
	t.Helper()

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var out T
	if err := decoder.Decode(&out); err != nil {
		t.Fatalf("%s does not decode into %T: %v", raw, out, err)
	}

	return out
}

func ptr[T any](v T) *T { return &v }

// edgeFindings are findings chosen for what a careless mapping loses: an
// optional value that is there and is a zero, and one that is not there.
func edgeFindings() []boopapi.Finding {
	seen := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	return []boopapi.Finding{
		// Only what the contract requires.
		{
			Id:          1,
			Kind:        "secret",
			Severity:    SeverityUnknown,
			State:       StateOpen,
			FixState:    fixUnknown,
			Sources:     []string{},
			FirstSeenAt: seen,
			LastSeenAt:  seen,
		},
		// Every optional value there, and each one a zero.
		{
			Id: LargeID, Kind: kindVulnerability, Severity: SeverityLow, State: StateResolved, FixState: fixFixed,
			Sources: []string{sourceGrype, sourceTrivy}, FirstSeenAt: seen, LastSeenAt: seen.Add(time.Nanosecond),
			AdvisoryId: ptr(""), Bucket: ptr(""), Distro: ptr(""), Owner: ptr(""), Purl: ptr(""), PurlBase: ptr(""),
			RepoId: ptr(int64(0)), RuleId: ptr(""), Slug: ptr(""), Version: ptr(""),
			FixedBy: &boopapi.FixedBy{PrNumber: ptr(0)},
		},
		// A fix with a branch and no pull request.
		{
			Id: 3, Kev: true, Title: "t", Kind: kindVulnerability, Severity: SeverityCritical, State: StateOpen, FixState: fixFixed,
			Sources: []string{sourceTrivy}, FirstSeenAt: seen, LastSeenAt: seen, RepoId: ptr(LargeID), FixedBy: &boopapi.FixedBy{Branch: "b"},
		},
	}
}

// same checks that a value of the host's model and what the adapter made
// of it are the same JSON, and that each model reads the other's.
func same[Host, MCP any](t *testing.T, host *Host, mcp *MCP) {
	t.Helper()

	hostJSON, mcpJSON := encode(t, host), encode(t, mcp)
	if a, b := canonical(t, hostJSON), canonical(t, mcpJSON); a != b {
		t.Errorf("the adapter changed the JSON:\n host: %s\n mcp:  %s", a, b)
	}
	// Each model reads all of the other's JSON and writes it back whole.
	if a, b := canonical(t, encode(t, strict[MCP](t, hostJSON))), canonical(t, hostJSON); a != b {
		t.Errorf("the generated model does not hold the host's JSON:\n got:  %s\n want: %s", a, b)
	}
	if a, b := canonical(t, encode(t, strict[Host](t, mcpJSON))), canonical(t, mcpJSON); a != b {
		t.Errorf("the host's model does not hold the generated JSON:\n got:  %s\n want: %s", a, b)
	}
}

// TestTheAdapterKeepsTheJSON is the check on the hand-written mapping:
// whatever the store answers, the adapter's output encodes to the same
// JSON as the host's own model would have.
func TestTheAdapterKeepsTheJSON(t *testing.T) {
	t.Parallel()

	const issuer = "https://id.example.test"
	store := SyntheticStore(issuer)

	lists := map[string]boopapi.FindingList{
		"an empty last page": {Items: []boopapi.Finding{}},
		"a page with a next": {Items: edgeFindings(), NextCursor: ptr("2.0000000000000000")},
		"an empty cursor":    {Items: edgeFindings()[:1], NextCursor: ptr("")},
	}
	securities := map[string]boopapi.RepositorySecurity{
		"never computed": {RepoId: LargeID, Buckets: []boopapi.SecurityBucket{}},
		"edge findings": {
			RepoId: 1, ComputedAt: ptr(time.Time{}), DbVersion: ptr(""),
			Buckets: []boopapi.SecurityBucket{
				{
					Bucket: BucketNoFix,
					Counts: boopapi.EffectCounts{Critical: 1, High: 2, Low: 3, Medium: 4, Total: 15, Unknown: 5},
					Top:    edgeFindings(),
				},
				{Bucket: BucketOpenPR, Top: []boopapi.Finding{}},
			},
		},
	}
	for _, subject := range []string{Alice, Bob, Carol} {
		caller := Caller{Issuer: issuer, Subject: subject}
		list, err := store.listFindings(caller, &boopapi.ListFindingsParams{})
		if err != nil {
			t.Fatalf("listFindings() for %s error = %v", subject, err)
		}
		lists["the store's findings for "+subject] = list
		for _, id := range []int64{WebID, LargeID, ShopID} {
			if security, visible := store.security(caller, id); visible {
				securities["the store's buckets for "+subject+" of "+strconv.FormatInt(id, 10)] = security
			}
		}
	}
	if len(lists) != 6 || len(securities) != 5 {
		t.Fatalf("there are %d lists and %d sets of buckets to compare, want 6 and 5", len(lists), len(securities))
	}

	for name := range lists {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			host := lists[name]
			mcp := findingListFrom(&host)
			same(t, &host, &mcp)
		})
	}
	for name := range securities {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			host := securities[name]
			mcp := securityFrom(&host)
			same(t, &host, &mcp)
		})
	}
}

// TestTheAdapterKeepsTheFilters is the same check on the way in: the
// filters the store is given are the tool's input, each with its value.
func TestTheAdapterKeepsTheFilters(t *testing.T) {
	t.Parallel()

	tests := map[string]boopmcp.ListFindingsInput{
		"nothing": {},
		"everything": {
			Advisory: ptr("CVE-2026-0001"), Bucket: ptr(BucketNoFix), Cursor: ptr("2.0000000000000000"), FixState: ptr(fixFixed),
			Kev: ptr(true), Kind: ptr(kindVulnerability), Limit: ptr(int64(200)), Owner: ptr(ownerAcme), Purl: ptr("pkg:npm/tar"),
			Repo: ptr(LargeID), Severity: ptr(SeverityHigh), Source: ptr(sourceGrype), State: ptr(StateOpen), Unattached: ptr(true),
		},
		"zeros that were given": {
			Advisory: ptr(""), Bucket: ptr(""), Cursor: ptr(""), FixState: ptr(""), Kev: ptr(false), Kind: ptr(""), Limit: ptr(int64(1)),
			Owner: ptr(""), Purl: ptr(""), Repo: ptr(int64(1)), Severity: ptr(""), Source: ptr(""), State: ptr(""), Unattached: ptr(false),
		},
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			same(t, paramsFrom(&input), &input)
		})
	}
}

// TestANilRequiredListIsSentEmpty records the one place the adapter does
// not keep the host's JSON. The host's model encodes a required list it
// left nil as null, which the contract does not allow, so the adapter
// sends an empty list.
func TestANilRequiredListIsSentEmpty(t *testing.T) {
	t.Parallel()

	host := boopapi.FindingList{Items: []boopapi.Finding{{Id: 1}}}
	if got := string(encode(t, &host)); !strings.Contains(got, `"sources":null`) {
		t.Fatalf("the host's model encodes a nil list as %s, want a null to show the difference", got)
	}

	mcp := findingListFrom(&host)
	if got := string(encode(t, &mcp)); !strings.Contains(got, `"sources":[]`) || strings.Contains(got, `"sources":null`) {
		t.Errorf("the adapter sends %s, want an empty list of sources", got)
	}
	if got := string(encode(t, ptr(findingListFrom(&boopapi.FindingList{})))); !strings.Contains(got, `"items":[]`) {
		t.Errorf("the adapter sends %s for a nil page, want an empty list of items", got)
	}
}
