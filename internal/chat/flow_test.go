package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	d "github.com/bwmarrin/discordgo"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/agent"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/ship"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

type recorder struct {
	core.ChatProvider
	mu     sync.Mutex
	sent   []string
	broken bool
}

func (rec *recorder) Send(_ context.Context, _ core.Link, n core.Notice) error {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.broken {
		return core.ErrUnavailable
	}
	rec.sent = append(rec.sent, n.Text)
	return nil
}
func TestTelegramLongPolling(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/botfixture/getUpdates" {
			t.Error("unexpected method")
			w.WriteHeader(403)
			return
		}
		count++
		if count > 1 {
			cancel()
			return
		}
		io.WriteString(w, `{"ok":true,"result":[
 {"update_id":12,"message":{"message_id":8,"chat":{"id":-8,"type":"group"},"from":{"id":125,"first_name":"Member"},"text":"[Farm] one"}},
 {"update_id":13,"message":{"message_id":9,"chat":{"id":-8,"type":"group"},"from":{"id":125,"is_bot":true},"text":"ignored"}},
 {"update_id":14,"message":{"message_id":10,"chat":{"id":-8,"type":"group"},"from":{"id":125},"sticker":{"file_id":"x"}}}]}`)
	}))
	defer server.Close()
	tg := NewTelegram("fixture")
	tg.endpoint = server.URL
	var got []core.Incoming
	_ = tg.Listen(ctx, func(_ context.Context, in core.Incoming) error { got = append(got, in); return nil })
	if tg.offset != 15 || len(got) != 2 || got[0].Text != "[Farm] one" || got[1].Image == nil {
		t.Fatal("Telegram routing")
	}
}
func TestPermissions(t *testing.T) {
	store, err := core.OpenStore(t.TempDir())
	must(t, err)
	defer store.Close()
	r := core.Room{ID: core.ID(), Name: "test", Language: "en"}
	must(t, store.SaveRoom(r))
	h := NewHandler(store, NewHub("", ""), nil)
	h.DockerStatus = func() core.DockerStatus { return core.DockerOffline }
	for _, cmd := range []string{"!status", "/status"} {
		n, err := h.Commands.Execute(t.Context(), r, core.Viewer, cmd)
		if err != nil || !strings.Contains(n.Text, "docker info") {
			t.Fatal("status did not include runner guidance")
		}
	}
	if _, err = h.Commands.Execute(t.Context(), r, core.Participant, "/create x"); err != core.ErrDenied {
		t.Fatal(err)
	}
	_, err = h.Commands.Execute(t.Context(), r, core.Owner, "/create@my_bot Farm | pixel art")
	must(t, err)
	projects, err := store.Projects(r.ID)
	must(t, err)
	if len(projects) != 1 || projects[0].Rules != "pixel art" {
		t.Fatal("command not applied")
	}
	_, err = h.Commands.Execute(t.Context(), r, core.Owner, "!settings Farm | 60 2 10 0 1")
	must(t, err)
	p, err := store.Project(projects[0].ID)
	must(t, err)
	if p.Daily || !p.Images || p.Length != 10 || p.Limit != 2 || p.Schedule != 60 {
		t.Fatal(p)
	}
	if strings.Contains(h.Commands.Help(core.Participant, "en"), "restore") {
		t.Fatal("admin command shown")
	}
	if !strings.Contains(h.Commands.Help(core.Owner, "ko"), "절대 규칙") {
		t.Fatal("missing KO help")
	}
}

// Local deterministic agent stands in for paid inference only. The real
// collection, prompts, Git, container tests, loopback server and rollback run.
type localBuilder struct {
	t                                   *testing.T
	store                               *core.Store
	project                             core.Project
	rounds, reviews, repairs, questions int
	broken, revise                      bool
}

func (*localBuilder) Name() string { return "fixture" }
func (*localBuilder) Detect(context.Context) core.Availability {
	return core.Availability{Installed: true, Authenticated: true}
}
func (b *localBuilder) Run(_ context.Context, r core.Request, _ core.AgentHook) (core.Result, error) {
	for _, secret := range []string{"SecretNickname", "TGAuthor", "569812345678", "private-token", "mysecret@example.org", "discord.com/channels/", "embedded-test-secret"} {
		if strings.Contains(r.Prompt, secret) {
			b.t.Fatal("unsafe agent input")
		}
	}
	result := core.Result{Approved: true, Summary: "Moonlit orchard", Decisions: []core.Decision{{Kind: "merged", Change: "Combined harvest", Reason: "Two ideas complement each other"}, {Kind: "discarded", Change: "External service", Reason: "Fixed hosting"}}}
	switch r.Phase {
	case "plan":
		if !strings.Contains(r.Prompt, "earlier") || !strings.Contains(r.Prompt, "No purchase") || !strings.Contains(r.Prompt, "One orchard") {
			b.t.Fatal("priority contract missing")
		}
		if b.rounds == 0 {
			a, z := strings.Index(r.Prompt, "moon"), strings.Index(r.Prompt, "pears")
			if a < 0 || z < 0 || a > z {
				b.t.Fatal("platform ideas missing or unordered")
			}
			if b.questions == 0 {
				b.questions++
				return core.Result{Question: &core.Question{Prompt: "Which tree?", Options: []string{"peach", "pear"}, Recommend: 1}}, nil
			}
			if !strings.Contains(r.Prompt, "→ pear") {
				b.t.Fatal("poll fallback missing")
			}
		}
	case "repair", "develop":
		if r.Phase == "repair" {
			b.repairs++
		} else {
			b.rounds++
		}
		if b.rounds == 2 {
			first, err := os.ReadFile(filepath.Join(r.Workspace, "public", "index.html"))
			must(b.t, err)
			if !bytes.Contains(first, []byte("moon pears")) {
				b.t.Fatal("did not resume the first game")
			}
		}
		must(b.t, os.MkdirAll(filepath.Join(r.Workspace, "public"), 0700))
		version := fmt.Sprint(b.rounds)
		html := "<main>moon pears " + version + "<button onclick='this.textContent=Number(this.textContent)+1'>0</button></main>"
		test := "import assert from 'node:assert/strict'; import fs from 'node:fs';assert.match(fs.readFileSync('public/index.html','utf8'),/button/);"
		if b.broken {
			test = "throw new Error('intentional failure')"
		}
		for path, data := range map[string]string{"public/index.html": html, "test.mjs": test, "DESIGN.md": "Collect fruit at night " + version} {
			must(b.t, os.WriteFile(filepath.Join(r.Workspace, path), []byte(data), 0600))
		}
	case "review":
		b.reviews++
		if b.revise {
			b.revise = false
			b.project.Rules = "One orchard, now at night"
			must(b.t, b.store.SaveProject(b.project, time.Now()))
		} else if !strings.Contains(r.Prompt, "now at night") {
			b.t.Fatal("old rules used for review")
		}
	}
	return result, nil
}

type failedProbe struct{ core.DeploymentProvider }

func (failedProbe) Healthy(context.Context, core.Release) error { return core.ErrUnavailable }

func TestTwoPlatformsTwoReleases(t *testing.T) {
	if os.Getenv("ACOGB_CONTAINER_TEST") != "1" {
		t.Skip("container integration")
	}
	ctx := t.Context()
	dir := t.TempDir()
	s, err := core.OpenStore(dir)
	must(t, err)
	defer s.Close()
	r := core.Room{ID: core.ID(), Language: "en", Name: "Night", Rules: "No purchase", Links: []core.Link{{Platform: core.Discord, Channel: "12345", Guild: "99"}, {Platform: core.Telegram, Channel: "-97999", TelegramApproved: true}}}
	must(t, s.SaveRoom(r))
	addr, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	p := core.NewProject(r.ID, "Farm")
	p.Rules = "One orchard"
	p.Hosting = core.Tunnel
	p.Host = "farm.invalid"
	p.Port = addr.Addr().(*net.TCPAddr).Port
	addr.Close()
	start := time.Now().Add(-5 * time.Second).Truncate(time.Second)
	must(t, s.SaveProject(p, start))
	// With no chat reachable, the first job's question resolves without a wait.
	logs := &recorder{broken: true}
	other := &recorder{broken: true}
	hub := &Hub{Providers: map[string]core.ChatProvider{core.Discord: logs, core.Telegram: other}}
	h := NewHandler(s, hub, nil)
	for i, link := range r.Links {
		id := []string{"569812345678", "2586"}[i]
		must(t, h.Receive(ctx, core.Incoming{Link: link, Author: id, Action: "join"}))
	}
	now := time.Now().Truncate(time.Second)
	in := fromDiscord(&d.Message{ID: "1", GuildID: "99", ChannelID: "12345", Timestamp: now.Add(time.Second), Author: &d.User{ID: "569812345678", Username: "SecretNickname"}, Content: "[Farm] pears SecretNickname <@123456789> mysecret@example.org"})
	must(t, h.Receive(ctx, in))
	var u tgUpdate
	must(t, json.Unmarshal([]byte(fmt.Sprintf(`{"message":{"message_id":77,"date":%d,"from":{"id":2586,"first_name":"TGAuthor"},"chat":{"id":-97999,"type":"group"},"text":"moon TGAuthor https://discord.com/channels/1/2/3 token:private-token"}}`, now.Unix())), &u))
	tg, ok := NewTelegram("").decode(u)
	if !ok {
		t.Fatal("Telegram event")
	}
	must(t, h.Receive(ctx, tg))
	a := &localBuilder{t: t, store: s, project: p, revise: true}
	work := filepath.Join(dir, "work")
	git := ship.Git{Root: filepath.Join(dir, "repos"), Scratch: work, Deny: []string{"embedded-test-secret"}}
	sandbox := &agent.Docker{Instance: "test-" + core.ID()}
	if sandbox.Check(ctx) != nil {
		must(t, sandbox.Prepare(ctx, dir))
	}
	tunnel := &ship.Tunnel{Root: filepath.Join(dir, "live"), Source: git, Instance: sandbox.Instance}
	defer tunnel.Close()
	engine := core.Engine{Store: s, Sandbox: sandbox, Agents: map[string]core.AgentProvider{"fixture": a}, Defaults: core.AgentSettings{Provider: "fixture"}, Source: git, Deploy: map[string]core.DeploymentProvider{core.Tunnel: tunnel}, Broadcast: hub.Broadcast, Deny: git.Deny}
	run := func(want int) error {
		start = start.Add(20 * time.Minute)
		cs, e := s.Advance(start)
		must(t, e)
		if len(cs) != 1 || cs[0].Count != want {
			t.Fatalf("wrong collection count: %#v", cs)
		}
		j, e := s.Claim(start)
		must(t, e)
		if j.ID == 0 {
			t.Fatal("job missing")
		}
		return engine.Run(ctx, j)
	}
	content := func(want string) {
		res, e := http.Get("http://127.0.0.1:" + strconv.Itoa(p.Port))
		must(t, e)
		defer res.Body.Close()
		data, e := io.ReadAll(res.Body)
		must(t, e)
		if !bytes.Contains(data, []byte(want)) {
			t.Fatalf("expected %q, got %s", want, data)
		}
	}
	must(t, run(2))
	first, _, err := s.Live(p.ID)
	must(t, err)
	if first == "" || a.reviews != 2 {
		t.Fatal("failed to re-review changed rules", a.reviews)
	}
	content("moon pears 1")
	logs.broken, other.broken = false, false
	send := func(id string) { in.ID = id; in.Text = "brighter fruit"; must(t, h.Receive(ctx, in)) }
	send("2")
	must(t, run(1))
	second, _, err := s.Live(p.ID)
	must(t, err)
	if first == second {
		t.Fatal("no new version")
	}
	content("moon pears 2")
	a.broken = true
	send("3")
	if err = run(1); !errors.Is(err, core.ErrBuild) || a.repairs != 2 {
		t.Fatal("wrong repair count", a.repairs, err)
	}
	content("moon pears 2")
	a.broken = false
	engine.Deploy[core.Tunnel] = failedProbe{tunnel}
	send("4")
	if err = run(1); !errors.Is(err, core.ErrDeploy) {
		t.Fatal("wrong post-deployment error", err)
	}
	content("moon pears 2")
	head, e := exec.Command("git", "--git-dir="+filepath.Join(git.Root, p.ID+".git"), "rev-parse", "HEAD").Output()
	must(t, e)
	live, _, e := s.Live(p.ID)
	must(t, e)
	if strings.TrimSpace(string(head)) != second || live != second {
		t.Fatal("failed deployment advanced Git or database")
	}
	engine.Deploy[core.Tunnel] = tunnel
	must(t, s.Restore(p.ID, first, start))
	must(t, run(0))
	content("moon pears 1")
	for _, rec := range []*recorder{logs, other} {
		if !strings.Contains(strings.Join(rec.sent, " "), "Fixed hosting") {
			t.Fatal("missing disposal reason")
		}
	}
	snapshot, e := s.Snapshot(true)
	must(t, e)
	public, _ := json.Marshal(snapshot)
	for _, bad := range []string{"TGAuthor", "SecretNickname", "mysecret", "private-token", "569812345678", "embedded-test-secret"} {
		if bytes.Contains(public, []byte(bad)) {
			t.Fatal("dashboard leak")
		}
	}
	tunnel.Close()
	entries, e := os.ReadDir(work)
	must(t, e)
	if len(entries) > 0 {
		t.Fatal("scratch leak", entries)
	}
}

// Exercise the first build with a real local checkout and a network-isolated
// runner. Provider input and all outgoing notifications stay in this test.
func TestFirstGameFromCollectedChat(t *testing.T) {
	if os.Getenv("ACOGB_CONTAINER_TEST") != "1" {
		t.Skip("container integration")
	}
	ctx := t.Context()
	dir := t.TempDir()
	s, err := core.OpenStore(dir)
	must(t, err)
	defer s.Close()
	now := time.Now().Truncate(time.Second)
	before := now.Add(-3 * time.Hour)
	r := core.Room{ID: core.ID(), Name: "Night", Rules: "No purchase", Language: "en", Links: []core.Link{
		{Platform: core.Discord, Channel: "12345", Guild: "99"},
		{Platform: core.Telegram, Channel: "-97999", TelegramApproved: true},
	}}
	must(t, s.SaveRoom(r))
	must(t, s.BeginWaiting(r.ID, map[string]bool{"enabled": true}, before))
	for _, link := range r.Links {
		must(t, s.Consent(r, link, "989867", true, before))
	}
	discord, tg := &recorder{broken: true}, &recorder{}
	hub := &Hub{Providers: map[string]core.ChatProvider{core.Discord: discord, core.Telegram: tg}}
	h := NewHandler(s, hub, nil)
	receive := func(link int, at time.Time, text string) {
		must(t, h.Receive(ctx, core.Incoming{Author: "989867", ID: core.ID(), Link: r.Links[link], At: at, Text: text}))
	}
	// localBuilder rejects this marker anywhere in an agent request.
	receive(0, before.Add(time.Minute), "embedded-test-secret")
	receive(0, now.Add(-time.Minute), "pears")
	receive(1, now.Add(-time.Hour), "moon")
	receive(1, now, "/status")
	if len(tg.sent) != 1 || !strings.Contains(tg.sent[0], "3 messages") {
		t.Fatal("missing waiting status")
	}
	// With no chat reachable, the first job's question resolves without a wait.
	tg.broken = true
	if j, err := s.Claim(now); err != nil || j.ID != 0 {
		t.Fatal("development began before selection")
	}
	action := core.Action{Room: r.ID, Kind: "start-game", Value: "Farm", Settings: &core.Project{Rules: "One orchard, now at night"}, Window: &core.StartWindow{Unit: "hours", Amount: 1}}
	must(t, s.Apply(core.Owner, action, now))
	room, err := s.Room(r.ID)
	must(t, err)
	p, err := s.Project(room.Default)
	must(t, err)
	// Keep the test publication on a private loopback port.
	addr, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	p.Hosting, p.Host, p.Port = core.Tunnel, "farm.invalid", addr.Addr().(*net.TCPAddr).Port
	addr.Close()
	must(t, s.SaveProject(p, now))
	sandbox := &agent.Docker{Instance: "test-" + core.ID()}
	if sandbox.Check(ctx) != nil {
		must(t, sandbox.Prepare(ctx, dir))
	}
	tunnel := &ship.Tunnel{Root: filepath.Join(dir, "live"), Source: ship.Git{Root: filepath.Join(dir, "repos"), Scratch: filepath.Join(dir, "work")}, Instance: sandbox.Instance}
	defer tunnel.Close()
	engine := core.Engine{Store: s, Sandbox: sandbox, Agents: map[string]core.AgentProvider{"fixture": &localBuilder{t: t, store: s, project: p}}, Defaults: core.AgentSettings{Provider: "fixture"}, Source: tunnel.Source, Deploy: map[string]core.DeploymentProvider{core.Tunnel: tunnel}, Broadcast: hub.Broadcast}
	j, err := s.Claim(now)
	must(t, err)
	if j.ID == 0 {
		t.Fatal("no first job")
	}
	// Simulate loss of the runner without changing the real Docker daemon
	// or removing a local image. The selected window must survive intact.
	sandbox.CustomImage = "acogb-fixture:absent-" + core.ID()
	if err := engine.Run(ctx, j); err != core.ErrRunnerUnavailable {
		t.Fatalf("unavailable runner: %v", err)
	}
	if next, err := s.Claim(now); err != nil || next.ID != 0 {
		t.Fatal("first game was retried while blocked")
	}
	sandbox.CustomImage = ""
	must(t, sandbox.Check(ctx))
	must(t, s.ResumeRunner())
	resumed, err := s.Claim(now)
	must(t, err)
	if resumed.ID != j.ID {
		t.Fatal("first game input lost")
	}
	must(t, engine.Run(ctx, resumed))
	live, _, err := s.Live(p.ID)
	must(t, err)
	if live == "" {
		t.Fatal("no local Git revision")
	}
	response, err := http.Get("http://127.0.0.1:" + strconv.Itoa(p.Port))
	must(t, err)
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	must(t, err)
	if !bytes.Contains(data, []byte("moon pears 1")) {
		t.Fatal("missing first build")
	}
}
