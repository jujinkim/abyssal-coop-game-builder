package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/ship"
)

func discordRoom(t *testing.T, a *App) (core.Room, core.Link) {
	t.Helper()
	link := core.Link{Platform: core.Discord, Channel: "1738844", Guild: "9090"}
	r := core.Room{ID: core.ID(), Name: "Ocean", Language: "en", Links: []core.Link{link}}
	must(t, a.Store.SaveRoom(r))
	return r, link
}

func TestGamesAreCheckedTogether(t *testing.T) {
	a := setup(t)
	r, link := discordRoom(t, a)
	commit := strings.Repeat("a", 40)
	const count = 3
	now := time.Now()
	past := now.Add(-3 * time.Hour)
	must(t, a.Store.Consent(r, link, "53212", true, past))
	for i := range count {
		p := core.NewProject(r.ID, fmt.Sprintf("Reef%d", i))
		p.Hosting, p.Host, p.Port = core.Tunnel, fmt.Sprintf("reef%d.example.com", i), 41200+i
		must(t, a.Store.SaveProject(p, past))
		_, err := a.Store.Collect(t.Context(), core.Incoming{Link: link, ID: core.ID(), Author: "53212", At: past, Text: "[" + p.Name + "] Blue reef"}, past)
		must(t, err)
	}
	_, err := a.Store.Advance(now)
	must(t, err)
	for range count {
		j, err := a.Store.Claim(now)
		must(t, err)
		if j.ID == 0 {
			t.Fatal("missing fixture job")
		}
		must(t, a.Store.Finish(j, core.Result{Summary: "Released"}, commit, "https://"+j.Project+".example.com", nil, now))
	}
	// Answer only once every game has been asked.
	arrived := make(chan struct{}, count)
	all := make(chan struct{})
	go func() {
		for range count {
			<-arrived
		}
		close(all)
	}()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = fakeCloud(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/__acogb/status" {
			return nil, io.EOF
		}
		arrived <- struct{}{}
		select {
		case <-all:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(commit)), Header: http.Header{}}, nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
	if h := a.Health(t.Context()); h.Deployment != "ok" {
		t.Fatal("games were checked one at a time", h.Deployment)
	}
}

func TestCloudAccountCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	account := strings.Repeat("0a", 16)
	good := `echo '{"accounts":[{"id":"` + account + `","name":"Fixture"}]}'`
	wrangler := func(answer string) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(bin, "wrangler"), []byte("#!/bin/sh\necho x >> '"+calls+"'\n"+answer+"\n"), 0700))
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+path)
	a := setup(t)
	c := a.Config()
	c.Account = account
	c.Secrets["cloudflare"] = "synthetic-token"
	must(t, a.persist(c))
	asked, status, answer := 0, 0, ""
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = fakeCloud(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.cloudflare.com" {
			return nil, io.EOF
		}
		asked++
		want := ""
		if token := c.Secrets["cloudflare"]; token != "" {
			want = "Bearer " + token
		}
		if r.URL.String() != "https://api.cloudflare.com/client/v4/accounts" || r.Header.Get("Authorization") != want {
			t.Error("unexpected request to Cloudflare")
		}
		if status == 0 {
			return nil, io.EOF
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(answer)), Header: http.Header{}}, nil
	})
	expect := func(want error, total int) {
		t.Helper()
		got := a.accountCheck(t.Context(), c)
		data, err := os.ReadFile(calls)
		must(t, err)
		if n := strings.Count(string(data), "x"); got != want || n != total {
			t.Fatalf("result %v after %d calls, expected %v after %d", got, n, want, total)
		}
	}

	wrangler(good)
	expect(nil, 1)
	expect(nil, 1)
	c.Secrets["cloudflare"] = "another-token"
	expect(nil, 2)
	a.accountAt = time.Now().Add(-11 * time.Minute)
	if asked != 0 {
		t.Fatal("asked Cloudflare about a working login")
	}
	wrangler("exit 1")
	expect(core.ErrUnavailable, 3)
	expect(core.ErrUnavailable, 4)
	wrangler(good)
	expect(nil, 5)
	c.Secrets["cloudflare"] = "synthetic-token"
	a.checkHealth(t.Context(), true)
	expect(nil, 6)

	list := `{"result":[{"id":"` + account + `"}]}`
	for _, v := range []struct {
		name, wrangler, token string
		status                int
		answer                string
		want                  error
	}{
		{"offline", "exit 1", "token", 0, "", core.ErrUnavailable},
		{"expired login while offline", `echo '{"loggedIn":false}'; exit 1`, "", 0, "", core.ErrUnavailable},
		{"no login", `echo '{"loggedIn":false}'; exit 1`, "", 403, "{}", core.ErrAuth},
		{"rejected token", "exit 1", "token", 401, "{}", core.ErrAuth},
		{"malformed token", "exit 1", "token", 400, "{}", core.ErrAuth},
		{"token without accounts", "exit 1", "token", 200, `{"result":[]}`, core.ErrAuth},
		{"working token", "exit 1", "token", 200, list, core.ErrUnavailable},
		{"rate limit", "exit 1", "token", 429, "{}", core.ErrUnavailable},
		{"outage", "exit 1", "token", 503, "<html>", core.ErrUnavailable},
		{"other account", `echo '{"accounts":[{"id":"other"}]}'`, "token", 0, "", core.ErrAuth},
		{"no account", `echo '{"accounts":[]}'`, "token", 0, "", core.ErrAuth},
	} {
		wrangler(v.wrangler)
		a.accountKey, c.Secrets["cloudflare"], status, answer = "", v.token, v.status, v.answer
		if got := a.accountCheck(t.Context(), c); got != v.want {
			t.Errorf("%s: got %v, want %v", v.name, got, v.want)
		}
	}

	r, _ := discordRoom(t, a)
	must(t, a.Store.SaveProject(core.NewProject(r.ID, "Reef"), time.Now()))
	c = a.Config()
	wrangler("exit 1")
	status = 0
	if h := a.Health(t.Context()); h.Deployment != "unavailable" {
		t.Error("lost connection shown as", h.Deployment)
	}
	status = 403
	if h := a.Health(t.Context()); h.Deployment != "auth" {
		t.Error("rejected login shown as", h.Deployment)
	}
	if _, err := a.Provision(t.Context()); err != core.ErrAuth {
		t.Error("setup hid a rejected login", err)
	}
	t.Setenv("PATH", t.TempDir())
	if h := a.Health(t.Context()); h.Deployment != "wrangler-missing" {
		t.Error("missing Wrangler shown as", h.Deployment)
	}
}

func TestSlowSetupBlocksNeitherSettingsNorHeartbeat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\n build) : > '" + bin + "/building'; while [ -f '" + bin + "/building' ] && [ ! -f '" + bin + "/finish' ]; do sleep 0.02; done ;;\n image) echo linux ;;\nesac\n"
	must(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := setup(t)
	l := &Local{App: a, Host: "127.0.0.1:41234", Token: core.ID()}
	post := func(path string, data any) chan int {
		done := make(chan int, 1)
		go func() {
			req := httptest.NewRequest("POST", "http://"+l.Host+"/api/"+path, strings.NewReader(stringJSON(data)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "http://"+l.Host)
			req.AddCookie(&http.Cookie{Name: "acogb", Value: l.Token})
			out := httptest.NewRecorder()
			l.ServeHTTP(out, req)
			done <- out.Code
		}()
		return done
	}
	within := func(done chan int, reason string) {
		t.Helper()
		select {
		case code := <-done:
			if code != 200 {
				t.Fatal(reason, code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal(reason)
		}
	}
	building := post("prepare", struct{}{})
	release := func() { _ = os.WriteFile(filepath.Join(bin, "finish"), nil, 0600) }
	defer release()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(bin, "building")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("image build did not start")
		}
	}
	set := a.Config().Settings
	set.Step = 3
	within(post("config", map[string]any{"settings": set}), "settings blocked by an image build")
	select {
	case <-building:
		t.Fatal("image build ended early")
	default:
	}
	release()
	within(building, "image build failed")

	// Cloud setup changes settings, so it still holds the lock.
	c := a.Config()
	c.Dashboard = "https://acogb-dash-" + a.Instance + ".example.workers.dev"
	must(t, a.persist(c))
	mockSync(t, a, func(string) string {
		return stringJSON(map[string]any{"actions": []any{core.Action{ID: core.ID(), Room: core.ID(), Kind: "pause"}}})
	})
	sync := func() []string {
		t.Helper()
		ctx, end := context.WithTimeout(t.Context(), 5*time.Second)
		defer end()
		done := make(chan []string, 1)
		go func() {
			ack, _ := a.syncCloud(ctx, c, nil)
			done <- ack
		}()
		select {
		case ack := <-done:
			return ack
		case <-ctx.Done():
			t.Fatal("heartbeat blocked by cloud setup")
			return nil
		}
	}
	a.writes.Lock()
	ack := sync()
	a.writes.Unlock()
	if len(ack) != 0 {
		t.Fatal("acknowledged a command that never ran")
	}
	if len(sync()) != 1 {
		t.Fatal("repeated command not accepted")
	}
}

func TestHostRunsNoMoreJobsThanAllowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	bin := t.TempDir()
	data := []byte(`{"version":1,"type":"result","result":{"summary":"Later","decisions":[{"kind":"deferred","change":"fixture","reason":"test"}]}}`)
	script := `#!/bin/sh
case "$1" in
  image) echo linux ;;
  run)
    IFS= read -r ignored || exit 1
    while [ -d '` + bin + `' ] && [ ! -f '` + bin + `/finish' ]; do sleep 0.02; done
    printf '%s\n' '` + stringJSON(map[string]any{"kind": "stdout", "data": data}) + `' '{"kind":"exit","code":0}' ;;
esac
`
	must(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := setup(t)
	c := a.Config()
	c.Enabled, c.Concurrent, c.Minutes = true, 2, 7
	c.Default.Provider, c.RunnerImage = "fixture", "acogb-fixture:local"
	must(t, a.persist(c))
	r, link := discordRoom(t, a)
	past := time.Now().Add(-21 * time.Minute)
	must(t, a.Store.Consent(r, link, "53212", true, past))
	var games []core.Project
	for i := range 3 {
		p := core.NewProject(r.ID, fmt.Sprintf("Reef%d", i))
		must(t, a.Store.SaveProject(p, past))
		_, err := a.Store.Collect(t.Context(), core.Incoming{Link: link, ID: core.ID(), Author: "53212", At: past, Text: "[" + p.Name + "] Blue reef"}, past)
		must(t, err)
		games = append(games, p)
	}
	if limit := a.engine(c, nil, games[0]).Timeout; limit != 7*time.Minute {
		t.Fatal("time limit setting ignored", limit)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() { stop(); must(t, <-done) }()
	count := func(state string) (n int) {
		for _, p := range games {
			jobs, err := a.Store.History(p.ID, 0, 1)
			must(t, err)
			if len(jobs) == 1 && jobs[0].State == state {
				n++
			}
		}
		return n
	}
	wait := func(state string, n int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); count(state) != n; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%d jobs are %s, want %d", count(state), state, n)
			}
		}
	}
	wait("running", 2)
	time.Sleep(200 * time.Millisecond)
	if count("running") != 2 || count("queued") != 1 {
		t.Fatal("job limit ignored", count("running"), count("queued"))
	}
	must(t, os.WriteFile(filepath.Join(bin, "finish"), nil, 0600))
	wait("success", 3)
}

func TestCutOffReleaseIsRepairedAfterRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	const deploy = "deploy --config wrangler.jsonc --no-bundle"
	for name, tc := range map[string]struct {
		released, replaced, outage bool
		calls                      []string
		min, max                   time.Duration
	}{
		"new version is public":  {released: true, replaced: true, calls: []string{deploy}, min: 30 * time.Second, max: 2 * time.Minute},
		"new version never came": {released: true, min: 30 * time.Second, max: 40 * time.Second},
		"first version":          {calls: []string{"delete --config wrangler.jsonc --force"}, min: 30 * time.Second, max: 40 * time.Second},
		"lasting outage":         {released: true, replaced: true, outage: true, calls: slices.Repeat([]string{deploy}, 7), min: time.Hour, max: 75 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			calls, public := filepath.Join(bin, "calls"), filepath.Join(bin, "public")
			script := "#!/bin/sh\n[ \"$1\" = whoami ] && exit 1\necho \"$@\" >> '" + calls + "'\n"
			if tc.outage {
				script += "exit 1\n"
			} else {
				script += "[ \"$1\" = deploy ] || exit 0\ncp index.mjs '" + public + "'\n" +
					`sed -n 's/.*"name":"\(acogb-game-[^"]*\)".*/https:\/\/\1.fixture.workers.dev/p' wrangler.jsonc` + "\n"
			}
			must(t, os.WriteFile(filepath.Join(bin, "wrangler"), []byte(script), 0700))
			must(t, os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0700))
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			old := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = old })
			synctest.Test(t, func(t *testing.T) {
				a := setup(t)
				c := a.Config()
				c.Enabled, c.Account = true, strings.Repeat("0a", 16)
				must(t, a.persist(c))
				r, link := discordRoom(t, a)
				p := core.NewProject(r.ID, "Reef")
				now := time.Now()
				must(t, a.Store.SaveProject(p, now))
				must(t, a.Store.Consent(r, link, "53212", true, now))
				claim := func() core.Job {
					t.Helper()
					j, err := a.Store.Claim(now)
					must(t, err)
					return j
				}
				next := func() core.Job {
					t.Helper()
					now = now.Add(time.Second)
					_, err := a.Store.Collect(t.Context(), core.Incoming{Link: link, ID: core.ID(), Author: "53212", At: now, Text: "Blue reef"}, now)
					must(t, err)
					now = now.Add(3 * time.Hour)
					_, err = a.Store.Advance(now)
					must(t, err)
					return claim()
				}
				j := next()
				git := a.Git(c)
				work, err := git.Checkout(t.Context(), p.ID, "")
				must(t, err)
				must(t, os.Mkdir(filepath.Join(work, "public"), 0700))
				must(t, os.WriteFile(filepath.Join(work, "public", "index.html"), []byte("<p>reef</p>"), 0600))
				must(t, os.WriteFile(filepath.Join(work, "test.mjs"), []byte("1"), 0600))
				earlier, err := git.Save(t.Context(), p.ID, work, "", "First")
				must(t, err)
				if tc.released {
					must(t, a.Store.Finish(j, core.Result{}, earlier, "https://"+ship.WorkerName(p.ID)+".fixture.workers.dev", nil, now))
					j = next()
				}
				shown := earlier
				if tc.replaced {
					shown = strings.Repeat("f", 40)
				}
				must(t, os.WriteFile(public, []byte(shown), 0600))
				http.DefaultTransport = fakeCloud(func(r *http.Request) (*http.Response, error) {
					data, err := os.ReadFile(public)
					body := "another version"
					if err == nil && strings.Contains(string(data), earlier) {
						body = earlier
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, err
				})
				// The server dies while Wrangler publishes the next version.
				must(t, a.Store.Stage(j.ID, "deploy"))
				ctx, stop := context.WithCancel(t.Context())
				done := make(chan error, 1)
				start := time.Now()
				go func() { done <- a.Run(ctx) }()
				time.Sleep(20 * time.Second)
				if early := claim(); early.ID != 0 {
					t.Error("job started before the repair")
				}
				for {
					games, err := a.Store.CutOff()
					must(t, err)
					if len(games) == 0 || time.Since(start) > 2*time.Hour {
						break
					}
					time.Sleep(time.Second)
				}
				if took := time.Since(start); took < tc.min || took > tc.max {
					t.Error("wrong wait", took)
				}
				stop()
				must(t, <-done)
				if again := claim(); again.ID != j.ID {
					t.Error("job still waits", again)
				}
				data, err := os.ReadFile(calls)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if got := strings.Join(tc.calls, "\n"); strings.TrimSpace(string(data)) != got {
					t.Errorf("wrangler ran %q, want %q", data, got)
				}
			})
		})
	}
}
