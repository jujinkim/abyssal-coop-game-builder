package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/agent"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/chat"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/ship"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
)

func (a *App) Environment(ctx context.Context) map[string]any {
	c := a.Config()
	d := a.Docker(c)
	status := d.Status(ctx)
	res := map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "image": d.Image(), "runner": status == core.DockerReady, "dockerStatus": status}
	for _, key := range []string{"git", "docker", "wrangler", "cloudflared", "gh"} {
		_, err := exec.LookPath(key)
		res[key] = err == nil
	}
	res["engine"] = status == core.DockerReady || status == core.RunnerMissing || status == core.CustomRunnerMissing
	for _, name := range []string{"codex", "claude"} {
		adapter := agent.Adapter{Provider: name, Sandbox: d, HasKey: c.Secrets[name] != ""}
		av := adapter.Detect(ctx)
		res[name] = av
		if av.Installed {
			args := []string{"login", "status"}
			if name == "claude" {
				args = []string{"auth", "status", "--json"}
			}
			res[name+"Login"] = exec.CommandContext(ctx, name, args...).Run() == nil
		}
	}
	return res
}
func (a *App) agentCheck(ctx context.Context, c Config, name string) error {
	if name != "codex" && name != "claude" {
		if c.RunnerImage == "" {
			return core.ErrAuth
		}
		return a.Docker(c).Check(ctx)
	}
	key := c.Secrets[name]
	if key == "" {
		return core.ErrAuth
	}
	url := "https://api.openai.com/v1/models"
	if name == "claude" {
		url = "https://api.anthropic.com/v1/models?limit=1"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return core.ErrInvalid
	}
	if name == "codex" {
		req.Header.Set("Authorization", "Bearer "+key)
	} else {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return core.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return core.ErrAuth
	}
	if resp.StatusCode != 200 {
		return core.ErrUnavailable
	}
	return nil
}

// Wrangler starts a whole Node process. Reuse a successful check for a while,
// but repeat a failed one every time so a recovery shows up at once.
func (a *App) accountCheck(ctx context.Context, c Config) bool {
	key := a.Store.Vault.Hash("account", c.Account, c.Secrets["cloudflare"])
	if a.accountKey == key && time.Since(a.accountAt) < 10*time.Minute {
		return true
	}
	a.accountKey = ""
	accounts, err := a.Wrangler(c).Accounts(ctx)
	if err != nil || !slices.ContainsFunc(accounts, func(v ship.Account) bool { return v.ID == c.Account }) {
		return false
	}
	a.accountKey, a.accountAt = key, time.Now()
	return true
}

// Health runs under checkMu.
func (a *App) Health(ctx context.Context) core.Health {
	c := a.Config()
	rooms, err := a.Store.Rooms()
	h := core.Health{Agent: "ok", Deployment: "ok", Chat: "ok", Docker: a.Docker(c).Status(ctx)}
	if percent, e := cpu.PercentWithContext(ctx, 0, false); e == nil && len(percent) > 0 {
		n := int(percent[0] + 0.5)
		h.CPU = &n
	}
	if ram, e := mem.VirtualMemoryWithContext(ctx); e == nil {
		n := int(ram.UsedPercent + 0.5)
		h.RAM = &n
	}
	if err != nil || len(rooms) == 0 {
		h.Chat = "unconfigured"
	} else {
		a.mu.RLock()
		running := a.connected
		a.mu.RUnlock()
		if !c.Enabled || running == nil {
			running = a.Hub(c)
		}
		h.Chat = running.Check(ctx, rooms)
	}
	collectingOnly := c.Enabled && len(rooms) > 0 && !slices.ContainsFunc(rooms, func(r core.Room) bool { return r.Default != "" })
	if collectingOnly {
		h.Agent = "waiting"
	} else if h.Docker.Blocked() {
		h.Agent = "sandbox"
	} else if err = a.agentCheck(ctx, c, c.Default.Provider); err != nil {
		if c.Default.Fallback == "" || a.agentCheck(ctx, c, c.Default.Fallback) != nil {
			h.Agent = core.Code(err)
		}
	}
	if _, err = exec.LookPath("git"); err != nil && !collectingOnly {
		h.Deployment = "source"
	}
	workers := false
	// Check games together. A few unresponsive ones must not use up the time
	// limit and make the later checks fail as well.
	var games sync.WaitGroup
	var down atomic.Bool
	for _, r := range rooms {
		ps, _ := a.Store.Projects(r.ID)
		for _, p := range ps {
			if p.Hosting == core.Workers {
				workers = true
			}
			commit, url, _ := a.Store.Live(p.ID)
			if commit != "" && url != "" {
				games.Go(func() {
					if ship.CheckURL(ctx, url, commit) != nil {
						down.Store(true)
					}
				})
			}
		}
	}
	games.Wait()
	if down.Load() {
		h.Deployment = "unavailable"
	}
	if workers {
		if c.Account == "" {
			h.Deployment = "unconfigured"
		} else if !a.accountCheck(ctx, c) {
			h.Deployment = "auth"
		}
	}
	if c.Dashboard != "" {
		a.mu.RLock()
		last := a.lastSync
		a.mu.RUnlock()
		if last > 0 && time.Now().Unix()-last > 90 {
			h.Deployment = "heartbeat"
		}
	}
	return h
}
func healthNotice(prev, h core.Health, delivered core.DockerStatus, lang string) string {
	healthy := func(check core.Health) bool {
		return check.Chat == "ok" && (check.Agent == "ok" || check.Agent == "waiting" || check.Agent == "sandbox" && check.Docker.Blocked()) && check.Deployment == "ok"
	}
	var lines []string
	if delivered != h.Docker {
		if h.Docker.Blocked() {
			lines = append(lines, h.Docker.Alert(lang))
		} else if delivered.Blocked() && h.Docker == core.DockerReady {
			lines = append(lines, core.Local(lang, "Docker 복구 · 대기 중인 개발 작업을 자동으로 재개합니다.", "Docker recovered. Queued development work resumes automatically."))
		}
	}
	changed := prev.Chat != h.Chat || prev.Agent != h.Agent || prev.Deployment != h.Deployment
	if changed && (!healthy(h) || prev.Agent != "" && !healthy(prev) && !h.Docker.Blocked()) {
		text := core.Local(lang, "장애 발생", "Service fault")
		if healthy(h) {
			text = core.Local(lang, "서비스 복구", "Service recovered")
		}
		lines = append(lines, text+fmt.Sprintf(" · AI %s · %s %s · Chat %s", core.HealthLabel(h.Agent, lang), core.Local(lang, "배포", "Deploy"), core.HealthLabel(h.Deployment, lang), core.HealthLabel(h.Chat, lang)))
	}
	return strings.Join(lines, "\n")
}

func (a *App) updateHealth(ctx context.Context, c Config, h core.Health) {
	a.mu.Lock()
	if ctx.Err() != nil || c.Enabled != a.cfg.Enabled || c.RunnerImage != a.cfg.RunnerImage || !c.Enabled && a.cfg.Pending == nil {
		a.mu.Unlock()
		return
	}
	prev := a.health
	a.health = h
	a.mu.Unlock()
	if c.Enabled && h.Docker == core.DockerReady {
		if err := a.Store.ResumeRunner(); err != nil {
			log.Print("runner queue recovery failed")
		}
		if prev.Docker != h.Docker {
			a.Store.Signal()
		}
	}
	changed := prev.Chat != h.Chat || prev.Agent != h.Agent || prev.Deployment != h.Deployment || prev.Docker != h.Docker
	if changed {
		a.syncSoon()
	}
	if c.Enabled && (changed || h.Docker.Blocked() || len(a.dockerAlerts) > 0) {
		a.announceHealth(ctx, prev, h, a.Hub(c).Broadcast)
	}
}

// Remember only channels that received an outage. One disconnected chat can
// retry independently without repeating alerts in the other linked chats.
func (a *App) announceHealth(ctx context.Context, prev, h core.Health, send core.Broadcast) {
	rooms, err := a.Store.Rooms()
	if err != nil {
		return
	}
	next := make(map[string]core.DockerStatus)
	for _, r := range rooms {
		for _, link := range r.Links {
			key := a.Store.Vault.Hash("docker-alert", r.ID, link.Key())
			delivered := a.dockerAlerts[key]
			if text := healthNotice(prev, h, delivered, r.Language); text != "" {
				channel := r
				channel.Links = []core.Link{link}
				if err := send(ctx, channel, core.Notice{Text: text}); err != nil {
					log.Print("health notice failed")
				} else {
					delivered = h.Docker
				}
			}
			if delivered.Blocked() {
				next[key] = delivered
			}
		}
	}
	if !maps.Equal(next, a.dockerAlerts) {
		a.dockerAlerts = next
		if err := a.Store.Put("docker-alerts", next); err != nil {
			log.Print("could not save health notice status")
		}
	}
}

// Serialize manual checks with periodic checks so a slow, older result
// cannot overwrite a recovery or announce the same outage twice.
func (a *App) checkHealth(ctx context.Context, manual bool) core.Health {
	a.checkMu.Lock()
	defer a.checkMu.Unlock()
	c := a.Config()
	if !c.Enabled && c.Pending == nil && !manual {
		return core.Health{}
	}
	if manual {
		a.accountKey = ""
	}
	probe, end := context.WithTimeout(ctx, 40*time.Second)
	defer end()
	var h core.Health
	if c.Pending != nil {
		h.Docker = a.Docker(c).Status(probe)
	} else {
		h = a.Health(probe)
	}
	a.updateHealth(ctx, c, h)
	return h
}
func (a *App) checks(ctx context.Context) {
	tick := time.NewTicker(60 * time.Second)
	defer tick.Stop()
	for {
		a.checkHealth(ctx, false)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-a.probe:
		}
	}
}

func (a *App) startChat(ctx context.Context, c Config, pair Pair) func() {
	hub := a.Hub(c)
	if !a.Store.HasBridgeKeys() {
		delete(hub.Providers, core.Bridge)
	}
	if !c.Enabled {
		for name := range hub.Providers {
			if name != pair.Platform {
				delete(hub.Providers, name)
			}
		}
	}
	hub.Changed = a.requestCheck
	a.mu.Lock()
	a.connected = hub
	a.mu.Unlock()
	receiver := chat.NewHandler(a.Store, hub, c.Admins)
	receiver.DockerStatus = a.dockerStatus
	active, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		hub.Serve(active, func(ctx context.Context, in core.Incoming) error {
			if a.capture(in) || !c.Enabled {
				return nil
			}
			return receiver.Receive(ctx, in)
		})
	}()
	return func() { cancel(); <-done; a.mu.Lock(); a.connected = nil; a.mu.Unlock() }
}
func (a *App) listen(ctx context.Context) {
	stop := func() {}
	var key string
	defer func() { stop() }()
	timer := time.NewTicker(10 * time.Second)
	defer timer.Stop()
	for {
		c := a.Config()
		p := a.Pair()
		wanted := ""
		if c.Enabled || p.Code != "" && p.Link == nil {
			wanted = c.Secrets["discord"] + "\n" + c.Secrets["telegram"] + "\n" + strings.Join(c.Admins, ".") + fmt.Sprint(c.Enabled)
			if c.Enabled && a.Store.HasBridgeKeys() {
				wanted += fmt.Sprintf("\nbridge:%d", c.BridgePort)
			}
			if !c.Enabled {
				wanted += p.Platform
			}
		}
		if wanted != key {
			stop()
			stop = func() {}
			key = wanted
			if wanted != "" {
				stop = a.startChat(ctx, c, p)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-a.signal:
		}
	}
}

func (a *App) engine(c Config, t *ship.Tunnel, p core.Project) *core.Engine {
	d := a.Docker(c)
	g := a.Git(c)
	hub := a.Hub(c)
	providers := map[string]core.AgentProvider{}
	for _, name := range []string{"codex", "claude", c.Default.Provider, c.Default.Fallback, p.Agent.Provider, p.Agent.Fallback} {
		if name == "" || name != "codex" && name != "claude" && c.RunnerImage == "" {
			continue
		}
		providers[name] = agent.Adapter{Provider: name, Sandbox: d, HasKey: c.Secrets[name] != ""}
	}
	return &core.Engine{Store: a.Store, Agents: providers, Defaults: c.Default, Sandbox: d, Source: g, Deploy: map[string]core.DeploymentProvider{
		core.Workers: ship.Workers{Wrangler: a.Wrangler(c), Source: g, Deny: a.Deny(c)}, core.Tunnel: t,
	}, Deny: a.Deny(c), Timeout: time.Duration(c.Minutes) * time.Minute, Broadcast: hub.Broadcast}
}
func (a *App) resumeTunnels(ctx context.Context, t *ship.Tunnel) {
	rooms, _ := a.Store.Rooms()
	for _, r := range rooms {
		ps, _ := a.Store.Projects(r.ID)
		for _, p := range ps {
			if p.Hosting != core.Tunnel {
				continue
			}
			rev, _, err := a.Store.Live(p.ID)
			if err != nil || rev == "" {
				continue
			}
			dir, err := t.Source.Checkout(ctx, p.ID, rev)
			if err != nil {
				continue
			}
			_, err = t.Deploy(ctx, core.Release{Project: p, Path: dir, Commit: rev})
			os.RemoveAll(dir)
			if err != nil {
				log.Print("origin restart failed")
			}
		}
	}
}
func (a *App) dockerStatus() core.DockerStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.health.Docker
}

func (a *App) work(ctx context.Context, t *ship.Tunnel) {
	var jobs sync.WaitGroup
	defer jobs.Wait()
	completed := make(chan struct{}, 16)
	active := 0
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-a.Store.Wake:
		case <-completed:
			active--
		}
		if ctx.Err() != nil {
			return
		}
		c := a.Config()
		if !c.Enabled {
			timer.Reset(time.Minute)
			continue
		}
		cycles, err := a.Store.Advance(time.Now())
		if err != nil {
			log.Print("schedule transaction failed")
			timer.Reset(10 * time.Second)
			continue
		}
		for _, cycle := range cycles {
			select {
			case a.reports <- cycle:
			case <-ctx.Done():
				return
			}
		}
		for active < c.Concurrent && a.dockerStatus() == core.DockerReady {
			j, err := a.Store.Claim(time.Now())
			if err != nil {
				log.Print("queue claim failed")
				break
			}
			if j.ID == 0 {
				break
			}
			project, _ := a.Store.Project(j.Project)
			e := a.engine(c, t, project)
			active++
			jobs.Go(func() {
				defer func() { completed <- struct{}{} }()
				if err := e.Run(ctx, j); errors.Is(err, core.ErrRunnerUnavailable) {
					a.requestCheck()
				} else if err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("job %d ended (%s)", j.ID, core.Code(err))
				}
				a.syncSoon()
				tidy, end := context.WithTimeout(ctx, 10*time.Minute)
				defer end()
				if a.Git(c).Compact(tidy, j.Project) != nil && ctx.Err() == nil {
					log.Print("game repository compaction failed")
				}
			})
		}
		if len(cycles) > 0 {
			a.syncSoon()
		}
		timer.Reset(max(50*time.Millisecond, min(time.Minute, time.Until(a.Store.Deadline()))))
	}
}
func (a *App) report(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case cycle := <-a.reports:
			r, err := a.Store.Room(cycle.Project.Room)
			if err != nil {
				continue
			}
			a.mu.RLock()
			h := a.health
			a.mu.RUnlock()
			if err = a.Hub(a.Config()).Broadcast(ctx, r, core.CycleNotice(cycle, h, r.Language)); err != nil {
				log.Print("collection notice failed")
			}
		}
	}
}
func (a *App) Run(ctx context.Context) error {
	c := a.Config()
	if err := a.Store.Recovery(time.Now()); err != nil {
		return err
	}
	cleanup, cancel := context.WithTimeout(ctx, 12*time.Second)
	_ = a.Docker(c).Cleanup(cleanup)
	cancel()
	entries, err := os.ReadDir(a.Scratch)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		for _, prefix := range []string{"incoming-", "game-", "cloud-", "login-", "whoami-", "runner-", "index-", "worker-"} {
			if strings.HasPrefix(entry.Name(), prefix) {
				if err = os.RemoveAll(filepath.Join(a.Scratch, entry.Name())); err != nil {
					return err
				}
			}
		}
	}
	t := &ship.Tunnel{Root: filepath.Join(a.Root, "games"), Source: a.Git(c), Instance: a.Instance, Image: a.Docker(c).Image()}
	defer t.Close()
	if c.Enabled {
		a.resumeTunnels(ctx, t)
	}
	var wg sync.WaitGroup
	for _, fn := range []func(context.Context){a.listen, a.syncLoop, a.checks, a.report, func(ctx context.Context) { a.work(ctx, t) }} {
		wg.Go(func() { fn(ctx) })
	}
	wg.Wait()
	return nil
}
