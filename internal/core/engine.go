package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

type Engine struct {
	Store     *Store
	Agents    map[string]AgentProvider
	Defaults  AgentSettings
	Sandbox   IsolationProvider
	Source    SourceProvider
	Deploy    map[string]DeploymentProvider
	Broadcast Broadcast
	Deny      []string
	Timeout   time.Duration
	// Budget is a conservative input byte budget after fixed instructions.
	Budget int
}
type run struct {
	*Engine
	j    Job
	p    Project
	r    Room
	dir  string
	cfg  AgentSettings
	used int
	// settled means Finish stored or requeued the job. Another worker may own
	// it from then on, so this run must not touch its state again.
	settled bool
	// sealed means the release is decided. Later changes apply to the next one.
	sealed bool
}

func (e *Engine) agentSettings(p Project) AgentSettings {
	cfg := p.Agent
	if cfg.Provider == "" {
		cfg.Provider = e.Defaults.Provider
	}
	if cfg.Provider == e.Defaults.Provider {
		if cfg.Model == "" {
			cfg.Model = e.Defaults.Model
		}
		if cfg.Effort == "" {
			cfg.Effort = e.Defaults.Effort
		}
	}
	if cfg.Fallback == "" {
		cfg.Fallback = e.Defaults.Fallback
	}
	return cfg
}
func (x *run) hook(ctx context.Context, ev Event) (int, error) {
	switch ev.Kind {
	case "usage":
		x.used += max(0, ev.Tokens)
	case "choice":
		if ev.Question == nil || !ev.Question.Valid() || HasSecret(encode(ev.Question), x.Deny) {
			return 0, ErrInvalid
		}
		return x.Store.Ask(ctx, x.j, x.r, x.p.Name, *ev.Question, x.Broadcast), ctx.Err()
	}
	return 0, nil
}
func (x *run) ask(ctx context.Context, phase string, data any) (Result, error) {
	if !x.Store.Active(x.j.ID) {
		return Result{}, ErrChanged
	}
	if err := x.Store.Stage(x.j.ID, phase); err != nil {
		return Result{}, err
	}
	prompt := makePrompt(instructions(x.r, x.p), phase, data)
	if HasSecret([]byte(prompt), x.Deny) {
		return Result{}, ErrDenied
	}
	for {
		provider := x.Agents[x.cfg.Provider]
		if provider == nil {
			return Result{}, ErrAgent
		}
		res, err := provider.Run(ctx, Request{Workspace: x.dir, Phase: phase, Prompt: prompt, Settings: x.cfg}, x.hook)
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		if err == nil {
			res, err = safeResult(res, x.Deny)
			if res.Question != nil && phase != "plan" {
				return Result{}, ErrAgent
			}
		}
		if err == nil {
			return res, nil
		}
		if x.cfg.Fallback == "" || x.cfg.Fallback == x.cfg.Provider || !(errors.Is(err, ErrAgent) || errors.Is(err, ErrAuth)) {
			return Result{}, err
		}
		// A model name or reasoning level from one vendor is not portable.
		x.cfg = AgentSettings{Provider: x.cfg.Fallback}
	}
}
func (x *run) plan(ctx context.Context) (Result, error) {
	budget := x.Budget
	if budget <= 0 {
		budget = 48000
	}
	var first []Idea
	var sections []string
	summarize := func(input any) error {
		res, err := x.ask(ctx, "analyze", input)
		if err != nil {
			return err
		}
		sections = append(sections, res.Summary)
		return nil
	}
	err := x.Store.Ideas(ctx, x.j, budget, func(chunk []Idea) error {
		if first == nil && len(sections) == 0 {
			first = chunk
			return nil
		}
		if first != nil {
			if err := summarize(first); err != nil {
				return err
			}
			first = nil
		}
		if len(encode(sections)) > budget/2 {
			previous := sections
			sections = nil
			if err := summarize(previous); err != nil {
				return err
			}
		}
		return summarize(chunk)
	})
	if err != nil {
		return Result{}, err
	}
	if len(first) == 0 && len(sections) == 0 {
		return Result{}, ErrChanged
	}
	input := map[string]any{"orderedIdeas": first, "orderedSections": sections}
	var choices []string
	for i := 0; i < 8; i++ {
		res, err := x.ask(ctx, "plan", input)
		if err != nil || res.Question == nil {
			return res, err
		}
		q := res.Question
		idx, err := x.hook(ctx, Event{Kind: "choice", Question: q})
		if err != nil {
			return Result{}, err
		}
		choices = append(choices, q.Prompt+" → "+q.Options[idx])
		input["choices"] = choices
		if i >= 2 {
			input["instruction"] = "No more questions. Use recommended defaults and finalize."
		}
	}
	return Result{}, ErrAgent
}
func (x *run) verify(ctx context.Context) error {
	if err := x.Store.Stage(x.j.ID, "test"); err != nil {
		return err
	}
	if err := Inspect(x.dir, x.Deny, false); err != nil {
		return err
	}
	test, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err := x.Sandbox.Execute(test, Process{Program: "node", Args: []string{"/opt/acogb/verify.mjs"}, Dir: x.dir}, io.Discard)
	if test.Err() != nil && ctx.Err() == nil {
		return ErrBuild // A hanging test is a defect the agent can repair.
	}
	if err != nil {
		return err
	}
	return Inspect(x.dir, x.Deny, true)
}
func (x *run) load() error {
	s := x.Store
	p, err := s.Project(x.j.Project)
	if err != nil {
		return err
	}
	if !s.Active(x.j.ID) {
		return ErrChanged
	}
	r, err := s.Room(p.Room)
	if err != nil {
		return err
	}
	x.r = r
	x.p = p
	return nil
}

// work prepares a release under ctx, which ends when the job loses its material.
// The release itself runs under deploy and always completes or rolls back.
func (x *run) work(ctx, deploy context.Context) (Result, error) {
	if err := x.load(); err != nil {
		return Result{}, err
	}
	x.cfg = x.agentSettings(x.p)
	if err := x.Sandbox.Check(ctx); err != nil {
		return Result{}, ErrRunnerUnavailable
	}
	previous, _, err := x.Store.Live(x.p.ID)
	if err != nil {
		return Result{}, err
	}
	base := previous
	if x.j.Target != "" {
		base = x.j.Target
	}
	dir, err := x.Source.Checkout(ctx, x.p.ID, base)
	if err != nil {
		return Result{}, ErrSource
	}
	x.dir = dir
	defer os.RemoveAll(dir)
	if err = Inspect(dir, x.Deny, false); err != nil {
		return Result{}, err
	}
	var plan, done Result
	if x.j.Target == "" {
		plan, err = x.plan(ctx)
		if err != nil {
			return Result{}, err
		}
		if !plan.Approved {
			for _, d := range plan.Decisions {
				if d.Kind != "discarded" && d.Kind != "deferred" {
					return Result{}, ErrAgent
				}
			}
			if len(plan.Decisions) == 0 {
				return Result{}, ErrAgent
			}
			plan.Tokens = x.used
			return plan, x.finish(plan, "", "", nil)
		}
	} else {
		plan = Result{Summary: Local(x.r.Language, "이전 버전 복원", "Restore a previous version"), Approved: true}
	}
	feedback := ""
	for attempt := 0; attempt < 3; attempt++ {
		if err = x.load(); err != nil {
			return Result{}, err
		}
		if x.j.Target == "" {
			phase := "develop"
			if attempt > 0 {
				phase = "repair"
			}
			done, err = x.ask(ctx, phase, map[string]any{"plan": plan, "feedback": feedback})
			if err != nil {
				return Result{}, err
			}
			done = decisions(plan, done)
		} else {
			done = plan
		}
		if err = x.verify(ctx); err != nil {
			if !errors.Is(err, ErrBuild) || x.j.Target != "" {
				return Result{}, err
			}
			feedback = "Build, test.mjs, browser script syntax or artifact checks failed or ran for over 2 minutes. Run the local commands, inspect the failure and repair the candidate."
			continue
		}
		for {
			if err = x.load(); err != nil {
				return Result{}, err
			}
			review, reviewErr := x.ask(ctx, "review", map[string]any{"plan": plan, "report": done})
			if reviewErr != nil {
				return Result{}, reviewErr
			}
			if !review.Approved || !done.Approved {
				if x.j.Target != "" {
					return Result{}, ErrRules
				}
				feedback = "Review failed. " + review.Summary
				err = ErrRules
				break
			}
			d := x.Deploy[x.p.Hosting]
			if d == nil {
				return Result{}, ErrDeploy
			}
			release := Release{Project: x.p, Path: dir, Previous: previous}
			if err = d.Check(ctx, release); err != nil {
				if errors.Is(err, ErrBuild) && x.j.Target == "" {
					feedback = "Deployment preflight failed. Check the fixed environment and file limits."
					break
				}
				return Result{}, ErrDeploy
			}
			done.Tokens = x.used
			// Review may take minutes. A rule edit before this point requires a
			// fresh review, even after successful tests.
			sealed, sealErr := x.Store.Seal(x.j, x.r, x.p)
			if sealErr != nil {
				return Result{}, sealErr
			}
			if !sealed {
				continue
			}
			x.sealed = true
			return done, x.promote(deploy, d, release, done)
		}
	}
	if err == nil {
		err = ErrBuild
	}
	return Result{}, err
}
func (x *run) finish(result Result, commit, url string, cause error) error {
	err := x.Store.Finish(x.j, result, commit, url, cause, time.Now())
	x.settled = err == nil || errors.Is(err, ErrChanged)
	return err
}
func (x *run) promote(ctx context.Context, d DeploymentProvider, rel Release, res Result) error {
	commit, err := x.Source.Save(ctx, x.p.ID, x.dir, rel.Previous, res.Summary)
	if err != nil {
		return ErrSource
	}
	rel.Commit = commit
	if err = x.Store.Stage(x.j.ID, "deploy"); err != nil {
		return err
	}
	rel.URL, err = d.Deploy(ctx, rel)
	if err == nil {
		err = d.Healthy(ctx, rel)
	}
	moved := false
	if err == nil {
		err = x.Source.SetLive(ctx, x.p.ID, commit)
		moved = err == nil
	}
	if err == nil {
		err = x.finish(res, commit, rel.URL, nil)
	}
	if err != nil {
		recovery, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var reset error
		if moved {
			reset = x.Source.SetLive(recovery, x.p.ID, rel.Previous)
		}
		if rollback := d.Rollback(recovery, rel); rollback != nil || reset != nil {
			return ErrRollback
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrSource) {
			return ErrSource
		}
		return ErrDeploy
	}
	return nil
}

// Recover puts the recorded version of a game back in public after the server
// stopped in the middle of a release. A game without one goes offline.
func (e *Engine) Recover(ctx context.Context, pid string) error {
	p, err := e.Store.Project(pid)
	if err != nil {
		return err
	}
	live, url, err := e.Store.Live(pid)
	if err != nil {
		return err
	}
	d := e.Deploy[p.Hosting]
	if d == nil {
		return ErrDeploy
	}
	ctx, end := context.WithTimeout(ctx, 3*time.Minute)
	defer end()
	reset := e.Source.SetLive(ctx, pid, live)
	rel := Release{Project: p, Commit: live, Previous: live, URL: url}
	if live == "" || d.Healthy(ctx, rel) != nil {
		if d.Rollback(ctx, rel) != nil {
			return ErrRollback
		}
	}
	if reset != nil {
		return ErrSource
	}
	return nil
}
func (e *Engine) Run(ctx context.Context, j Job) error {
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	job, end := context.WithTimeout(ctx, timeout)
	defer end()
	x := run{Engine: e, j: j}
	active, stop := e.Store.Watch(job, j.ID)
	res, err := x.work(active, job)
	stop()
	if err != nil && !x.sealed && context.Cause(active) == ErrChanged {
		err = ErrChanged
	}
	if err != nil && !x.settled {
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if errors.Is(err, ErrSandbox) && e.Sandbox.Check(ctx) != nil {
			// The engine may disappear during a container run. Do not retry
			// malformed container output or a bad build on a healthy host.
			err = ErrRunnerUnavailable
		}
		if fin := x.finish(Result{}, "", "", err); fin != nil {
			return fin
		}
	}
	if errors.Is(err, ErrChanged) || errors.Is(err, ErrRunnerUnavailable) || errors.Is(err, context.Canceled) || x.r.ID == "" {
		return err
	}
	lang := x.r.Language
	msg := "[" + x.p.Name + "] "
	if err != nil {
		msg += Local(lang, "개발 실패", "Build failed") + " · " + Code(err)
	} else {
		msg += Truncate(res.Summary, 400)
		commit, url, _ := e.Store.Live(x.p.ID)
		if url != "" {
			msg += "\n" + url
		}
		if x.p.Backup != "" && commit != "" && res.Approved {
			if backupErr := e.Source.Backup(job, x.p, commit); backupErr != nil {
				msg += "\n" + Local(lang, "비공개 백업 실패", "Private backup failed")
			}
		}
	}
	// A chat may have been unlinked since the job read its room.
	if room, gone := e.Store.Room(x.r.ID); gone == nil && e.Broadcast != nil {
		for _, notice := range notices(msg, x.p.Name, res) {
			_ = e.Broadcast(ctx, room, notice)
		}
	}
	return err
}

func HealthLabel(status, lang string) string {
	if status == Bridge {
		return Local(lang, "외부 봇 연결 대기", "Waiting for external bot")
	}
	if status == "waiting" {
		return Local(lang, "게임 시작 대기", "Waiting for first game")
	}
	if status == "" {
		return Local(lang, "확인 전", "Not checked")
	}
	if lang != "ko" {
		return status
	}
	labels := map[string]string{"ok": "정상", "unconfigured": "설정 필요", "sandbox": "격리 환경 오류", "auth": "인증 실패", "heartbeat": "상태 전송 실패", "source": "Git 오류", "unavailable": "연결 실패", "wrangler-missing": "Wrangler 설치 필요", "discord": "Discord 연결 실패", "telegram": "Telegram 연결 실패"}
	if text := labels[status]; text != "" {
		return text
	}
	return status
}

func CycleNotice(c Cycle, h Health, lang string) Notice {
	percent := func(v *int) string {
		if v == nil {
			return Local(lang, "확인 불가", "Unknown")
		}
		return fmt.Sprintf("%d%%", *v)
	}
	phase := Local(lang, "대화 없음", "No new messages")
	if c.Count > 0 {
		phase = Local(lang, "개발 대기열에 추가했습니다.", "Queued for development.")
	}
	format := Local(lang, "🌊 %s · %d번째 수집\n대화 %d개 · 이미지 %d개\n%s\n\nPC  CPU %s · RAM %s\n에이전트  %s · 배포  %s · 연결  %s\n다음 수집 %s", "🌊 %s · Collection %d\n%d messages · %d images\n%s\n\nPC  CPU %s · RAM %s\nAgent  %s · Deploy  %s · Chat  %s\nNext %s")
	text := fmt.Sprintf(format, c.Project.Name, c.Number, c.Count, c.Images, phase, percent(h.CPU), percent(h.RAM), HealthLabel(h.Agent, lang), HealthLabel(h.Deployment, lang), HealthLabel(h.Chat, lang), time.Unix(c.Next, 0).Local().Format("15:04 MST"))
	if h.Docker.Blocked() {
		text += "\n\n" + h.Docker.Alert(lang)
	}
	return Notice{Text: text}
}
