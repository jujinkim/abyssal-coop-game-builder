package agent

import (
	"context"
	"encoding/json"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// Process plugins run offline in a custom image and speak JSON Lines v1. See
// docs/extensions.md.
func pluginProcess(name string, req core.Request) (program string, input []byte, err error) {
	data, err := json.Marshal(map[string]any{"version": 1, "type": "run", "phase": req.Phase, "prompt": req.Prompt, "model": req.Settings.Model, "effort": req.Settings.Effort})
	return "/usr/local/bin/acogb-" + name, append(data, '\n'), err
}
func readPlugin(ctx context.Context, ev event, out *answer, hook core.AgentHook) error {
	if ev.Version != 1 {
		return core.ErrAgent
	}
	switch ev.Type {
	case "usage":
		out.tokens = ev.Tokens
	case "progress":
		if hook != nil {
			_, err := hook(ctx, core.Event{Kind: "progress"})
			return err
		}
	case "choice":
		if ev.Question == nil || !ev.Question.Valid() {
			return core.ErrAgent
		}
		out.question = ev.Question
	case "result":
		out.text = string(ev.Result)
	default:
		return core.ErrAgent
	}
	return nil
}
