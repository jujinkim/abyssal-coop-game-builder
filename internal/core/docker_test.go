package core

import (
	"context"
	"os"
	"strings"
	"testing"
)

type testRunner struct {
	IsolationProvider
	down bool
}

func (r *testRunner) Check(context.Context) error {
	if r.down {
		return ErrSandbox
	}
	return nil
}

type failedContainer struct {
	AgentProvider
	loseRunner bool
	runner     *testRunner
}

func (a failedContainer) Run(context.Context, Request, AgentHook) (Result, error) {
	a.runner.down = a.loseRunner
	return Result{}, ErrSandbox
}

type emptyCheckout struct {
	SourceProvider
	root string
}

func (s emptyCheckout) Checkout(context.Context, string, string) (string, error) {
	return os.MkdirTemp(s.root, "checkout-")
}

func TestRunnerOutageKeepsQueueAndWithdrawal(t *testing.T) {
	for _, tc := range []struct {
		name         string
		down, midRun bool
	}{
		{"before checkout", true, false},
		{"during development", false, true},
		{"invalid response on healthy Docker", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.add(0, "withdraw this")
			f.add(1, "first")
			f.advance()
			j := f.claim()
			r := &testRunner{down: tc.down}
			var notices []string
			engine := Engine{
				Store: f.Store, Sandbox: r, Source: emptyCheckout{root: f.dir},
				Defaults: AgentSettings{Provider: "fixture"},
				Agents:   map[string]AgentProvider{"fixture": failedContainer{loseRunner: tc.midRun, runner: r}},
				Broadcast: func(_ context.Context, _ Room, n Notice) error {
					notices = append(notices, n.Text)
					return nil
				},
			}
			err := engine.Run(t.Context(), j)
			history, e := f.History(f.project.ID, 0, 10)
			check(t, e)
			if len(history) != 1 {
				t.Fatal("expected one attempt")
			}
			if !tc.down && !tc.midRun {
				if err != ErrSandbox || len(notices) != 1 || history[0].State != "failed" || history[0].Code != "sandbox" {
					t.Fatal("healthy sandbox failure was incorrectly retried", err, history)
				}
				return
			}
			if err != ErrRunnerUnavailable || len(notices) != 0 || history[0].State != "queued" || history[0].Stage != "runner-wait" || history[0].Started != 0 {
				t.Fatal("outage consumed input or generated a false failure", err, history)
			}
			f.add(1, "second")
			c := f.advance()
			if c.Count != 1 {
				t.Fatal("collection stopped while waiting")
			}
			check(t, f.Consent(f.room, f.room.Links[0], "4251122", false, f.now))
			check(t, f.Close())
			f.Store, e = OpenStore(f.dir)
			check(t, e)
			check(t, f.Recovery(f.now))
			if other, e := f.Claim(f.now); e != nil || other.ID != 0 {
				t.Fatal("retried before recovery", other, e)
			}
			check(t, f.ResumeRunner())
			resumed := f.claim()
			got := f.ideas(resumed)
			if resumed.ID != j.ID || len(got) != 2 || got[0].Text != "first" || got[1].Text != "second" {
				t.Fatal("wrong batch after recovery", resumed, got)
			}
			check(t, f.Finish(resumed, Result{}, "", "", nil, f.now))
			if other, e := f.Claim(f.now); e != nil || other.ID != 0 {
				t.Fatal("repeated job")
			}
		})
	}
}

func TestCycleIncludesRunnerAdviceOnlyDuringOutage(t *testing.T) {
	h := Health{Agent: "sandbox", Docker: DockerOffline}
	for _, lang := range []string{"ko", "en"} {
		text := CycleNotice(Cycle{}, h, lang).Text
		if !strings.Contains(text, "docker info") || strings.Count(text, h.Docker.Alert(lang)) != 1 {
			t.Fatal("empty cycle needs one actionable reminder", text)
		}
	}
	if strings.Contains(CycleNotice(Cycle{}, Health{Docker: DockerReady}, "en").Text, "Docker") {
		t.Fatal("healthy collection included a Docker alert")
	}
}
