package mcpkit

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// DefaultMaxBodyBytes is the request body limit when
// [HTTPConfig.MaxBodyBytes] is zero.
const DefaultMaxBodyBytes = 1 << 20

// Protector verifies the credential on a request. It is implemented by
// resource.Protection; the interface keeps this package free of any OAuth
// or JOSE dependency.
type Protector interface {
	// Protect returns next guarded by credential verification. It must
	// answer an unverified request itself, without calling next, and must
	// bind the verified principal to the context of a request it passes on.
	Protect(next http.Handler) http.Handler
	// Metadata returns the public discovery handlers, keyed by URL path.
	Metadata() map[string]http.Handler
}

// HTTPConfig configures the endpoints for one MCP resource.
type HTTPConfig struct {
	// Protector verifies each request. It is required: there is no
	// anonymous mode.
	Protector Protector
	// AllowedHosts are the Host header values the endpoint answers to,
	// such as "docs.example.test". At least one is required. A request for
	// any other host is refused, which protects against DNS rebinding and
	// stops two resources on one listener from answering for each other.
	AllowedHosts []string
	// AllowedOrigins are the browser origins allowed to call the endpoint,
	// such as "https://app.example.test". A request with an Origin header
	// that is not listed is refused. When the list is empty, every request
	// carrying an Origin header is refused. Requests without one, which is
	// every non-browser client, are unaffected.
	AllowedOrigins []string
	// MaxBodyBytes limits the request body. Zero means
	// [DefaultMaxBodyBytes].
	MaxBodyBytes int64
	// PreAuthLimiter, when set, is asked before the credential is
	// verified. Keep it coarse, for example per client address: its job is
	// to bound the cost of verifying credentials from one source.
	PreAuthLimiter Limiter
	// PrincipalLimiter, when set, is asked after the credential is
	// verified, so the request's context carries the principal. Pass the
	// budget the host's other APIs charge and a caller cannot get extra
	// allowance by switching protocol.
	PrincipalLimiter Limiter
}

// Endpoints are the handlers to mount on the host router.
type Endpoints struct {
	// MCP is the protected MCP handler. Mount it at the path of the
	// resource URL, for every method.
	MCP http.Handler
	// Metadata are the public discovery handlers, keyed by URL path. Mount
	// each without authentication. They answer only for the allowed hosts.
	Metadata map[string]http.Handler
}

// NewHTTP freezes the registry and returns the endpoints that serve it
// over stateless Streamable HTTP.
//
// Each request passes the host check, the origin check, the limiters and
// the protector before the MCP payload is read. A limiter that turns a
// request away answers 429. Authenticated GET and DELETE requests
// are answered with 405, because a stateless server has no session to
// resume or end.
func NewHTTP(r *Registry, cfg *HTTPConfig) (*Endpoints, error) {
	if r == nil || cfg == nil {
		return nil, errors.New("http: a registry and a config are required")
	}
	if cfg.Protector == nil {
		return nil, errors.New("http: a protector is required")
	}
	hosts, err := normalizeHosts(cfg.AllowedHosts)
	if err != nil {
		return nil, err
	}
	if slices.Contains(cfg.AllowedOrigins, "") {
		return nil, errors.New("http: an allowed origin must not be empty")
	}
	if cfg.MaxBodyBytes < 0 {
		return nil, errors.New("http: the body limit must not be negative")
	}
	maxBody := cfg.MaxBodyBytes
	if maxBody == 0 {
		maxBody = DefaultMaxBodyBytes
	}

	r.freeze()

	mcpHandler := sdk.NewStreamableHTTPHandler(
		// The protector has run by now, so the request carries the
		// principal whose catalog it is served from.
		func(req *http.Request) *sdk.Server { return r.serverFor(req.Context()) },
		&sdk.StreamableHTTPOptions{
			Stateless: true,
			// The host check below is stricter than the SDK's loopback
			// check, and the SDK's check would refuse a canonical Host
			// header arriving over a loopback connection, as happens behind
			// a sidecar proxy and in tests.
			DisableLocalhostProtection:   true,
			MaxRequestBodyBytes:          maxBody,
			PropagateRequestCancellation: true,
		},
	)

	guarded := cfg.Protector.Protect(limit(cfg.PrincipalLimiter, mcpHandler))
	guarded = limit(cfg.PreAuthLimiter, guarded)
	guarded = checkOrigin(slices.Clone(cfg.AllowedOrigins), guarded)
	guarded = checkHost(hosts, guarded)
	guarded = r.observeHTTP(guarded)

	// Metadata is public, but it still describes one resource. The host
	// check stops it from being served under another resource's name when
	// several share a listener.
	metadata := make(map[string]http.Handler)
	for path, handler := range cfg.Protector.Metadata() {
		metadata[path] = checkHost(hosts, handler)
	}

	return &Endpoints{MCP: guarded, Metadata: metadata}, nil
}

func normalizeHosts(hosts []string) ([]string, error) {
	if len(hosts) == 0 {
		return nil, errors.New("http: at least one allowed host is required")
	}
	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		if host == "" || strings.ContainsAny(host, "/ ") {
			return nil, fmt.Errorf("http: allowed host %q must be a host name with an optional port", host)
		}
		out = append(out, strings.ToLower(host))
	}

	return out, nil
}

// checkHost refuses a request whose Host header is not an allowed host.
func checkHost(allowed []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slices.Contains(allowed, strings.ToLower(r.Host)) {
			http.Error(w, http.StatusText(http.StatusMisdirectedRequest), http.StatusMisdirectedRequest)

			return
		}
		next.ServeHTTP(w, r)
	})
}

// checkOrigin refuses a browser request from an origin that is not allowed.
func checkOrigin(allowed []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && !slices.Contains(allowed, origin) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)

			return
		}
		next.ServeHTTP(w, r)
	})
}
