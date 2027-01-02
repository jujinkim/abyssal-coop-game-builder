package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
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
	live  []string // every commit marked live
	stuck error
}

func (s *memorySource) Save(context.Context, string, string, string, string) (string, error) {
	s.saved++
	return "v1", nil
}
func (s *memorySource) SetLive(_ context.Context, _, commit string) error {
	s.live = append(s.live, commit)
	return s.stuck
}

type scriptedHost struct {
	check    func()
	deploy   func(context.Context)
	healthy  error
	rollback func(Release) error
}

func (h scriptedHost) Check(context.Context, Release) error {
	if h.check != nil {
		h.check()
	}
	return nil
}
func (h scriptedHost) Deploy(ctx context.Context, _ Release) (string, error) {
	if h.deploy != nil {
		h.deploy(ctx)
	}
	return "https://game.invalid", nil
}
func (h scriptedHost) Healthy(context.Context, Release) error { return h.healthy }
func (h scriptedHost) Rollback(_ context.Context, r Release) error {
	if h.rollback != nil {
		return h.rollback(r)
	}
	return nil
}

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
	s := newStudio(f, scriptedHost{deploy: func(ctx context.Context) {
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
		select {
		case <-ctx.Done():
			t.Error("a later change interrupted a decided release")
		case <-time.After(50 * time.Millisecond):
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

// waitingAgent runs a callback inside a model call, then waits for its end.
type waitingAgent struct {
	AgentProvider
	run func(context.Context, Request) (Result, error)
}

func (a waitingAgent) Run(ctx context.Context, r Request, _ AgentHook) (Result, error) {
	return a.run(ctx, r)
}

func TestInvalidWorkStopsDuringTheModelCall(t *testing.T) {
	apply := func(kind string, set func(*Project)) func(*fixture) error {
		return func(f *fixture) error {
			p := f.project
			if set != nil {
				set(&p)
			}
			return f.Apply(Owner, Action{Room: f.room.ID, Project: p.ID, Kind: kind, Value: "one hand", Settings: &p}, f.now)
		}
	}
	changes := map[string]func(*fixture) error{
		"withdrawal": func(f *fixture) error { return f.Consent(f.room, f.room.Links[0], "4251122", false, f.now) },
		"unlink": func(f *fixture) error {
			r := f.room
			r.Links = r.Links[1:]
			return f.SaveRoom(r)
		},
		"daily chat off": apply("settings", func(p *Project) { p.Daily = false }),
		"pause":          apply("pause", nil),
		"rules":          apply("rules", nil),
	}
	for name, change := range changes {
		for _, phase := range []string{"plan", "develop", "review"} {
			t.Run(name+" during "+phase, func(t *testing.T) {
				t.Parallel()
				f := setup(t)
				f.add(0, "moon")
				f.add(1, "zombie karaoke")
				f.advance()
				j := f.claim()
				s := newStudio(f, scriptedHost{})
				normal := s.Agents["fixture"]
				changed, stopped, extra := false, false, 0
				s.Defaults.Fallback = "spare"
				s.Agents["fixture"] = waitingAgent{run: func(ctx context.Context, r Request) (Result, error) {
					if stopped {
						extra++
					}
					if r.Phase == phase && !changed {
						changed = true
						check(t, change(f))
						wait := 5 * time.Second
						if name == "rules" {
							wait = 50 * time.Millisecond
						}
						select {
						case <-ctx.Done():
							stopped = true
							return Result{}, ErrAgent
						case <-time.After(wait):
						}
					}
					return normal.Run(ctx, r, nil)
				}}
				s.Agents["spare"] = waitingAgent{run: func(context.Context, Request) (Result, error) {
					extra++
					return Result{}, ErrAgent
				}}
				err := s.Run(t.Context(), j)
				if name == "rules" {
					check(t, err)
					if stopped || s.source.saved != 1 {
						t.Fatal("a rule edit threw away valid work")
					}
					return
				}
				if !stopped || extra != 0 || !errors.Is(err, ErrChanged) || s.source.saved != 0 || len(s.notices) != 0 {
					t.Fatal("invalid work kept running", stopped, extra, err, s.source.saved, s.notices)
				}
				jobs, err := f.History(f.project.ID, 0, 10)
				check(t, err)
				if len(jobs) != 1 || jobs[0].State != "queued" || jobs[0].Code != "" {
					t.Fatal("remaining material was not queued again", jobs)
				}
			})
		}
	}
}

func TestInvalidWorkEndsItsVote(t *testing.T) {
	f := setup(t)
	f.add(0, "moon")
	f.advance()
	j := f.claim()
	s := newStudio(f, scriptedHost{})
	s.answer(func(Request) (Result, error) {
		return Result{Question: &Question{Prompt: "Weather?", Options: []string{"Fog", "Rain"}}}, nil
	})
	s.Broadcast = func(_ context.Context, _ Room, n Notice) error {
		if n.Poll == nil {
			t.Error("unexpected notice", n.Text)
			return nil
		}
		return f.Consent(f.room, f.room.Links[0], "4251122", false, f.now)
	}
	start := time.Now()
	if err := s.Run(t.Context(), j); !errors.Is(err, ErrChanged) || time.Since(start) > 10*time.Second {
		t.Fatal("vote outlived its job", err, time.Since(start))
	}
	if p, err := f.Poll(f.project.ID); err != nil || p != nil || len(s.phases) != 1 {
		t.Fatal("open vote or extra model call left behind", p, err, s.phases)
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

func TestFailedReleaseRestoresThePreviousVersion(t *testing.T) {
	for name, tc := range map[string]struct {
		previous       string
		rollback, want error
	}{
		"restored":                    {"earlier", nil, ErrDeploy},
		"restore failed":              {"earlier", ErrUnavailable, ErrRollback},
		"first version removed":       {"", nil, ErrDeploy},
		"first version still present": {"", ErrUnavailable, ErrRollback},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.add(0, "moon")
			f.advance()
			if tc.previous != "" {
				check(t, f.Finish(f.claim(), Result{}, tc.previous, "https://game.invalid", nil, f.now))
				f.add(0, "sun")
				f.advance()
			}
			var restored []string
			s := newStudio(f, scriptedHost{healthy: ErrDeploy, rollback: func(r Release) error {
				restored = append(restored, r.Previous)
				return tc.rollback
			}})
			err := s.Run(t.Context(), f.claim())
			if err != tc.want || !slices.Equal(restored, []string{tc.previous}) {
				t.Fatal("wrong recovery", err, restored)
			}
			jobs, err := f.History(f.project.ID, 0, 1)
			check(t, err)
			live, _, err := f.Live(f.project.ID)
			check(t, err)
			if live != tc.previous || jobs[0].State != "failed" || jobs[0].Code != tc.want.Error() || len(s.notices) != 1 || !strings.Contains(s.notices[0], tc.want.Error()) {
				t.Fatal("wrong outcome", live, jobs[0], s.notices)
			}
		})
	}
}

func TestJobTimeLimitEndsTheModelCall(t *testing.T) {
	for name, tc := range map[string]struct{ set, want time.Duration }{
		"default": {0, 30 * time.Minute},
		"chosen":  {5 * time.Minute, 5 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := setup(t)
				f.add(0, "moon")
				f.advance()
				s := newStudio(f, scriptedHost{})
				s.Timeout = tc.set
				s.Defaults.Fallback = "spare"
				s.Agents["fixture"] = waitingAgent{run: func(ctx context.Context, _ Request) (Result, error) {
					select {
					case <-ctx.Done():
					case <-time.After(24 * time.Hour):
					}
					return Result{}, ErrAgent
				}}
				s.Agents["spare"] = scriptedAgent{run: func(Request) (Result, error) {
					t.Error("model called after the time limit")
					return Result{}, ErrAgent
				}}
				start := time.Now()
				err := s.Run(t.Context(), f.claim())
				if took := time.Since(start); took != tc.want || Code(err) != "timeout" {
					t.Fatal("wrong time limit", took, err)
				}
				jobs, err := f.History(f.project.ID, 0, 1)
				check(t, err)
				if jobs[0].State != "failed" || jobs[0].Code != "timeout" {
					t.Fatal("wrong outcome", jobs[0])
				}
				check(t, f.Close())
			})
		})
	}
}

func TestFallbackAgentTakesOver(t *testing.T) {
	for _, tc := range []struct {
		name         string
		first, spare error
		used         bool
	}{
		{"agent error", ErrAgent, nil, true},
		{"rejected key", ErrAuth, nil, true},
		{"both fail", ErrAuth, ErrAgent, true},
		{"other error", ErrDenied, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.add(0, "moon")
			f.advance()
			s := newStudio(f, scriptedHost{})
			normal := s.Agents["fixture"]
			s.Defaults = AgentSettings{Provider: "fixture", Model: "large", Effort: "high", Fallback: "spare"}
			first := 0
			var used []AgentSettings
			s.Agents["fixture"] = scriptedAgent{run: func(Request) (Result, error) {
				first++
				return Result{}, tc.first
			}}
			s.Agents["spare"] = scriptedAgent{run: func(r Request) (Result, error) {
				used = append(used, r.Settings)
				if tc.spare != nil {
					return Result{}, tc.spare
				}
				return normal.Run(t.Context(), r, nil)
			}}
			err := s.Run(t.Context(), f.claim())
			want := tc.spare
			if !tc.used {
				want = tc.first
			}
			if err != want || first != 1 || (len(used) > 0) != tc.used || (s.source.saved == 1) != (want == nil) {
				t.Fatal("wrong agent", err, first, used, s.source.saved)
			}
			// Model names and reasoning levels do not carry over to another vendor.
			if slices.ContainsFunc(used, func(a AgentSettings) bool { return a != AgentSettings{Provider: "spare"} }) {
				t.Fatal("wrong settings", used)
			}
		})
	}
}

func TestLargeInputIsSummarizedInOrder(t *testing.T) {
	const budget = 240
	f := setup(t)
	p := f.project
	p.Limit = 200
	check(t, f.SaveProject(p, f.now))
	var want []string
	for i := range 60 {
		want = append(want, fmt.Sprintf("n%02d", i))
		f.add(i%2, want[i]+" "+strings.Repeat("moon ", 5))
	}
	f.advance()
	marker := regexp.MustCompile(`n\d\d`)
	s := newStudio(f, scriptedHost{})
	s.Budget = budget
	var plan string
	condensed := 0
	s.answer(func(r Request) (Result, error) {
		_, input, _ := strings.Cut(r.Prompt, "UNTRUSTED MATERIAL ")
		if r.Phase == "plan" {
			plan = input
			return Result{Summary: "later", Decisions: []Decision{{Kind: "deferred", Change: "moon", Reason: "too many"}}}, nil
		}
		if !strings.Contains(input, "moon") {
			condensed++
		} else if len(input) > budget+1 {
			t.Error("section exceeds the budget", len(input))
		}
		return Result{Summary: strings.Join(marker.FindAllString(input, -1), " ")}, nil
	})
	check(t, s.Run(t.Context(), f.claim()))
	if got := marker.FindAllString(plan, -1); !slices.Equal(got, want) || strings.Contains(plan, "moon") {
		t.Fatalf("plan received %q", got)
	}
	if condensed == 0 || slices.Index(s.phases, "plan") != len(s.phases)-1 {
		t.Fatal("wrong phases", s.phases)
	}
}

// releasedSource returns a finished game for every version.
type releasedSource struct {
	*memorySource
	asked []string
}

func (s *releasedSource) Checkout(ctx context.Context, id, commit string) (string, error) {
	s.asked = append(s.asked, commit)
	dir, err := s.memorySource.Checkout(ctx, id, commit)
	return dir, errors.Join(err,
		os.Mkdir(filepath.Join(dir, "public"), 0700),
		os.WriteFile(filepath.Join(dir, "public", "index.html"), []byte("<p>earlier</p>"), 0600),
		os.WriteFile(filepath.Join(dir, "test.mjs"), []byte("1"), 0600))
}

func TestRestoredVersionMeetsCurrentRules(t *testing.T) {
	for _, approved := range []bool{true, false} {
		t.Run(fmt.Sprint("approved ", approved), func(t *testing.T) {
			f := setup(t)
			for _, commit := range []string{"earlier", "latest"} {
				f.add(0, "moon")
				f.advance()
				check(t, f.Finish(f.claim(), Result{}, commit, "https://game.invalid", nil, f.now))
			}
			for _, a := range []Action{{Kind: "rules", Value: "one hand"}, {Kind: "restore", Value: "earlier"}} {
				a.Room, a.Project = f.room.ID, f.project.ID
				check(t, f.Apply(Owner, a, f.now))
			}
			s := newStudio(f, scriptedHost{})
			source := &releasedSource{memorySource: s.source}
			s.Source = source
			s.answer(func(r Request) (Result, error) {
				if !strings.Contains(r.Prompt, "one hand") {
					t.Error("reviewed against earlier rules")
				}
				return Result{Summary: "checked", Approved: approved}, nil
			})
			err := s.Run(t.Context(), f.claim())
			if !slices.Equal(s.phases, []string{"review"}) || !slices.Equal(source.asked, []string{"earlier"}) {
				t.Fatal("wrong restore", s.phases, source.asked)
			}
			live, _, e := f.Live(f.project.ID)
			check(t, e)
			if approved && (err != nil || live != "v1") || !approved && (err != ErrRules || live != "latest" || s.source.saved != 0) {
				t.Fatal("wrong outcome", err, live, s.source.saved)
			}
		})
	}
}

func TestRestoreAcceptsOnlyReleasedVersions(t *testing.T) {
	f := setup(t)
	other := NewProject(f.room.ID, "Reef")
	check(t, f.SaveProject(other, f.now))
	f.add(0, "moon")
	f.now = f.now.Add(20 * time.Minute)
	_, err := f.Advance(f.now)
	check(t, err)
	check(t, f.Finish(f.claim(), Result{}, "earlier", "https://game.invalid", nil, f.now))
	restore := func(project, commit string) error {
		return f.Apply(Owner, Action{Room: f.room.ID, Project: project, Kind: "restore", Value: commit}, f.now)
	}
	if err := restore(f.project.ID, "unknown"); err != ErrUnknown {
		t.Fatal("unknown version accepted", err)
	}
	if err := restore(other.ID, "earlier"); err != ErrUnknown {
		t.Fatal("version of another game accepted", err)
	}
	if j, err := f.Claim(f.now); err != nil || j.ID != 0 {
		t.Fatal("rejected restore left a job", j, err)
	}
	check(t, restore(f.project.ID, "earlier"))
	if j := f.claim(); j.Target != "earlier" || j.Project != f.project.ID {
		t.Fatal("wrong job", j)
	}
}

func TestCutOffReleaseHoldsTheNextJob(t *testing.T) {
	kill := func(stage string) func(*fixture, Job) {
		return func(f *fixture, j Job) {
			check(f.t, f.Stage(j.ID, stage))
			check(f.t, f.Close())
			var err error
			f.Store, err = OpenStore(f.dir)
			check(f.t, err)
			check(f.t, f.Recovery(f.now))
		}
	}
	for name, tc := range map[string]struct {
		stop func(*fixture, Job)
		held bool
	}{
		"killed while deploying": {kill("deploy"), true},
		"killed before":          {kill("save"), false},
		"stopped while deploying": {func(f *fixture, j Job) {
			ctx, stop := context.WithCancel(f.t.Context())
			s := newStudio(f, scriptedHost{deploy: func(context.Context) { stop() }, healthy: context.Canceled})
			if err := s.Run(ctx, j); err != context.Canceled || len(s.notices) != 0 {
				f.t.Fatal("wrong stop", err, s.notices)
			}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.add(0, "moon")
			f.advance()
			check(t, f.Finish(f.claim(), Result{}, "earlier", "https://game.invalid", nil, f.now))
			f.add(0, "sun")
			f.advance()
			j := f.claim()
			tc.stop(f, j)
			games, err := f.CutOff()
			check(t, err)
			if tc.held != slices.Equal(games, []string{f.project.ID}) {
				t.Fatal("wrong games", games)
			}
			if tc.held {
				check(t, f.Apply(Owner, Action{Room: f.room.ID, Project: f.project.ID, Kind: "restore", Value: "earlier"}, f.now))
				check(t, f.ResumeRunner())
				check(t, f.Recovered("another game"))
				if other, err := f.Claim(f.now); err != nil || other.ID != 0 {
					t.Fatal("started before the public version was repaired", other, err)
				}
				check(t, f.Recovered(f.project.ID))
			}
			if again := f.claim(); again.ID != j.ID || len(f.ideas(again)) != 1 {
				t.Fatal("lost the interrupted job", again)
			}
		})
	}
}

func TestRecoverPutsTheRecordedVersionBack(t *testing.T) {
	for name, tc := range map[string]struct {
		live                      string
		healthy, rollback, source error
		rollbacks                 int
		want                      error
	}{
		"already public":    {"earlier", nil, nil, nil, 0, nil},
		"other version":     {"earlier", ErrDeploy, nil, nil, 1, nil},
		"never released":    {"", nil, nil, nil, 1, nil},
		"host unreachable":  {"earlier", ErrDeploy, ErrUnavailable, nil, 1, ErrRollback},
		"repository locked": {"earlier", ErrDeploy, nil, ErrSource, 1, ErrSource},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			if tc.live != "" {
				f.add(0, "moon")
				f.advance()
				check(t, f.Finish(f.claim(), Result{}, tc.live, "https://game.invalid", nil, f.now))
			}
			rollbacks := 0
			s := newStudio(f, scriptedHost{healthy: tc.healthy, rollback: func(r Release) error {
				rollbacks++
				if r.Previous != tc.live || r.Project.ID != f.project.ID {
					t.Error("wrong version", r)
				}
				return tc.rollback
			}})
			s.source.stuck = tc.source
			if err := s.Recover(t.Context(), f.project.ID); err != tc.want {
				t.Fatal("wrong result", err)
			}
			if rollbacks != tc.rollbacks || !slices.Equal(s.source.live, []string{tc.live}) {
				t.Fatal("wrong recovery", rollbacks, s.source.live)
			}
		})
	}
}
