package agent

import (
	"encoding/json"
	"net/http"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

var claude = Provider{
	Name: "claude", Label: "Claude Code", KeyLabel: "Anthropic API key",
	args:   []string{"--print", "--bare", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions"},
	login:  []string{"auth", "status", "--json"},
	origin: "https://api.anthropic.com",
	routes: []string{"/v1/messages", "/v1/messages/count_tokens"},
	models: "/v1/models?limit=1",
	beta:   "anthropic-beta",
	sign: func(h http.Header, key string) {
		h.Set("x-api-key", key)
		h.Set("anthropic-version", "2023-06-01")
	},
	read: func(ev event, out *answer) error {
		switch ev.Type {
		case "error":
			return core.ErrAgent
		case "result":
			if json.Unmarshal(ev.Result, &out.text) != nil {
				return core.ErrAgent
			}
			out.tokens = ev.Usage.Input + ev.Usage.Output
		}
		return nil
	},
}
