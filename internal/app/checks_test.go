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
	"strings"
	"testing"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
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

func TestCloudAccountCheckIsReused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	account := strings.Repeat("0a", 16)
	script := "#!/bin/sh\necho x >> '" + calls + "'\n[ -f '" + bin + "/down' ] && exit 1\necho '{\"accounts\":[{\"id\":\"" + account + "\",\"name\":\"Fixture\"}]}'\n"
	must(t, os.WriteFile(filepath.Join(bin, "wrangler"), []byte(script), 0700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := setup(t)
	c := a.Config()
	c.Account = account
	expect := func(ok bool, total int) {
		t.Helper()
		got := a.accountCheck(t.Context(), c)
		data, err := os.ReadFile(calls)
		must(t, err)
		if n := strings.Count(string(data), "x"); got != ok || n != total {
			t.Fatalf("result %v after %d calls, expected %v after %d", got, n, ok, total)
		}
	}
	expect(true, 1)
	expect(true, 1)
	c.Secrets["cloudflare"] = "synthetic-token"
	expect(true, 2)
	a.accountAt = time.Now().Add(-11 * time.Minute)
	must(t, os.WriteFile(filepath.Join(bin, "down"), nil, 0600))
	expect(false, 3)
	expect(false, 4)
	must(t, os.Remove(filepath.Join(bin, "down")))
	expect(true, 5)
	a.checkHealth(t.Context(), true)
	expect(true, 6)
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
