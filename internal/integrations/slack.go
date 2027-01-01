package integrations

import (
	"encoding/json"
	"net/url"
	"strings"
)

// Slack's MCP server answers apps listed in the Slack Marketplace and apps made in the
// Slack workspace that signs in (docs.slack.dev/ai/slack-mcp-server), so a workspace
// connects with an app of its own (contracts/integrations.md "The workspace's own app").

// slackScopes let Ollie search and read public channels, find people and post. The
// connection is shared by the workspace, so private channels and direct messages of
// whoever signed in are never asked for.
var slackScopes = []string{"search:read.public", "search:read.users", "channels:read", "channels:history", "users:read", "chat:write"}

// slackAppURL opens Slack's app creation with a manifest
// (docs.slack.dev/app-manifests/configuring-apps-with-app-manifests).
func slackAppURL(redirectURI string, scopes []string) string {
	manifest, _ := json.Marshal(map[string]any{
		"display_information": map[string]any{
			"name":        "opendesk",
			"description": "Lets Ollie search public channels and post for your support team.",
		},
		"oauth_config": map[string]any{
			"redirect_urls": []string{redirectURI},
			"scopes":        map[string]any{"user": scopes},
		},
		"settings": map[string]any{"is_mcp_enabled": true, "token_rotation_enabled": false},
	})
	return "https://api.slack.com/apps?new_app=1&manifest_json=" + strings.ReplaceAll(url.QueryEscape(string(manifest)), "+", "%20")
}
