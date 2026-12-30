package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type Adapter struct {
	Provider string
	Sandbox  core.IsolationProvider
	HasKey   bool
}

func (a Adapter) Name() string { return a.Provider }
func (a Adapter) Detect(ctx context.Context) core.Availability {
	status := core.Availability{Authenticated: a.HasKey}
	if a.Provider != "codex" && a.Provider != "claude" {
		status.Installed = a.Sandbox.Check(ctx) == nil
		return status
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, a.Provider, "--version")
	if version, err := cmd.Output(); err == nil {
		status.Installed = true
		status.Version = core.Clean(strings.TrimSpace(string(version)), 80)
	}
	return status
}
func (a Adapter) process(req core.Request) (core.Process, error) {
	p := core.Process{Dir: req.Workspace, Program: a.Provider, ReadOnly: req.Phase != "develop" && req.Phase != "repair", Input: []byte(req.Prompt)}
	cfg := req.Settings
	if !cfg.Valid() || !core.ValidID.MatchString(a.Provider) {
		return p, core.ErrInvalid
	}
	switch a.Provider {
	case "codex":
		p.Provider = a.Provider
		p.Args = []string{"exec", "--ephemeral", "--json", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules", "--dangerously-bypass-approvals-and-sandbox"}
		if cfg.Model != "" {
			p.Args = append(p.Args, "--model", cfg.Model)
		}
		if cfg.Effort != "" {
			p.Args = append(p.Args, "--effort", cfg.Effort)
		}
	case "claude":
		p.Provider = a.Provider
		p.Args = []string{"--print", "--bare", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions"}
		if cfg.Model != "" {
			p.Args = append(p.Args, "--model", cfg.Model)
		}
		if cfg.Effort != "" {
			p.Args = append(p.Args, "--effort", cfg.Effort)
		}
	default:
		p.Program = "/usr/local/bin/acogb-" + a.Provider
		data, err := json.Marshal(map[string]any{"version": 1, "type": "run", "phase": req.Phase, "prompt": req.Prompt, "model": cfg.Model, "effort": cfg.Effort})
		if err != nil {
			return p, err
		}
		p.Input = append(data, '\n')
	}
	return p, nil
}

type event struct {
	Type    string `json:"type"`
	Version int    `json:"version"`
	Item    struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
	Result json.RawMessage `json:"result"`
	Usage  struct {
		Input  int `json:"input_tokens"`
		Output int `json:"output_tokens"`
	} `json:"usage"`
	Error    bool           `json:"is_error"`
	Tokens   int            `json:"tokens"`
	Question *core.Question `json:"question"`
}

func (a Adapter) parse(ctx context.Context, b []byte, hook core.AgentHook) (core.Result, error) {
	scanner := bufio.NewScanner(bytes.NewReader(b))
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	var text string
	var tokens int
	for scanner.Scan() {
		var ev event
		if json.Unmarshal(scanner.Bytes(), &ev) != nil {
			continue
		}
		if ev.Error || (ev.Type == "error" && a.Provider != "codex") || ev.Type == "turn.failed" {
			return core.Result{}, core.ErrAgent
		}
		switch a.Provider {
		case "codex":
			if ev.Type == "item.completed" && ev.Item.Type == "agent_message" {
				text = ev.Item.Text
			}
			if ev.Type == "turn.completed" {
				tokens = ev.Usage.Input + ev.Usage.Output
			}
		case "claude":
			if ev.Type == "result" {
				if json.Unmarshal(ev.Result, &text) != nil {
					return core.Result{}, core.ErrAgent
				}
				tokens = ev.Usage.Input + ev.Usage.Output
			}
		default:
			if ev.Version != 1 {
				return core.Result{}, core.ErrAgent
			}
			switch ev.Type {
			case "usage":
				tokens = ev.Tokens
			case "progress":
				if hook != nil {
					if _, err := hook(ctx, core.Event{Kind: "progress"}); err != nil {
						return core.Result{}, err
					}
				}
			case "choice":
				if ev.Question == nil || !ev.Question.Valid() {
					return core.Result{}, core.ErrAgent
				}
				return core.Result{Question: ev.Question}, nil
			case "result":
				text = string(ev.Result)
			default:
				return core.Result{}, core.ErrAgent
			}
		}
	}
	if scanner.Err() != nil || len(text) > 64000 {
		return core.Result{}, core.ErrAgent
	}
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(strings.TrimPrefix(text, "```json"), "```")
	text = strings.TrimSpace(strings.TrimSuffix(text, "```"))
	var res core.Result
	if json.Unmarshal([]byte(text), &res) != nil {
		return res, core.ErrAgent
	}
	res.Tokens = max(0, tokens)
	if hook != nil && tokens > 0 {
		if _, err := hook(ctx, core.Event{Kind: "usage", Tokens: tokens}); err != nil {
			return core.Result{}, err
		}
	}
	return res, nil
}
func (a Adapter) Run(ctx context.Context, req core.Request, hook core.AgentHook) (core.Result, error) {
	p, err := a.process(req)
	if err != nil {
		return core.Result{}, err
	}
	if p.Provider != "" && !a.HasKey {
		return core.Result{}, core.ErrAuth
	}
	var out bytes.Buffer
	if err = a.Sandbox.Execute(ctx, p, &out); err != nil {
		if hook != nil {
			_, _ = hook(ctx, core.Event{Kind: "error"})
		}
		if errors.Is(err, core.ErrBuild) {
			return core.Result{}, core.ErrAgent
		}
		return core.Result{}, err
	}
	return a.parse(ctx, out.Bytes(), hook)
}
