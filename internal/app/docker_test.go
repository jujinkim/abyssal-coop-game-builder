package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// Exercise the daemon's actual scheduler and checks. The test Docker CLI
// discards input and returns a fixed plan without running code or using a key.
func TestAutomaticRunnerRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git required")
	}
	bin := t.TempDir()
	must(t, os.Symlink(git, filepath.Join(bin, "git")))
	t.Setenv("PATH", bin)
	a := setup(t)
	c := a.Config()
	c.Enabled = true
	c.Default.Provider = "fixture"
	c.RunnerImage = "acogb-fixture:local"
	must(t, a.persist(c))
	link := core.Link{Platform: core.Discord, Channel: "1738844", Guild: "9090"}
	r := core.Room{ID: core.ID(), Name: "Ocean", Language: "en", Links: []core.Link{link}}
	must(t, a.Store.SaveRoom(r))
	now := time.Now().Add(-21 * time.Minute)
	p := core.NewProject(r.ID, "Reef")
	must(t, a.Store.SaveProject(p, now))
	must(t, a.Store.Consent(r, link, "53212", true, now))
	accepted, err := a.Store.Collect(t.Context(), core.Incoming{Link: link, ID: core.ID(), Author: "53212", At: now, Text: "Blue reef"}, now)
	must(t, err)
	if !accepted {
		t.Fatal("missing fixture input")
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() { stop(); must(t, <-done) }()
	wait := func(status core.DockerStatus, state, stage string) core.Job {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			jobs, err := a.Store.History(p.ID, 0, 2)
			must(t, err)
			if a.dockerStatus() == status && len(jobs) == 1 && jobs[0].State == state && jobs[0].Stage == stage {
				return jobs[0]
			}
			if time.Now().After(deadline) {
				t.Fatalf("host %s, jobs %+v", a.dockerStatus(), jobs)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	first := wait(core.DockerMissing, "queued", "")
	data := []byte(`{"version":1,"type":"result","result":{"summary":"Recovered","decisions":[{"kind":"deferred","change":"fixture","reason":"test"}]}}`)
	frame := stringJSON(map[string]any{"kind": "stdout", "data": data})
	script := `#!/bin/sh
if [ -f "$PATH/offline" ]; then exit 1; fi
case "$1" in
  image) echo linux ;;
  run)
    IFS= read -r ignored || exit 1
    if [ ! -f "$PATH/second" ]; then
      echo failed > "$PATH/offline"
      exit 1
    fi
    printf '%s\n' '` + frame + `' '{"kind":"exit","code":0}' ;;
esac
`
	must(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700))
	a.requestCheck()
	interrupted := wait(core.DockerOffline, "queued", "runner-wait")
	must(t, os.Rename(filepath.Join(bin, "offline"), filepath.Join(bin, "second")))
	a.requestCheck()
	completed := wait(core.DockerReady, "success", "")
	if completed.ID != first.ID || interrupted.ID != first.ID || completed.Result.Summary != "Recovered" {
		t.Fatal("lost or duplicated resumed work")
	}
}

func TestDockerAlertDeliveryAndRestart(t *testing.T) {
	a := setup(t)
	r := core.Room{ID: core.ID(), Name: "Ocean", Language: "ko", Links: []core.Link{
		{Platform: core.Discord, Channel: "12455123", Guild: "1239"},
		{Platform: core.Telegram, Channel: "-424449", TelegramApproved: true},
	}}
	must(t, a.Store.SaveRoom(r))
	good := core.Health{Docker: core.DockerReady, Agent: "waiting", Deployment: "ok", Chat: "ok"}
	outage := good
	outage.Docker = core.DockerMissing
	var discord, telegram []string
	down := true
	send := func(_ context.Context, room core.Room, n core.Notice) error {
		if len(room.Links) != 1 || room.ID != r.ID {
			t.Fatal("invalid route")
		}
		if room.Links[0].Platform == core.Discord {
			discord = append(discord, n.Text)
		} else {
			if down {
				return core.ErrUnavailable
			}
			telegram = append(telegram, n.Text)
		}
		return nil
	}
	a.announceHealth(t.Context(), core.Health{}, good, send)
	if len(discord)+len(telegram) > 0 {
		t.Fatal("healthy start produced an alert")
	}
	a.announceHealth(t.Context(), good, outage, send)
	down = false
	a.announceHealth(t.Context(), outage, outage, send)
	a.announceHealth(t.Context(), outage, outage, send)
	if len(discord) != 1 || len(telegram) != 1 || discord[0] != telegram[0] || !strings.Contains(discord[0], "설치") || !strings.Contains(discord[0], "자동") {
		t.Fatal("missing or duplicate alerts", discord, telegram)
	}
	changed := outage
	changed.Docker = core.DockerDenied
	changed.Agent = "sandbox"
	a.announceHealth(t.Context(), outage, changed, send)
	if len(discord) != 2 || !strings.Contains(discord[1], "권한") || !strings.Contains(discord[1], "docker info") {
		t.Fatal("no alert when Docker cause changed")
	}
	for k := range a.dockerAlerts {
		if strings.Contains(k, r.Links[0].Channel) || strings.Contains(k, r.Links[1].Channel) {
			t.Fatal("raw chat id in diagnostic key")
		}
	}
	must(t, a.Store.Close())
	restarted, err := Open(a.Root)
	must(t, err)
	defer restarted.Store.Close()
	restarted.announceHealth(t.Context(), core.Health{}, changed, send)
	// Deployment is still down, so do not announce full service recovery.
	partial := good
	partial.Deployment = "auth"
	partial.Agent = "ok"
	restarted.announceHealth(t.Context(), changed, partial, send)
	restarted.announceHealth(t.Context(), partial, partial, send)
	if len(discord) != 3 || len(telegram) != 3 || !strings.Contains(discord[2], "Docker 복구") || strings.Contains(discord[2], "서비스 복구") || len(restarted.dockerAlerts) != 0 {
		t.Fatal("incorrect recovery notice", discord, telegram)
	}
}

func TestDockerStatusInSetupAndActiveSnapshots(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	a, pair := pairedSetup(t, core.Discord)
	must(t, a.beginHandoff(SetupRequest{Code: pair.Code}))
	status := a.checkHealth(t.Context(), false)
	if status.Docker != core.DockerMissing || status.Agent != "" || len(a.dockerAlerts) != 0 {
		t.Fatal("unexpected probe or notification while pending")
	}
	checkSnapshot := func() {
		t.Helper()
		raw, _, err := a.cloudBody(a.Config(), nil, "")
		must(t, err)
		var body struct{ Snapshot struct{ Health core.Health } }
		must(t, json.Unmarshal(raw, &body))
		state, err := a.State()
		must(t, err)
		if body.Snapshot.Health.Docker != core.DockerMissing || state["health"].(core.Health).Docker != core.DockerMissing {
			t.Fatal("missing local or member dashboard diagnosis")
		}
	}
	checkSnapshot()
	c := a.Config()
	command := remoteAction{Action: core.Action{Kind: "room-only", Room: c.Pending.Room, ID: "first-" + c.Pending.Room}, RoomName: "Ocean", Actor: c.Pending.Actor}
	must(t, a.finishHandoff(c, command))
	// A dry host has no token or remote account for these local checks.
	c = a.Config()
	c.Secrets = map[string]string{}
	c.Dashboard = ""
	c.Account = ""
	must(t, a.persist(c))
	if a.dockerStatus() != "" {
		t.Fatal("preview counted as an active check")
	}
	status = a.checkHealth(t.Context(), false)
	if status.Docker != core.DockerMissing || status.Agent != "waiting" {
		t.Fatal("collecting-only room did not monitor Docker", status)
	}
	checkSnapshot()
	p := core.NewProject(command.Room, "Reef")
	must(t, a.Store.Apply(core.Admin, core.Action{Kind: "start-game", Room: command.Room, Value: p.Name, Settings: &p, Window: &core.StartWindow{Unit: "new"}}, time.Now()))
	status = a.checkHealth(t.Context(), false)
	if status.Docker != core.DockerMissing || status.Agent != "sandbox" {
		t.Fatal("project did not wait for Docker")
	}
	checkSnapshot()
}
