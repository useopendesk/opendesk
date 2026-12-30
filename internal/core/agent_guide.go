package core

import (
	"bytes"
	_ "embed"
	"net/http"
	"text/template"

	"github.com/useopendesk/opendesk/internal/core/oauthgrant"
)

//go:embed agent_guide.md
var agentGuideText string

var agentGuideTmpl = template.Must(template.New("auth.md").Parse(agentGuideText))

// agentGuide serves /auth.md: what an AI agent reads to set opendesk up for someone, with
// this instance's own addresses (contracts/agent.md "Sign-up from an agent").
func (s *svc) agentGuide(w http.ResponseWriter, _ *http.Request) {
	c := s.d.Cfg
	var b bytes.Buffer
	err := agentGuideTmpl.Execute(&b, map[string]any{"API": c.APIURL, "App": c.AppURL, "Site": c.SiteURL, "Cloud": c.BillingEnabled(),
		"Mail": c.EmailSignIn, "Signup": c.SignupEnabled, "Scopes": oauthgrant.Scopes, "AllScopes": agentScopes()})
	if err != nil {
		s.d.Log.Error("render agent guide", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(b.Bytes())
}
