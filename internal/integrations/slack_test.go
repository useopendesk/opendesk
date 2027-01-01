package integrations

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// fakeSlack is Slack's MCP server and its sign-in, which takes one app's client.
type fakeSlack struct {
	origin, clientID, secret string
	token                    url.Values
}

func useFakeSlack(t *testing.T) *fakeSlack {
	f := &fakeSlack{clientID: "1.2", secret: "shh-1"}
	mux := http.NewServeMux()
	mux.Handle("/mcp", &fakeMCP{bearer: "xoxp-1"})
	mux.HandleFunc("/.well-known/oauth-protected-resource", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"resource": f.origin, "authorization_servers": []string{f.origin},
			"scopes_supported": []string{"search:read.public", "search:read.im", "chat:write", "groups:history"}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": f.origin, "authorization_endpoint": f.origin + "/authorize", "token_endpoint": f.origin + "/token",
			"token_endpoint_auth_methods_supported": []string{"client_secret_post"}, "code_challenge_methods_supported": []string{"S256"}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.token = r.PostForm
		if r.PostForm.Get("client_id") != f.clientID || r.PostForm.Get("client_secret") != f.secret {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "bad_client_secret"}) // Slack answers 200
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "access_token": "xoxp-1"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.origin = srv.URL
	i := slices.IndexFunc(Catalog, func(p Provider) bool { return p.Key == "slack" })
	prev := Catalog[i].URL
	Catalog[i].URL = srv.URL + "/mcp"
	t.Cleanup(func() { Catalog[i].URL = prev })
	return f
}

type signInStart struct {
	Integration  Integration `json:"integration"`
	AuthorizeURL string      `json:"authorize_url"`
}

func TestSlackSignsInWithTheWorkspacesOwnApp(t *testing.T) {
	e, ws := apiEnv(t)
	f := useFakeSlack(t)
	t.Setenv("MCP_SLACK_CLIENT_ID", "")
	admin := ws.Admin.As(ws)
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// finish sends the browser back from Slack and answers where settings opens.
	finish := func(start signInStart, h http.Header) string {
		t.Helper()
		au, _ := url.Parse(start.AuthorizeURL)
		req, _ := http.NewRequest("GET", e.Srv.URL+"/v1/integrations/oauth/callback?code=c&state="+url.QueryEscape(au.Query().Get("state")), nil)
		for _, ck := range (&http.Response{Header: h}).Cookies() {
			req.AddCookie(ck)
		}
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.Header.Get("Location")
	}

	// Without an app there is nothing to sign in with, and half of one is refused.
	no := e.Do("POST", "/v1/integrations", admin, map[string]any{"provider": "slack"}).Want(t, 422)
	if no.Map(t)["code"] != "own_app_required" {
		t.Fatalf("no app = %s", no.Body)
	}
	e.Do("POST", "/v1/integrations", admin, map[string]any{"provider": "slack", "client_id": "1.2"}).Want(t, 422)
	e.Do("POST", "/v1/integrations", admin, map[string]any{"provider": "notion", "client_id": "1.2", "client_secret": "x"}).Want(t, 422)

	// A wrong secret is told apart from any other refusal, and is never answered back.
	var start signInStart
	r := e.Do("POST", "/v1/integrations", admin, map[string]any{"provider": "slack", "client_id": "1.2", "client_secret": "typo-9"}).Want(t, 201)
	r.JSON(t, &start)
	if strings.Contains(string(r.Body), "typo-9") {
		t.Fatalf("the secret came back: %s", r.Body)
	}
	au, _ := url.Parse(start.AuthorizeURL)
	if q := au.Query(); q.Get("client_id") != "1.2" || q.Get("scope") != strings.Join(slackScopes, " ") {
		t.Fatalf("authorize = %s", au)
	}
	if loc := finish(start, r.Header); !strings.Contains(loc, "error=client_refused") {
		t.Fatalf("wrong secret = %s", loc)
	}

	// Signing in again with the right one connects, and from then on that app is kept.
	path := "/v1/integrations/" + start.Integration.ID.String() + "/authorize"
	r = e.Do("POST", path, admin, map[string]any{"client_id": " 1.2 ", "client_secret": "shh-1"}).Want(t, 200)
	r.JSON(t, &start)
	if loc := finish(start, r.Header); !strings.Contains(loc, "connected=") {
		t.Fatalf("right secret = %s", loc)
	}
	for _, instance := range []string{"", "9.9"} {
		t.Setenv("MCP_SLACK_CLIENT_ID", instance)
		f.token = nil
		r = e.Do("POST", path, admin, map[string]any{}).Want(t, 200)
		r.JSON(t, &start)
		if loc := finish(start, r.Header); !strings.Contains(loc, "connected=") || f.token.Get("client_id") != "1.2" {
			t.Fatalf("again, instance app %q = %s %v", instance, loc, f.token)
		}
	}

	var stored []byte
	if err := e.D.DB.Pool.QueryRow(e.Ctx, `SELECT oauth_enc FROM integrations WHERE id = $1`, start.Integration.ID).Scan(&stored); err != nil ||
		len(stored) == 0 || strings.Contains(string(stored), "shh-1") {
		t.Fatalf("stored client is not sealed: %v", err)
	}
}

// TestSlackOffersTheAppToCreate: Slack opens with the app filled in, unless the operator
// registered one for everybody.
func TestSlackOffersTheAppToCreate(t *testing.T) {
	slack := func() Provider {
		all := testService(t).catalog()
		return all[slices.IndexFunc(all, func(p Provider) bool { return p.Key == "slack" })]
	}
	t.Setenv("MCP_SLACK_CLIENT_ID", "")
	p := slack()
	if p.OwnApp == nil {
		t.Fatal("no app to create")
	}
	u, err := url.Parse(p.OwnApp.CreateURL)
	if err != nil || u.Host != "api.slack.com" || u.Query().Get("new_app") != "1" {
		t.Fatalf("create url = %s %v", p.OwnApp.CreateURL, err)
	}
	var m struct {
		OAuth struct {
			RedirectURLs []string `json:"redirect_urls"`
			Scopes       struct {
				User []string `json:"user"`
			} `json:"scopes"`
		} `json:"oauth_config"`
		Settings struct {
			MCP bool `json:"is_mcp_enabled"`
		} `json:"settings"`
	}
	if err := json.Unmarshal([]byte(u.Query().Get("manifest_json")), &m); err != nil {
		t.Fatal(err)
	}
	if !m.Settings.MCP || !slices.Equal(m.OAuth.RedirectURLs, []string{"http://api.test/v1/integrations/oauth/callback"}) || !slices.Equal(m.OAuth.Scopes.User, slackScopes) {
		t.Fatalf("manifest = %+v", m)
	}
	t.Setenv("MCP_SLACK_CLIENT_ID", "9.9")
	if p := slack(); p.OwnApp != nil {
		t.Fatalf("own app offered beside the instance's: %+v", p.OwnApp)
	}
}
