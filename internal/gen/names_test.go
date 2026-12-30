package gen

import "testing"

func TestGoName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want string
	}{
		{"get_compliance_summary", "GetComplianceSummary"},
		{"getSummary", "GetSummary"},
		{"RepositoryControlList", "RepositoryControlList"},
		{"id", "ID"},
		{"repository_id", "RepositoryID"},
		{"pr-url", "PrURL"},
		{"evaluated_sha", "EvaluatedSHA"},
		{"evaluated_24h", "Evaluated24h"},
		{"since.asc", "SinceAsc"},
		{"$ref", "Ref"},
		{"__private__", "Private"},
		{"HTTPStatus", "HTTPStatus"},
		// A name that starts with a digit is returned as it is, for the
		// caller to reject.
		{"9lives", "9lives"},
		{"<1d", "1d"},
		// Nothing usable is left.
		{"", ""},
		{"---", ""},
		{"é", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()

			if got := goName(tt.in); got != tt.want {
				t.Errorf("goName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestValidGoName(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{"Thing": true, "T": true, "": false, "9lives": false, "thing": false} {
		if got := validGoName(name); got != want {
			t.Errorf("validGoName(%q) = %t, want %t", name, got, want)
		}
	}
}
