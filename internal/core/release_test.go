package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

type passingRunner struct {
	testRunner
	hang bool // the next game test never ends
}

func (r *passingRunner) Execute(ctx context.Context, _ Process, _ io.Writer) error {
	if !r.hang {
		return nil
	}
	r.hang = false
	<-ctx.Done()
	return ctx.Err()
}

type scriptedAgent struct {
	AgentProvider
	run func(Request) (Result, error)
}

func (a scriptedAgent) Run(_ context.Context, r Request, _ AgentHook) (Result, error) {
	return a.run(r)
}

type memorySource struct {
	emptyCheckout
	saved int
}

func (s *memorySource) Save(context.Context, string, string, string, string) (string, error) {
	s.saved++
	return "v1", nil
}
func (*memorySource) SetLive(context.Context, string, string) error { return nil }

type scriptedHost struct{ check, deploy func() }

func (h scriptedHost) Check(context.Context, Release) error {
	if h.check != nil {
		h.check()
	}
	return nil
}
func (h scriptedHost) Deploy(context.Context, Release) (string, error) {
	if h.deploy != nil {
		h.deploy()
	}
	return "https://game.invalid", nil
}
func (scriptedHost) Healthy(context.Context, Release) error  { return nil }
func (scriptedHost) Rollback(context.Context, Release) error { return nil }

// studio builds a valid game in memory and records every notice and phase.
type studio struct {
	Engine
	source  *memorySource
	phases  []string
	notices []string
	chats   []Link // recipients of the last notice
}

func newStudio(f *fixture, host scriptedHost) *studio {
	s := &studio{source: &memorySource{emptyCheckout: emptyCheckout{root: f.dir}}}
	s.Engine = Engine{
		Store: f.Store, Sandbox: &passingRunner{}, Source: s.source,
		Defaults: AgentSettings{Provider: "fixture"},
		Deploy:   map[string]DeploymentProvider{f.project.Hosting: host},
		Broadcast: func(_ context.Context, r Room, n Notice) error {
			s.notices, s.chats = append(s.notices, n.Text), r.Links
			return nil
		},
	}
	s.answer(func(r Request) (Result, error) {
		if r.Phase == "develop" {
			check(f.t, os.MkdirAll(filepath.Join(r.Workspace, "public"), 0700))
			check(f.t, os.WriteFile(filepath.Join(r.Workspace, "public", "index.html"), []byte("<p>game</p>"), 0600))
			check(f.t, os.WriteFile(filepath.Join(r.Workspace, "test.mjs"), []byte("1"), 0600))
		}
		return Result{Summary: "night shift", Approved: true}, nil
	})
	return s
}
func (s *studio) answer(run func(Request) (Result, error)) {
	s.Agents = map[string]AgentProvider{"fixture": scriptedAgent{run: func(r Request) (Result, error) {
		s.phases = append(s.phases, r.Phase)
		return run(r)
	}}}
}

func TestWithdrawnMaterialIsNeverAnnounced(t *testing.T) {
	for name, outcome := range map[string]error{"every idea rejected": nil, "agent failure": ErrAgent} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.add(0, "zombie karaoke")
			f.add(1, "moon")
			f.advance()
			j := f.claim()
			s := newStudio(f, scriptedHost{})
			s.answer(func(Request) (Result, error) {
				check(t, f.Consent(f.room, f.room.Links[0], "4251122", false, f.now))
				return Result{Summary: "No change", Decisions: []Decision{{Kind: "discarded", Change: "zombie karaoke", Reason: "conflict"}}}, outcome
			})
			if err := s.Run(t.Context(), j); !errors.Is(err, ErrChanged) {
				t.Fatal("discarded result was reported as an outcome", err)
			}
			if len(s.notices) != 0 {
				t.Fatal("withdrawn material announced", s.notices)
			}
			again := f.claim()
			if got := f.ideas(again); again.ID != j.ID || len(got) != 1 || got[0].Text != "moon" {
				t.Fatal("remaining material was not queued again", again, got)
			}
		})
	}
}

func TestConcurrentCommandsKeepEachOther(t *testing.T) {
	f := setup(t)
	for i := range 40 {
		rules := fmt.Sprintf("rule %d", i)
		pause := "pause"
		if i%2 == 1 {
			pause = "resume"
		}
		done := make(chan error, 3)
		for _, a := range []Action{
			{Kind: pause, Project: f.project.ID},
			{Kind: "rules", Project: f.project.ID, Value: rules},
			{Kind: "room-rules", Value: rules},
		} {
			a.Room = f.room.ID
			go func() { done <- f.Apply(Owner, a, f.now) }()
		}
		for range 3 {
			check(t, <-done)
		}
		p, err := f.Project(f.project.ID)
		check(t, err)
		r, err := f.Room(f.room.ID)
		check(t, err)
		if p.Paused != (i%2 == 0) || p.Rules != rules || r.Rules != rules || r.Default != f.project.ID {
			t.Fatal("an accepted command was overwritten", i, p.Paused, p.Rules, r.Rules)
		}
	}
}

func TestSlowDeploymentNeverBlocksChat(t *testing.T) {
	f := setup(t)
	f.add(0, "moon")
	f.advance()
	j := f.claim()
	s := newStudio(f, scriptedHost{deploy: func() {
		done := make(chan error, 1)
		unlinked := f.room
		unlinked.Links = f.room.Links[:1]
		go func() {
			done <- errors.Join(
				f.SaveRoom(unlinked),
				f.Consent(f.room, f.room.Links[0], "777", true, f.now),
				f.Consent(f.room, f.room.Links[0], "4251122", false, f.now),
				f.Apply(Owner, Action{Room: f.room.ID, Project: f.project.ID, Kind: "rules", Value: "one hand"}, f.now),
				f.Apply(Owner, Action{Room: f.room.ID, Project: f.project.ID, Kind: "pause"}, f.now),
			)
		}()
		select {
		case err := <-done:
			check(t, err)
		case <-time.After(5 * time.Second):
			t.Error("chat waits for the deployment")
		}
	}})
	check(t, s.Run(t.Context(), j))
	live, url, err := f.Live(f.project.ID)
	check(t, err)
	if live != "v1" || url == "" || len(s.notices) != 1 {
		t.Fatal("a sealed release did not finish", live, url, s.notices)
	}
	if len(s.chats) != 1 || s.chats[0].Platform != Discord {
		t.Fatal("notice sent to an unlinked chat", s.chats)
	}
	p, err := f.Project(f.project.ID)
	check(t, err)
	if !p.Paused || p.Rules != "one hand" || !f.Joined(f.room, f.room.Links[0], "777") || f.Joined(f.room, f.room.Links[0], "4251122") {
		t.Fatal("a change made during deployment was lost")
	}
}

func TestChangesBeforeReleaseStopIt(t *testing.T) {
	for name, change := range map[string]func(*fixture) error{
		"rules": func(f *fixture) error {
			return f.Apply(Owner, Action{Room: f.room.ID, Project: f.project.ID, Kind: "rules", Value: "one hand"}, f.now)
		},
		"pause": func(f *fixture) error {
			return f.Apply(Owner, Action{Room: f.room.ID, Project: f.project.ID, Kind: "pause"}, f.now)
		},
		"withdrawal": func(f *fixture) error {
			return f.Consent(f.room, f.room.Links[0], "4251122", false, f.now)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.add(0, "moon")
			f.advance()
			j := f.claim()
			changed := false
			s := newStudio(f, scriptedHost{check: func() {
				if !changed {
					changed = true
					check(t, change(f))
				}
			}})
			err := s.Run(t.Context(), j)
			if name == "rules" {
				check(t, err)
				if want := []string{"plan", "develop", "review", "review"}; !slices.Equal(s.phases, want) || s.source.saved != 1 {
					t.Fatal("changed rules need a fresh review", s.phases, s.source.saved)
				}
				return
			}
			if !errors.Is(err, ErrChanged) || s.source.saved != 0 || len(s.notices) != 0 {
				t.Fatal("stopped candidate was released", err, s.source.saved, s.notices)
			}
		})
	}
}

func TestHangingGameTestIsRepaired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.add(0, "moon")
		f.advance()
		j := f.claim()
		s := newStudio(f, scriptedHost{})
		s.Sandbox = &passingRunner{hang: true}
		check(t, s.Run(t.Context(), j))
		if want := []string{"plan", "develop", "repair", "review"}; !slices.Equal(s.phases, want) {
			t.Fatal("no repair after a hanging test", s.phases)
		}
		check(t, f.Close())
	})
}

func TestRulesAcceptOrdinaryTypography(t *testing.T) {
	f := setup(t)
	for _, a := range []Action{
		{Kind: "rules", Project: f.project.ID, Value: " 한 손 조작… １～３명 "},
		{Kind: "room-rules", Value: " 한 손 조작… １～３명 "},
	} {
		a.Room = f.room.ID
		check(t, f.Apply(Owner, a, f.now))
	}
	p, err := f.Project(f.project.ID)
	check(t, err)
	r, err := f.Room(f.room.ID)
	check(t, err)
	if want := "한 손 조작... 1~3명"; p.Rules != want || r.Rules != want {
		t.Fatal("wrong stored rules", p.Rules, r.Rules)
	}
	for _, bad := range []string{"see https://example.invalid", "password:SUPERSECRET"} {
		if err := f.Apply(Owner, Action{Room: f.room.ID, Project: f.project.ID, Kind: "rules", Value: bad}, f.now); err != ErrInvalid {
			t.Fatal("private text accepted in rules", bad, err)
		}
	}
}

func TestSettingsFormKeepsLaterPause(t *testing.T) {
	f := setup(t)
	form := f.project
	check(t, f.Apply(Owner, Action{Room: f.room.ID, Project: f.project.ID, Kind: "pause"}, f.now))
	form.Limit = 11
	check(t, f.Configure(form, f.now))
	p, err := f.Project(f.project.ID)
	check(t, err)
	if !p.Paused || p.Limit != 11 {
		t.Fatal("saving an older form resumed the game", p.Paused, p.Limit)
	}
	check(t, f.Configure(NewProject(f.room.ID, "Sky"), f.now))
}
