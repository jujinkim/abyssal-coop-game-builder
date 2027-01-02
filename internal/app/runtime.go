package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/agent"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/chat"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/ship"
)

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
	for _, name := range append(agent.Names(), c.Default.Provider, c.Default.Fallback, p.Agent.Provider, p.Agent.Fallback) {
		if name == "" || agent.Find(name) == nil && c.RunnerImage == "" {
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

// recoverReleases repairs games whose release was cut off when the server last
// stopped. Their jobs wait, so a repair and a new release never overlap. After
// about an hour of failures the next job may start and replace the version.
func (a *App) recoverReleases(ctx context.Context, t *ship.Tunnel) {
	// A Wrangler that outlived a killed server may still be uploading.
	wait := 30 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		games, err := a.Store.CutOff()
		if err == nil && len(games) == 0 {
			return
		}
		c := a.Config()
		if err != nil || !c.Enabled {
			continue
		}
		const longest = 32 * time.Minute
		left := 0
		for _, id := range games {
			p, err := a.Store.Project(id)
			if err == nil {
				err = a.engine(c, t, p).Recover(ctx, id)
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				log.Printf("release recovery failed (%s)", core.Code(err))
			}
			if err != nil && wait < longest || a.Store.Recovered(id) != nil {
				left++
			}
		}
		if left == 0 {
			return
		}
		wait = min(2*wait, longest)
	}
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
		for _, prefix := range []string{"incoming-", "game-", "cloud-", "login-", "whoami-", "runner-", "index-", "worker-", "remove-"} {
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
	for _, fn := range []func(context.Context){a.listen, a.syncLoop, a.checks, a.report, func(ctx context.Context) { a.work(ctx, t) }, func(ctx context.Context) { a.recoverReleases(ctx, t) }} {
		wg.Go(func() { fn(ctx) })
	}
	wg.Wait()
	return nil
}
