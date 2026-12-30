package doczshape_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/doczshape"
	"github.com/donaldgifford/mcpkit/mcptest"
)

const (
	hostName    = "docz.example.test"
	resourceURL = "https://" + hostName + "/mcp"
	issuerURL   = "https://id.example.test"
	publicScope = "public:read"
)

var epoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// world is the same host started twice, once per handler, behind one
// issuer and one clock. Each host has its own store and budget over the
// same data, so a request to one cannot change the other's answer.
type world struct {
	clock  *mcptest.Clock
	issuer *mcptest.Issuer
	sides  map[doczshape.Mode]*side
	// audit holds what the mcpkit host recorded.
	audit *auditLog
	// tokens are the credentials a request can name.
	tokens map[string]string
}

// auditLog collects audit events.
type auditLog struct {
	mu     sync.Mutex
	events []mcpkit.AuditEvent
}

func (a *auditLog) Record(_ context.Context, event *mcpkit.AuditEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.events = append(a.events, *event)
}

func (a *auditLog) all() []mcpkit.AuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()

	return append([]mcpkit.AuditEvent(nil), a.events...)
}

// side is one host and the client that reaches it.
type side struct {
	client *http.Client
	store  *doczshape.Store
}

// The names of the world's tokens.
const (
	tokenAlice         = "alice"
	tokenBob           = "bob"
	tokenNoScope       = "no scope"
	tokenExpired       = "expired"
	tokenWrongAudience = "wrong audience"
	tokenID            = "id token"
	tokenGarbage       = "garbage"
)

// newWorld starts both hosts with a budget of perMinute requests.
func newWorld(t *testing.T, perMinute int) *world {
	t.Helper()

	clock := mcptest.NewClock(epoch)
	identityNetwork := mcptest.NewNetwork(t)
	issuer := mcptest.NewIssuer(t, identityNetwork, issuerURL, clock)

	w := &world{clock: clock, issuer: issuer, sides: make(map[doczshape.Mode]*side), audit: &auditLog{}}
	for _, mode := range []doczshape.Mode{doczshape.ModeLegacy, doczshape.ModeMCPKit} {
		w.sides[mode] = startHost(t, w, mode, doczshape.SyntheticStore(), doczshape.NewBudget(perMinute, clock.Now), identityNetwork)
	}

	holds := func(subject string, scopes ...string) *mcptest.TokenSpec {
		return &mcptest.TokenSpec{Subject: subject, ClientID: "agent-app", Audience: []string{resourceURL}, Scopes: scopes}
	}
	expired := holds(doczshape.Alice, publicScope)
	expired.TTL = -time.Hour
	elsewhere := holds(doczshape.Alice, publicScope)
	elsewhere.Audience = []string{"https://other.example.test/mcp"}
	w.tokens = map[string]string{
		tokenAlice:         issuer.AccessToken(t, holds(doczshape.Alice, publicScope)),
		tokenBob:           issuer.AccessToken(t, holds(doczshape.Bob, publicScope)),
		tokenNoScope:       issuer.AccessToken(t, holds(doczshape.Alice, "profile:read")),
		tokenExpired:       issuer.AccessToken(t, expired),
		tokenWrongAudience: issuer.AccessToken(t, elsewhere),
		tokenID:            issuer.IDToken(t, holds(doczshape.Alice, publicScope)),
		tokenGarbage:       "not-a-token",
	}

	return w
}

// startHost serves one host in mode on a network of its own and returns
// how to reach it. The host fetches signing keys over identityNetwork.
func startHost(
	t *testing.T, w *world, mode doczshape.Mode, store *doczshape.Store, budget *doczshape.Budget, identityNetwork *mcptest.Network,
) *side {
	t.Helper()

	host, err := doczshape.NewHost(&doczshape.Config{
		Mode:             mode,
		ResourceURL:      resourceURL,
		IssuerURL:        issuerURL,
		KeysURL:          w.issuer.JWKSURL(),
		HTTPClient:       identityNetwork.Client(),
		Now:              w.clock.Now,
		Store:            store,
		Budget:           budget,
		Version:          "v0.0.0",
		Audit:            w.audit,
		LoopbackListener: true,
	})
	if err != nil {
		t.Fatalf("NewHost(%s) error = %v", mode, err)
	}
	network := mcptest.NewNetwork(t)
	network.Serve(t, hostName, host)

	return &side{client: network.Client(), store: store}
}
