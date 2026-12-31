package app

import (
	"context"
	"fmt"
	"log"
	"maps"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/agent"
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
	for _, p := range agent.Providers {
		av := agent.Adapter{Provider: p.Name, Sandbox: d, HasKey: c.Secrets[p.Name] != ""}.Detect(ctx)
		res[p.Name] = av
		if av.Installed {
			res[p.Name+"Login"] = p.LoggedIn(ctx)
		}
	}
	return res
}
func (a *App) agentCheck(ctx context.Context, c Config, name string) error {
	if p := agent.Find(name); p != nil {
		return p.CheckKey(ctx, c.Secrets[name])
	}
	if c.RunnerImage == "" {
		return core.ErrAuth
	}
	return a.Docker(c).Check(ctx)
}

// Wrangler starts a whole Node process. Reuse a successful check for a while,
// but repeat a failed one every time so a recovery shows up at once.
func (a *App) accountCheck(ctx context.Context, c Config) error {
	key := a.Store.Vault.Hash("account", c.Account, c.Secrets["cloudflare"])
	if a.accountKey == key && time.Since(a.accountAt) < 10*time.Minute {
		return nil
	}
	a.accountKey = ""
	accounts, err := a.Wrangler(c).Accounts(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(accounts, func(v ship.Account) bool { return v.ID == c.Account }) {
		return core.ErrAuth
	}
	a.accountKey, a.accountAt = key, time.Now()
	return nil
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
		} else if err = a.accountCheck(ctx, c); err != nil {
			h.Deployment = core.Code(err)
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

func (a *App) dockerStatus() core.DockerStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.health.Docker
}
