package doczshape

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
)

// Mode is which handler serves /mcp. It is chosen at startup.
type Mode string

// The modes.
const (
	// ModeOff leaves /mcp and the metadata unrouted.
	ModeOff Mode = "off"
	// ModeLegacy serves the SDK-direct reconstruction of Docz.
	ModeLegacy Mode = "legacy"
	// ModeMCPKit serves mcpkit behind the host's own token verifier.
	ModeMCPKit Mode = "mcpkit"
)

// RESTReposPath is a route of the host's REST API. It is the same in every
// mode and spends the same per-caller budget as /mcp.
const RESTReposPath = "/api/v1/repos"

// Config is what the host is started with.
type Config struct {
	// Mode chooses the /mcp handler.
	Mode Mode
	// ResourceURL is the MCP endpoint's URL, which is also the audience
	// tokens must name. Its path is where the endpoint is routed.
	ResourceURL string
	// IssuerURL is the one issuer whose tokens are accepted.
	IssuerURL string
	// KeysURL is where the issuer publishes its signing keys.
	KeysURL string
	// HTTPClient fetches the signing keys.
	HTTPClient *http.Client
	// Now is the clock for token checks and audit events. Nil means
	// time.Now.
	Now func() time.Time
	// Store is the host's data.
	Store *Store
	// Budget is the per-caller request budget.
	Budget *Budget
	// Version is reported to clients as the server version.
	Version string
	// Audit receives one event per call. Only ModeMCPKit produces events.
	Audit mcpkit.AuditSink
	// LoopbackListener says the host listens on a loopback address under
	// another name, as a test does. The SDK-direct handler then turns off
	// the SDK's DNS rebinding check, which would refuse every such
	// request. Docz itself leaves the check on; it is not compared.
	LoopbackListener bool
}

// NewHost returns the host's routes for cfg.Mode.
func NewHost(cfg *Config) (http.Handler, error) {
	if cfg == nil || cfg.Store == nil || cfg.Budget == nil || cfg.HTTPClient == nil {
		return nil, errors.New("host: a store, a budget and an HTTP client are required")
	}
	target, err := url.Parse(cfg.ResourceURL)
	if err != nil || target.Scheme != "https" || target.Host == "" || target.Path == "" {
		return nil, fmt.Errorf("host: resource URL %q must be an https URL with a path", cfg.ResourceURL)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	verifier := &tokenVerifier{
		issuer:   cfg.IssuerURL,
		audience: cfg.ResourceURL,
		keysURL:  cfg.KeysURL,
		client:   cfg.HTTPClient,
		now:      now,
	}
	origin := target.Scheme + "://" + target.Host

	mux := http.NewServeMux()
	// The REST route keeps the host's own gate and budget in every mode.
	mux.Handle(RESTReposPath, legacyGate(verifier, origin+legacyMetadataPath, legacyLimit(cfg.Budget, restRepos(cfg.Store))))

	switch cfg.Mode {
	case ModeOff:
	case ModeLegacy:
		server := legacyServer(cfg.Store, cfg.Version)
		handler := sdk.NewStreamableHTTPHandler(
			func(*http.Request) *sdk.Server { return server },
			&sdk.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: cfg.LoopbackListener},
		)
		mux.Handle(target.Path, legacyGate(verifier, origin+legacyMetadataPath, legacyLimit(cfg.Budget, handler)))
		mux.Handle(legacyMetadataPath, legacyMetadata(cfg.ResourceURL, cfg.IssuerURL))
	case ModeMCPKit:
		endpoints, err := kitEndpoints(cfg, verifier, target.Host)
		if err != nil {
			return nil, fmt.Errorf("host: %w", err)
		}
		mux.Handle(target.Path, endpoints.MCP)
		for path, handler := range endpoints.Metadata {
			mux.Handle(path, handler)
		}
	default:
		return nil, fmt.Errorf("host: mode %q is not one of off, legacy or mcpkit", cfg.Mode)
	}

	return mux, nil
}

// restRepos is the REST listing of the caller's repositories.
func restRepos(store *Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, err := store.listRepos(callerOf(r.Context()))
		if err != nil {
			legacyError(w, http.StatusInternalServerError, "", errInternal.Error())

			return
		}
		w.Header().Set("Content-Type", "application/json")
		// A failed write means the client went away; there is no one to tell.
		_ = json.NewEncoder(w).Encode(out.Repos) //nolint:errcheck // see above
	})
}
