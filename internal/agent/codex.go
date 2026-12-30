package agent

import "net/http"

var codex = Provider{
	Name: "codex", Label: "Codex", KeyLabel: "OpenAI API key",
	args:   []string{"exec", "--ephemeral", "--json", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules", "--dangerously-bypass-approvals-and-sandbox"},
	login:  []string{"login", "status"},
	origin: "https://api.openai.com",
	routes: []string{"/v1/responses"},
	models: "/v1/models",
	accept: "text/event-stream",
	sign:   func(h http.Header, key string) { h.Set("Authorization", "Bearer "+key) },
	// Codex also reports recoverable problems as "error". Only turn.failed ends
	// a run.
	read: func(ev event, out *answer) error {
		if ev.Type == "item.completed" && ev.Item.Type == "agent_message" {
			out.text = ev.Item.Text
		}
		if ev.Type == "turn.completed" {
			out.tokens = ev.Usage.Input + ev.Usage.Output
		}
		return nil
	},
}
