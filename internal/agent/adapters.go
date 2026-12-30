package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type Adapter struct {
	Provider string
	Sandbox  core.IsolationProvider
	HasKey   bool
}

type Availability struct {
	Installed     bool   `json:"installed"`
	Authenticated bool   `json:"authenticated"`
	Version       string `json:"version,omitempty"`
}

func (a Adapter) Detect(ctx context.Context) Availability {
	status := Availability{Authenticated: a.HasKey}
	if Find(a.Provider) == nil {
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
	builtin := Find(a.Provider)
	if builtin == nil {
		var err error
		p.Program, p.Input, err = pluginProcess(a.Provider, req)
		return p, err
	}
	p.Provider = a.Provider
	p.Args = slices.Clone(builtin.args)
	if cfg.Model != "" {
		p.Args = append(p.Args, "--model", cfg.Model)
	}
	if cfg.Effort != "" {
		p.Args = append(p.Args, "--effort", cfg.Effort)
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
	builtin := Find(a.Provider)
	var out answer
	for scanner.Scan() {
		var ev event
		if json.Unmarshal(scanner.Bytes(), &ev) != nil {
			continue
		}
		if ev.Error || ev.Type == "turn.failed" {
			return core.Result{}, core.ErrAgent
		}
		var err error
		if builtin != nil {
			err = builtin.read(ev, &out)
		} else {
			err = readPlugin(ctx, ev, &out, hook)
		}
		if err != nil {
			return core.Result{}, err
		}
		if out.question != nil {
			return core.Result{Question: out.question}, nil
		}
	}
	if scanner.Err() != nil || len(out.text) > 64000 {
		return core.Result{}, core.ErrAgent
	}
	text := strings.TrimSpace(out.text)
	text = strings.TrimPrefix(strings.TrimPrefix(text, "```json"), "```")
	text = strings.TrimSpace(strings.TrimSuffix(text, "```"))
	var res core.Result
	if json.Unmarshal([]byte(text), &res) != nil {
		return res, core.ErrAgent
	}
	res.Tokens = max(0, out.tokens)
	if hook != nil && out.tokens > 0 {
		if _, err := hook(ctx, core.Event{Kind: "usage", Tokens: out.tokens}); err != nil {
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
