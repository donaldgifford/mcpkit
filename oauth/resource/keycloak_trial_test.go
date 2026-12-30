//go:build keycloak

package resource_test

// This file is the live half of the Keycloak trial. It runs only with the
// "keycloak" build tag, against the disposable realm that
// scripts/keycloak-trial.sh creates on loopback. Nothing here runs in the
// ordinary test suite. What it records is in INV-0004.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

const (
	trialRealm    = "mcpkit-lab"
	trialRedirect = "http://127.0.0.1:8976/callback"
)

// trial is the disposable realm and how to reach it.
type trial struct {
	issuer        string
	pool          *x509.CertPool
	serviceSecret string
	userPassword  string
}

func newTrial(t *testing.T) *trial {
	t.Helper()

	base, dir := os.Getenv("MCPKIT_KEYCLOAK_URL"), os.Getenv("MCPKIT_KEYCLOAK_DIR")
	if base == "" || dir == "" {
		t.Skip("MCPKIT_KEYCLOAK_URL and MCPKIT_KEYCLOAK_DIR are not set; run scripts/keycloak-trial.sh")
	}
	read := func(name string) string {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("reading the trial's %s: %v", name, err)
		}

		return strings.TrimSpace(string(content))
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(read("tls/cert.pem"))) {
		t.Fatal("the trial's certificate is not PEM")
	}

	return &trial{
		issuer:        base + "/realms/" + trialRealm,
		pool:          pool,
		serviceSecret: read("svc.secret"),
		userPassword:  read("user.pass"),
	}
}

// client returns an HTTP client that trusts only the trial's certificate,
// keeps cookies and does not follow redirects.
func (tr *trial) client(t *testing.T) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New() error = %v", err)
	}

	return &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: tr.pool, MinVersion: tls.VersionTLS12}},
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// present sends token to resourceURL protected by mcpkit, trusting the
// realm under the Keycloak profile, and returns the status and who ran.
func (tr *trial) present(t *testing.T, resourceURL, scope, token string) (int, *identity.Principal) {
	t.Helper()

	protection, err := resource.New(&resource.Config{
		Resource:       resourceURL,
		RequiredScopes: []string{scope},
		Issuers: []resource.Issuer{{
			URL:            tr.issuer,
			Algorithms:     []string{"RS256"},
			Profile:        resource.ProfileKeycloak,
			ServiceClients: []string{"docs-reader"},
		}},
		HTTPClient: tr.client(t),
	})
	if err != nil {
		t.Fatalf("resource.New() error = %v", err)
	}
	var ran *identity.Principal
	handler := protection.Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := identity.FromContext(r.Context()); ok {
			ran = &p
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec.Code, ran
}

// postForm sends a form and decodes the JSON answer.
func postForm(
	t *testing.T, client *http.Client, endpoint string, form url.Values, basicUser, basicPassword string,
) (int, map[string]any) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basicUser != "" {
		req.SetBasicAuth(basicUser, basicPassword)
	}
	status, body := do(t, client, req)
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("POST %s answered %d with a body that is not JSON: %v", endpoint, status, err)
	}

	return status, decoded
}

func do(t *testing.T, client *http.Client, req *http.Request) (int, []byte) {
	t.Helper()

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s error = %v", req.Method, req.URL.Redacted(), err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		t.Fatalf("reading the response: %v", err)
	}

	return resp.StatusCode, body
}

// serviceToken asks for a token with the client credentials grant.
func (tr *trial) serviceToken(t *testing.T, scope, resourceIndicator string) string {
	t.Helper()

	form := url.Values{"grant_type": {"client_credentials"}}
	if scope != "" {
		form.Set("scope", scope)
	}
	if resourceIndicator != "" {
		form.Set("resource", resourceIndicator)
	}
	status, answer := postForm(t, tr.client(t), tr.issuer+"/protocol/openid-connect/token", form, "docs-reader", tr.serviceSecret)
	token, _ := answer["access_token"].(string)
	if status != http.StatusOK || token == "" {
		t.Fatalf("client credentials status = %d, error %v", status, answer["error"])
	}

	return token
}

// claimsOf decodes a token's claims without verifying it, to record what
// the issuer put there.
func claimsOf(t *testing.T, token string) map[string]any {
	t.Helper()

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want 3", len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decoding the claims: %v", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("claims are not JSON: %v", err)
	}

	return claims
}

// audiences returns the "aud" claim as a list.
func audiences(claims map[string]any) []string {
	switch aud := claims["aud"].(type) {
	case string:
		return []string{aud}
	case []any:
		list := make([]string, 0, len(aud))
		for _, entry := range aud {
			if s, ok := entry.(string); ok {
				list = append(list, s)
			}
		}

		return list
	default:
		return nil
	}
}

func TestKeycloakTrialServiceCredentials(t *testing.T) {
	tr := newTrial(t)

	t.Run("a scoped token is a service principal for its resource only", func(t *testing.T) {
		token := tr.serviceToken(t, "docs:read", "")

		status, ran := tr.present(t, docsURL, "docs:read", token)
		if status != http.StatusNoContent || ran == nil {
			t.Fatalf("docs status = %d, want 204", status)
		}
		if ran.Kind != identity.KindService || ran.ClientID != "docs-reader" || ran.Issuer != tr.issuer ||
			!slices.Equal(ran.Scopes, []string{"docs:read"}) {
			t.Errorf("principal = %+v, want the docs-reader service with docs:read", ran)
		}
		if ran.Subject == "docs-reader" || ran.Subject == "" {
			t.Errorf("subject = %q, want Keycloak's service account ID, which is not the client ID", ran.Subject)
		}
		if status, _ := tr.present(t, guardianURL, "compliance:read", token); status != http.StatusUnauthorized {
			t.Errorf("guardian status for a docs token = %d, want 401", status)
		}
	})

	t.Run("the resource parameter does not set the audience", func(t *testing.T) {
		alone := claimsOf(t, tr.serviceToken(t, "", docsURL))
		if got := audiences(alone); len(got) != 0 {
			t.Errorf("aud with resource=%s and no scope = %v; Keycloak 26.7 ignored the parameter", docsURL, got)
		}
		crossed := claimsOf(t, tr.serviceToken(t, "docs:read", guardianURL))
		if got := audiences(crossed); !slices.Equal(got, []string{docsURL}) {
			t.Errorf("aud with scope docs:read and resource=%s = %v; Keycloak 26.7 took it from the scope", guardianURL, got)
		}
		if status, _ := tr.present(t, docsURL, "docs:read", tr.serviceToken(t, "", docsURL)); status != http.StatusUnauthorized {
			t.Errorf("status for a token with no audience = %d, want 401", status)
		}
	})

	t.Run("asking for both scopes yields one token for both resources", func(t *testing.T) {
		token := tr.serviceToken(t, "docs:read compliance:read", "")

		if got := audiences(claimsOf(t, token)); !slices.Contains(got, docsURL) || !slices.Contains(got, guardianURL) {
			t.Errorf("aud = %v; Keycloak 26.7 named both resources", got)
		}
		for resourceURL, scope := range map[string]string{docsURL: "docs:read", guardianURL: "compliance:read"} {
			if status, _ := tr.present(t, resourceURL, scope, token); status != http.StatusNoContent {
				t.Errorf("%s status = %d, want 204: the token names it", resourceURL, status)
			}
		}
	})
}

var loginForm = regexp.MustCompile(`<form[^>]*action="([^"]+)"`)

// signIn runs the authorization code flow with S256 PKCE as the trial's
// user and returns the token endpoint's answer.
func (tr *trial) signIn(t *testing.T, scope, resourceIndicator string) map[string]any {
	t.Helper()

	client := tr.client(t)
	// RFC 7636 wants a verifier of 43 to 128 characters.
	verifier := rand.Text() + rand.Text()
	digest := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id": {"agent-app"}, "response_type": {"code"}, "redirect_uri": {trialRedirect}, "scope": {scope}, "state": {"s1"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "code_challenge_method": {"S256"},
	}
	if resourceIndicator != "" {
		query.Set("resource", resourceIndicator)
	}

	page := get(t, client, tr.issuer+"/protocol/openid-connect/auth?"+query.Encode())
	action := loginForm.FindSubmatch(page.body)
	if page.status != http.StatusOK || action == nil {
		t.Fatalf("authorization endpoint status = %d with no login form", page.status)
	}
	login, err := http.NewRequestWithContext(t.Context(), http.MethodPost, html.UnescapeString(string(action[1])),
		strings.NewReader(url.Values{"username": {"alice"}, "password": {tr.userPassword}}.Encode()))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(login)
	if err != nil {
		t.Fatalf("login error = %v", err)
	}
	defer resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || back.Query().Get("code") == "" {
		t.Fatalf("login status = %d with no authorization code", resp.StatusCode)
	}
	if got := back.Query().Get("iss"); got != tr.issuer {
		t.Errorf("iss in the authorization response = %q, want %q (RFC 9207)", got, tr.issuer)
	}

	form := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {"agent-app"}, "code": {back.Query().Get("code")},
		"redirect_uri": {trialRedirect}, "code_verifier": {verifier},
	}
	if resourceIndicator != "" {
		form.Set("resource", resourceIndicator)
	}
	status, answer := postForm(t, client, tr.issuer+"/protocol/openid-connect/token", form, "", "")
	if status != http.StatusOK {
		t.Fatalf("token endpoint status = %d, error %v", status, answer["error"])
	}
	if replay, _ := postForm(t, client, tr.issuer+"/protocol/openid-connect/token", form, "", ""); replay != http.StatusBadRequest {
		t.Errorf("redeeming the code a second time: status = %d, want 400", replay)
	}

	return answer
}

type page struct {
	status   int
	location string
	body     []byte
}

func get(t *testing.T, client *http.Client, target string) page {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET error = %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		t.Fatalf("reading the response: %v", err)
	}

	return page{status: resp.StatusCode, location: resp.Header.Get("Location"), body: body}
}

func TestKeycloakTrialInteractive(t *testing.T) {
	tr := newTrial(t)

	t.Run("a signed-in user is a user principal for the scoped resource only", func(t *testing.T) {
		answer := tr.signIn(t, "openid docs:read", "")
		access, _ := answer["access_token"].(string)
		idToken, _ := answer["id_token"].(string)

		status, ran := tr.present(t, docsURL, "docs:read", access)
		if status != http.StatusNoContent || ran == nil {
			t.Fatalf("docs status = %d, want 204", status)
		}
		if ran.Kind != identity.KindUser || ran.ClientID != "agent-app" || ran.Subject == "" || !ran.HasScope("docs:read") {
			t.Errorf("principal = %+v, want a user through agent-app with docs:read", ran)
		}
		if status, _ := tr.present(t, guardianURL, "compliance:read", access); status != http.StatusUnauthorized {
			t.Errorf("guardian status for a docs token = %d, want 401", status)
		}
		if status, _ := tr.present(t, docsURL, "docs:read", idToken); status != http.StatusUnauthorized {
			t.Errorf("status for the ID token = %d, want 401", status)
		}
		if _, refreshable := answer["refresh_token"]; !refreshable {
			t.Error("no refresh token; Keycloak 26.7 issued one to the public client by default")
		}
	})

	t.Run("the resource parameter does not set the audience", func(t *testing.T) {
		crossed := tr.signIn(t, "docs:read", guardianURL)
		token, _ := crossed["access_token"].(string)
		if got := audiences(claimsOf(t, token)); !slices.Equal(got, []string{docsURL}) {
			t.Errorf("aud with scope docs:read and resource=%s = %v; Keycloak 26.7 took it from the scope", guardianURL, got)
		}

		alone := tr.signIn(t, "openid", docsURL)
		token, _ = alone["access_token"].(string)
		if got := audiences(claimsOf(t, token)); slices.Contains(got, docsURL) {
			t.Errorf("aud with resource=%s and no resource scope = %v; Keycloak 26.7 ignored the parameter", docsURL, got)
		}
		if status, _ := tr.present(t, docsURL, "docs:read", token); status != http.StatusUnauthorized {
			t.Errorf("status for a token without the audience = %d, want 401", status)
		}
	})

	t.Run("a request without PKCE is refused", func(t *testing.T) {
		query := url.Values{
			"client_id": {"agent-app"}, "response_type": {"code"}, "redirect_uri": {trialRedirect}, "scope": {"docs:read"},
		}
		got := get(t, tr.client(t), tr.issuer+"/protocol/openid-connect/auth?"+query.Encode())
		if got.status != http.StatusFound || !strings.Contains(got.location, "error=invalid_request") {
			t.Errorf("status = %d redirecting to %q, want an invalid_request error", got.status, got.location)
		}
	})
}

func TestKeycloakTrialClientRegistration(t *testing.T) {
	tr := newTrial(t)
	client := tr.client(t)

	var metadata map[string]any
	discovered := get(t, client, strings.Replace(tr.issuer, "/realms/", "/.well-known/oauth-authorization-server/realms/", 1))
	if err := json.Unmarshal(discovered.body, &metadata); err != nil || discovered.status != http.StatusOK {
		t.Fatalf("RFC 8414 metadata status = %d: %v", discovered.status, err)
	}
	if metadata["issuer"] != tr.issuer {
		t.Errorf("metadata issuer = %v, want %s", metadata["issuer"], tr.issuer)
	}
	if methods, _ := metadata["code_challenge_methods_supported"].([]any); !slices.Contains(methods, any("S256")) {
		t.Errorf("code challenge methods = %v, want S256 among them", methods)
	}
	if metadata["authorization_response_iss_parameter_supported"] != true {
		t.Error("the issuer does not advertise the RFC 9207 iss parameter")
	}
	if _, advertised := metadata["client_id_metadata_document_supported"]; advertised {
		t.Error("client ID metadata documents are advertised; Keycloak 26.7 did not advertise them")
	}

	endpoint, _ := metadata["registration_endpoint"].(string)
	if endpoint == "" {
		t.Fatal("no registration endpoint is advertised")
	}
	body := `{"client_name":"trial agent","redirect_uris":["` + trialRedirect + `"],"token_endpoint_auth_method":"none"}`
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if status, _ := do(t, client, req); status != http.StatusForbidden {
		t.Errorf("anonymous registration status = %d; Keycloak 26.7 refused it with 403 by default", status)
	}

	documentClient := url.Values{
		"client_id": {"https://agent.example.test/client.json"}, "response_type": {"code"}, "redirect_uri": {trialRedirect},
		"scope": {"docs:read"}, "code_challenge": {"abc"}, "code_challenge_method": {"S256"},
	}
	if got := get(t, client, tr.issuer+"/protocol/openid-connect/auth?"+documentClient.Encode()); got.status != http.StatusBadRequest {
		t.Errorf("authorization with a URL as client_id: status = %d; Keycloak 26.7 answered 400", got.status)
	}
}
