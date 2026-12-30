package mcptest

import "net/http"

// WithBearer returns a copy of client that sends token as a bearer
// credential on every request. The copy shares the original's connections,
// so two callers with different tokens can alternate on one connection.
func WithBearer(client *http.Client, token string) *http.Client {
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}

	withToken := *client
	withToken.Transport = bearerTransport{base: base, token: token}

	return &withToken
}

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

// RoundTrip sends a copy of r with the token set, as a RoundTripper must
// not change the request it is given.
func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)

	return b.base.RoundTrip(r)
}
