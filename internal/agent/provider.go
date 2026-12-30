package agent

import (
	"context"
	"net/http"
	"os/exec"
	"slices"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// Provider describes one built-in agent. Only the runner image also needs to
// know it: runtime/Dockerfile installs the CLI and runtime/relay.mjs points it
// at the relay. The browser labels are in web/src/model.svelte.ts.
type Provider struct {
	Name, Label, KeyLabel string

	args  []string // non-interactive run with JSON events
	login []string // succeeds when the host CLI is signed in

	origin string
	routes []string // the only paths a container may reach
	models string   // free request that needs a valid key
	accept string
	beta   string // request header the CLI may set through the relay
	sign   func(http.Header, string)

	read func(event, *answer) error
}

var Providers = []*Provider{&codex, &claude}

// answer collects what one run reports.
type answer struct {
	text     string
	tokens   int
	question *core.Question
}

// Find returns nil for a process plugin.
func Find(name string) *Provider {
	i := slices.IndexFunc(Providers, func(p *Provider) bool { return p.Name == name })
	if i < 0 {
		return nil
	}
	return Providers[i]
}
func Names() []string {
	var names []string
	for _, p := range Providers {
		names = append(names, p.Name)
	}
	return names
}

// LoggedIn reports a personal login of the host CLI. Jobs never use it.
func (p *Provider) LoggedIn(ctx context.Context) bool {
	return exec.CommandContext(ctx, p.Name, p.login...).Run() == nil
}
func (p *Provider) CheckKey(ctx context.Context, key string) error {
	if key == "" {
		return core.ErrAuth
	}
	req, err := http.NewRequestWithContext(ctx, "GET", p.origin+p.models, nil)
	if err != nil {
		return core.ErrInvalid
	}
	p.sign(req.Header, key)
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return core.ErrUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
		return nil
	case 401, 403:
		return core.ErrAuth
	}
	return core.ErrUnavailable
}
