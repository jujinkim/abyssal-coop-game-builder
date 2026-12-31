package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/app"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/ship"
)

const testDashboard = "https://acogb-dash-test.example.workers.dev"

type wizardTest struct {
	t                               *testing.T
	w                               setupWizard
	output                          bytes.Buffer
	cfg                             setupConfig
	answers                         []string
	calls, hidden                   []string
	pair                            app.Pair
	multiple, missingLogin, expired bool
	docker                          core.DockerStatus
	prepareErr, accountErr          error
}

func newWizard(t *testing.T, answers ...string) *wizardTest {
	t.Helper()
	m := &wizardTest{t: t, answers: answers}
	m.cfg.Settings = app.Settings{Language: "ko", Concurrent: 2, Minutes: 30, Default: core.AgentSettings{Provider: "codex"}}
	m.cfg.Configured = map[string]bool{}
	m.w = setupWizard{ctx: t.Context(), request: m.request, out: &m.output, poll: time.Microsecond, lang: "en"}
	m.w.read = func(hidden bool) (string, error) {
		if len(m.answers) == 0 {
			t.Fatal("unexpected prompt")
		}
		v := m.answers[0]
		m.answers = m.answers[1:]
		if hidden {
			m.hidden = append(m.hidden, v)
		}
		return v, nil
	}
	return m
}

func (m *wizardTest) request(_ context.Context, path string, input, output any) error {
	m.t.Helper()
	m.calls = append(m.calls, path)
	var reply any
	switch path {
	case "config":
		if input != nil {
			body := input.(map[string]any)
			m.cfg.Settings = body["settings"].(app.Settings)
			for k, v := range body["secrets"].(map[string]string) {
				if v == "" {
					m.t.Fatal("empty credential would overwrite a saved key")
				}
				m.cfg.Configured[k] = true
			}
		}
		reply = m.cfg
	case "state":
		reply = map[string]any{"lastSync": time.Now().Unix(), "online": m.cfg.Settings.Enabled}
	case "environment":
		if m.docker == "" {
			m.docker = core.RunnerMissing
		}
		reply = map[string]any{"git": true, "wrangler": true, "docker": m.docker != core.DockerMissing, "dockerStatus": m.docker, "engine": m.docker == core.RunnerMissing || m.docker == core.CustomRunnerMissing || m.docker == core.DockerReady, "runner": m.docker == core.DockerReady}
	case "prepare":
		return m.prepareErr
	case "agent":
		if !m.cfg.Configured[m.cfg.Settings.Default.Provider] {
			return core.ErrAuth
		}
	case "link":
		link := input.(core.Link)
		if !m.cfg.Configured[link.Platform] {
			return core.ErrAuth
		}
		if link.Platform == core.Discord {
			reply = botInfo{ID: "1234", Invite: "https://discord.com/oauth2/authorize?client_id=1234&scope=bot&permissions=3072&integration_type=0"}
		} else {
			reply = botInfo{ID: "sample_bot", Invite: "https://t.me/sample_bot?startgroup=true"}
		}
	case "accounts":
		if m.accountErr != nil {
			return m.accountErr
		}
		if m.missingLogin && !m.cfg.Configured["cloudflare"] {
			return core.ErrAuth
		}
		accounts := []ship.Account{{ID: strings.Repeat("a", 32), Name: "Personal"}}
		if m.multiple {
			accounts = append(accounts, ship.Account{ID: strings.Repeat("b", 32), Name: "Team"})
		}
		reply = accounts
	case "provision":
		m.cfg.Settings.Dashboard = testDashboard
		reply = map[string]string{"url": testDashboard}
	case "pair":
		if input != nil {
			platform := input.(map[string]string)["platform"]
			m.pair = app.Pair{Code: "123abc", Platform: platform, Expires: time.Now().Add(5 * time.Minute).Unix()}
		} else if m.expired {
			m.pair = app.Pair{}
		} else {
			m.pair.Link = &core.Link{Platform: m.pair.Platform, Channel: "555", Guild: "666"}
			if m.pair.Platform == core.Telegram {
				m.pair.Link = &core.Link{Platform: core.Telegram, Channel: "-12345"}
			}
		}
		reply = m.pair
	case "handoff":
		body := input.(app.SetupRequest)
		if body.Code != m.pair.Code || body.TelegramApproved != (m.pair.Platform == core.Telegram) {
			m.t.Fatal("wrong handoff receipt")
		}
		if body.Start != "" {
			if body.RoomName != "Sea" || body.Start != m.w.start || (body.GameName == "Reef") != (body.Start == "game") {
				m.t.Fatal("direct start fields")
			}
			m.cfg.Settings.Enabled = true
		} else {
			m.cfg.Handoff = m.pair.Platform
		}
	case "handoff/cancel":
		m.cfg.Handoff = ""
	default:
		m.t.Fatalf("unexpected request to %s", path)
	}
	if output == nil {
		return nil
	}
	data, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, output)
}

func TestSetupCanLinkWithoutDocker(t *testing.T) {
	for _, tc := range []struct {
		status     core.DockerStatus
		prepareErr error
		hint       string
	}{
		{core.DockerMissing, nil, "Install Docker"},
		{core.DockerOffline, nil, "docker info"},
		{core.DockerDenied, nil, "permissions"},
		{core.CustomRunnerMissing, nil, "custom Docker image"},
		{core.RunnerMissing, core.ErrSandbox, "free disk space"},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			m := newWizard(t, "", "sample-ai", "", "sample-bot", "sample-secret", "y", "y", "yes")
			m.docker, m.prepareErr = tc.status, tc.prepareErr
			if err := m.w.run(false, false); err != nil {
				t.Fatal(err)
			}
			if m.cfg.Handoff != core.Discord || !strings.Contains(m.output.String(), tc.hint) || !strings.Contains(m.output.String(), "will wait for Docker") {
				t.Fatal("expected actionable warning and successful handoff")
			}
			if slices.Contains(m.calls, "prepare") != (tc.status == core.RunnerMissing) {
				t.Fatal("incorrect runner build attempt")
			}
		})
	}
}

func TestSetupDiscordThenResumeAndCancel(t *testing.T) {
	m := newWizard(t, "", "sample-ai", "", "sample-bot", "sample-secret", "y", "y", "yes")
	if err := m.w.run(false, false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.hidden, []string{"sample-ai", "sample-bot", "sample-secret"}) {
		t.Fatal("missing hidden prompt")
	}
	for _, v := range m.hidden {
		if strings.Contains(m.output.String(), v) {
			t.Fatal("credential echoed")
		}
	}
	if len(m.answers) != 0 || m.cfg.Settings.DiscordClient != "1234" || m.cfg.Handoff != core.Discord || m.cfg.Settings.Enabled || m.cfg.Settings.Step != 5 {
		t.Fatal("unexpected setup state")
	}
	for _, v := range []string{"permissions=3072", "!link 123abc", testDashboard + "/api/callback/discord", "setup --cancel"} {
		if !strings.Contains(m.output.String(), v) {
			t.Errorf("missing instruction %s", v)
		}
	}
	m.calls = nil
	m.output.Reset()
	if err := m.w.run(false, false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.calls, []string{"config", "state"}) || !strings.Contains(m.output.String(), testDashboard) {
		t.Fatal("resume repeated a setup operation")
	}
	if err := m.w.run(false, true); err != nil || m.cfg.Handoff != "" || !m.cfg.Configured["discord"] {
		t.Fatal("failed to cancel")
	}
	m.cfg.Settings.Enabled = true
	m.calls = nil
	if err := m.w.run(false, false); err != nil || !slices.Equal(m.calls, []string{"config"}) {
		t.Fatal("existing installation modified")
	}
}

func TestSetupTelegramAndCloudflareToken(t *testing.T) {
	m := newWizard(t, "2", "sample-ai", "telegram", "sample-bot", "sample-cloud", "2", "non-numeric", "3456", "sample-signin", "y", "예", "y")
	m.multiple = true
	m.missingLogin = true
	m.w.lang = "ko"
	if err := m.w.run(false, false); err != nil {
		t.Fatal(err)
	}
	s := m.cfg.Settings
	if s.Default.Provider != "claude" || s.Account != strings.Repeat("b", 32) || s.TelegramClient != "3456" || m.cfg.Handoff != core.Telegram || !strings.Contains(m.output.String(), "/link 123abc") {
		t.Fatal("unexpected telegram setup")
	}
	if !slices.Equal(m.hidden, []string{"sample-ai", "sample-bot", "sample-cloud", "sample-signin"}) || strings.Contains(m.output.String(), "sample-") {
		t.Fatal("credential handling")
	}
}

// Running out of answers fails the test, so a prompt for a token would too.
func TestSetupBlamesTheConnectionNotTheLogin(t *testing.T) {
	m := newWizard(t, "", "sample-ai", "", "sample-bot")
	m.accountErr = core.ErrUnavailable
	if err := m.w.run(false, false); !errors.Is(err, core.ErrUnavailable) || !strings.Contains(m.output.String(), "Could not reach Cloudflare") {
		t.Fatal("offline setup gave the wrong advice", err)
	}
	if !m.cfg.Configured["discord"] || m.cfg.Configured["cloudflare"] {
		t.Fatal("setup did not keep its progress")
	}
}

func TestSetupExitBeforeDeploymentOrHandoff(t *testing.T) {
	for _, tc := range []struct {
		name      string
		local     bool
		input     []string
		err       error
		forbidden string
	}{
		{"early-local", false, []string{":local"}, nil, "agent"},
		{"after-bot", true, []string{"", "fake-ai", "", "fake-bot"}, nil, "accounts"},
		{"decline-deployment", false, []string{"", "fake-ai", "", "fake-bot", "fake-secret", ""}, context.Canceled, "provision"},
		{"decline-telegram", false, []string{"", "fake-ai", "2", "fake-bot", "1234", "fake-secret", "y", "n"}, context.Canceled, "pair"},
		{"decline-admin", false, []string{"", "fake-ai", "", "fake-bot", "fake-secret", "y", "y", "no"}, context.Canceled, "handoff"},
		{"expired-code", false, []string{"", "fake-ai", "", "fake-bot", "fake-secret", "y", "y"}, core.ErrExpired, "handoff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newWizard(t, tc.input...)
			m.expired = tc.err == core.ErrExpired
			if err := m.w.run(tc.local, false); !errors.Is(err, tc.err) {
				t.Fatal(err)
			}
			if slices.Contains(m.calls, tc.forbidden) || m.cfg.Handoff != "" || m.cfg.Settings.Enabled {
				t.Fatal("unexpected setup side effect")
			}
			if tc.err == nil && !strings.Contains(m.output.String(), "acogb url") {
				t.Fatal("missing local link instructions")
			}
		})
	}
}

func TestLocalSetupUsesAuthenticatedDaemonAndKeepsKeys(t *testing.T) {
	a, err := app.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	if err = a.Update(a.Config().Settings, map[string]string{"codex": "stored-agent-value", "discord": "stored-bot-value"}, nil); err != nil {
		t.Fatal(err)
	}
	handler := &app.Local{App: a, Token: core.ID()}
	server := httptest.NewUnstartedServer(handler)
	handler.Host = server.Listener.Addr().String()
	server.Start()
	defer server.Close()
	s := session{Host: handler.Host, Token: handler.Token}
	wrong := session{Host: s.Host, Token: "wrong"}
	if err := wrong.request(t.Context(), "config", nil, nil); err != core.ErrAuth {
		t.Fatal("unauthenticated local request")
	}
	m := newWizard(t, "", "", "", "")
	m.cfg.Configured = map[string]bool{"codex": true, "discord": true}
	m.w.request = func(ctx context.Context, path string, input, output any) error {
		switch path {
		case "config", "state":
			return s.request(ctx, path, input, output)
		}
		return m.request(ctx, path, input, output)
	}
	if err = m.w.run(true, false); err != nil {
		t.Fatal(err)
	}
	c := a.Config()
	if c.Step != 3 || c.DiscordClient != "1234" || c.Language != "en" || c.Secrets["codex"] != "stored-agent-value" || c.Secrets["discord"] != "stored-bot-value" {
		t.Fatal("wrong local continuation")
	}
	if strings.Contains(m.output.String(), "stored-") || strings.Contains(m.output.String(), s.Token) {
		t.Fatal("private material in redirected output")
	}
}

func TestRedirectedSetupInput(t *testing.T) {
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if _, err = out.WriteString("1\nsynthetic-credential\r\nend"); err != nil {
		t.Fatal(err)
	}
	out.Close()
	var output bytes.Buffer
	read := terminalReader(t.Context(), in, &output)
	for i, want := range []string{"1", "synthetic-credential", "end"} {
		v, err := read(i == 1)
		if err != nil || v != want {
			t.Fatal("unexpected input handling")
		}
	}
	if _, err = read(true); err != context.Canceled || output.Len() != 0 {
		t.Fatal("unexpected output or EOF")
	}
}

func TestDirectCLIStart(t *testing.T) {
	for _, start := range []string{"game", "room"} {
		t.Run(start, func(t *testing.T) {
			answers := []string{"", "fake-ai", "", "fake-bot", "fake-secret", "y", "not/valid", "Sea"}
			if start == "game" {
				answers = append(answers, "Reef")
			}
			m := newWizard(t, append(answers, "y", "y")...)
			m.w.start = start
			if err := m.w.run(false, false); err != nil {
				t.Fatal(err)
			}
			if !m.cfg.Settings.Enabled || m.cfg.Handoff != "" || !strings.Contains(m.output.String(), "!join") {
				t.Fatal("missing start confirmation")
			}
		})
	}
}
