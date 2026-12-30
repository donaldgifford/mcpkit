package gen

import (
	"strings"
	"unicode"
)

// initialisms are written in capitals in a Go name. The list is the one
// Go's own linters use, shortened to what an API names.
var initialisms = map[string]struct{}{
	"API": {}, "CPU": {}, "DNS": {}, "HTML": {}, "HTTP": {}, "HTTPS": {}, "ID": {}, "IP": {},
	"JSON": {}, "SHA": {}, "SQL": {}, "SSH": {}, "TLS": {}, "TTL": {}, "UI": {}, "URI": {},
	"URL": {}, "UUID": {}, "XML": {},
}

// goName turns a contract name such as repository_id, pr-url or getSummary
// into an exported Go identifier: RepositoryID, PrURL, GetSummary. It
// returns an empty string when nothing usable is left, and a name that
// starts with a digit as it is, which the caller rejects.
func goName(s string) string {
	var b strings.Builder
	for _, word := range words(s) {
		if _, known := initialisms[strings.ToUpper(word)]; known {
			b.WriteString(strings.ToUpper(word))

			continue
		}
		b.WriteString(strings.ToUpper(word[:1]))
		b.WriteString(word[1:])
	}

	return b.String()
}

// words splits a name at every character that is not an ASCII letter or
// digit and at every step from a lower-case letter to an upper-case one.
func words(s string) []string {
	var (
		out     []string
		current strings.Builder
		prev    rune
	)
	flush := func() {
		if current.Len() > 0 {
			out = append(out, current.String())
			current.Reset()
		}
	}
	for _, r := range s {
		switch {
		case r > unicode.MaxASCII || (!unicode.IsLetter(r) && !unicode.IsDigit(r)):
			flush()
		case unicode.IsUpper(r) && unicode.IsLower(prev):
			flush()
			current.WriteRune(r)
		default:
			current.WriteRune(r)
		}
		prev = r
	}
	flush()

	return out
}

// validGoName reports whether name can be an exported identifier.
func validGoName(name string) bool {
	return name != "" && unicode.IsUpper(rune(name[0]))
}
