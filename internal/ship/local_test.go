package ship

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/agent"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func source(t *testing.T) (Git, core.Project, string) {
	dir := t.TempDir()
	g := Git{Root: filepath.Join(dir, "repos"), Scratch: filepath.Join(dir, "work"), Deny: []string{"private-bot-credential"}}
	p := core.NewProject("local", "Mushrooms")
	work, err := g.Checkout(t.Context(), p.ID, "")
	must(t, err)
	writeTestGame(t, work, "first")
	return g, p, work
}
func writeTestGame(t *testing.T, dir, version string) {
	must(t, os.MkdirAll(filepath.Join(dir, "public"), 0700))
	for file, s := range map[string]string{
		"public/index.html": "<main>" + version + "</main>",
		"test.mjs":          "import assert from 'node:assert/strict'; import {update} from './server.mjs'; assert.deepEqual(update({},2), {score:2});",
		"server.mjs":        "export function api(s,v){return {echo:v}}; export function update(s,v){return {score:(s.score||0)+v}}",
		"DESIGN.md":         version,
	} {
		must(t, os.WriteFile(filepath.Join(dir, file), []byte(s), 0600))
	}
}
func TestIsolatedGitAndExport(t *testing.T) {
	g, p, work := source(t)
	ctx := t.Context()
	a, err := g.Save(ctx, p.ID, work, "", "First")
	must(t, err)
	writeTestGame(t, work, "second")
	b, err := g.Save(ctx, p.ID, work, a, "Second")
	must(t, err)
	if a == b {
		t.Fatal("versions merged")
	}
	first, err := g.Checkout(ctx, p.ID, a)
	must(t, err)
	data, err := os.ReadFile(filepath.Join(first, "DESIGN.md"))
	must(t, err)
	if string(data) != "first" {
		t.Fatal("wrong version")
	}
	var output bytes.Buffer
	must(t, g.Export(ctx, p.ID, b, &output))
	ar, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	must(t, err)
	if len(ar.File) < 4 {
		t.Fatal("missing zip files")
	}
	if _, e := g.Checkout(ctx, p.ID, "--upload-pack=bad"); !errors.Is(e, core.ErrInvalid) {
		t.Fatal(e)
	}
	must(t, os.WriteFile(filepath.Join(work, "config"), []byte("private-bot-credential"), 0600))
	if _, err = g.Save(ctx, p.ID, work, b, "fail"); err != core.ErrBuild {
		t.Fatal(err)
	}
	must(t, os.Remove(filepath.Join(work, "config")))
	if os.Symlink("DESIGN.md", filepath.Join(work, "public", "secret")) == nil {
		if err = core.Inspect(work, nil, true); err == nil {
			t.Fatal("symlink exported")
		}
	}
}
func TestCompactKeepsEveryVersion(t *testing.T) {
	g, p, work := source(t)
	ctx := t.Context()
	must(t, g.Compact(ctx, "unused"))
	first, err := g.Save(ctx, p.ID, work, "", "First")
	must(t, err)
	writeTestGame(t, work, "second")
	second, err := g.Save(ctx, p.ID, work, first, "Second")
	must(t, err)
	must(t, g.SetLive(ctx, p.ID, second))
	writeTestGame(t, work, "abandoned")
	abandoned, err := g.Save(ctx, p.ID, work, second, "Never released")
	must(t, err)
	loose := func() int {
		dirs, err := filepath.Glob(filepath.Join(g.Root, p.ID+".git", "objects", "[0-9a-f][0-9a-f]", "*"))
		must(t, err)
		return len(dirs)
	}
	before := loose()
	must(t, g.Compact(ctx, p.ID))
	if loose() != before {
		t.Fatal("compacted a small repository")
	}
	writeTestGame(t, work, "large")
	for i := range 2000 {
		must(t, os.WriteFile(filepath.Join(work, "public", strconv.Itoa(i)+".txt"), []byte(strconv.Itoa(i)), 0600))
	}
	large, err := g.Save(ctx, p.ID, work, second, "Large")
	must(t, err)
	must(t, g.SetLive(ctx, p.ID, large))
	must(t, g.Compact(ctx, p.ID))
	if n := loose(); n > 100 {
		t.Fatal("loose objects remain", n)
	}
	for commit, want := range map[string]string{first: "first", second: "second", large: "large", abandoned: "abandoned"} {
		dir, err := g.Checkout(ctx, p.ID, commit)
		must(t, err)
		data, err := os.ReadFile(filepath.Join(dir, "DESIGN.md"))
		must(t, err)
		if string(data) != want {
			t.Fatal("lost a version")
		}
	}
}
func TestWorkerPackage(t *testing.T) {
	g, p, work := source(t)
	bin, err := filepath.Abs("../../node_modules/.bin/wrangler")
	must(t, err)
	w := Workers{Wrangler: Wrangler{Bin: bin, Scratch: g.Scratch}, Source: g}
	rel := core.Release{Project: p, Path: work, Commit: strings.Repeat("f", 40)}
	dir, err := w.stage(rel)
	must(t, err)
	defer os.RemoveAll(dir)
	if os.Getenv("ACOGB_WORKER_TEST") == "1" {
		ctx, end := context.WithTimeout(t.Context(), 50*time.Second)
		defer end()
		cmd := w.Command(ctx, dir, "deploy", "--dry-run", "--no-bundle", "--config", "wrangler.jsonc")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", err, out)
		}
		cmd = exec.CommandContext(ctx, "node", "../../scripts/test-game-worker.mjs", filepath.Join(dir, "index.mjs"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", err, out)
		}
		must(t, os.Remove(filepath.Join(work, "server.mjs")))
		must(t, w.Check(ctx, rel))
	}
	if _, err = WorkerURL(WorkerName(p.ID), []byte("https://bad.workers.dev")); err == nil {
		t.Fatal("unrelated url")
	}
	must(t, os.WriteFile(filepath.Join(work, "public", "_headers"), []byte("override"), 0600))
	if _, err = w.stage(rel); err == nil {
		t.Fatal("trusted config replaced")
	}
}

// fakeWrangler installs a shell script as Wrangler. It returns the adapter and
// a function that lists the arguments of every call.
func fakeWrangler(t *testing.T, script string) (Workers, func() []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	dir := t.TempDir()
	bin, calls := filepath.Join(dir, "wrangler"), filepath.Join(dir, "calls")
	must(t, os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> '"+calls+"'\n"+script+"\n"), 0700))
	return Workers{Wrangler: Wrangler{Bin: bin, Account: "fixture", Token: "synthetic-token", Scratch: t.TempDir()}}, func() []string {
		data, err := os.ReadFile(calls)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		must(t, err)
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}
func TestFailedFirstReleaseRemovesItsWorker(t *testing.T) {
	p := core.NewProject("local", "Mushrooms")
	target := `grep -q '"name":"` + WorkerName(p.ID) + `"' wrangler.jsonc || exit 9` + "\n"
	const missing = "echo 'This Worker does not exist on your account. [code: 10007]' >&2; exit 1"
	for name, tc := range map[string]struct {
		script string
		calls  int
		want   error
	}{
		"removed":            {"exit 0", 1, nil},
		"never created":      {missing, 1, nil},
		"brief outage":       {"[ -f ../retry ] && exit 0; touch ../retry; exit 1", 2, nil},
		"removed on failure": {"[ -f ../retry ] && { " + missing + "; }; touch ../retry; exit 1", 2, nil},
		"lasting outage":     {"echo 'oops [code: 1000]' >&2; exit 1", 3, core.ErrDeploy},
	} {
		t.Run(name, func(t *testing.T) {
			w, calls := fakeWrangler(t, target+tc.script)
			synctest.Test(t, func(t *testing.T) {
				if err := w.Rollback(t.Context(), core.Release{Project: p, Commit: strings.Repeat("a", 40)}); err != tc.want {
					t.Error("wrong result", err)
				}
			})
			want := slices.Repeat([]string{"delete --config wrangler.jsonc --force"}, tc.calls)
			if got := calls(); !slices.Equal(got, want) {
				t.Fatalf("got %q, want %q", got, want)
			}
			if left, _ := filepath.Glob(filepath.Join(w.Scratch, "remove-*")); len(left) != 0 {
				t.Fatal("temporary files left behind", left)
			}
		})
	}
	t.Run("no account", func(t *testing.T) {
		w, calls := fakeWrangler(t, "exit 0")
		w.Account = ""
		must(t, w.Rollback(t.Context(), core.Release{Project: p}))
		if got := calls(); got != nil {
			t.Fatal("changed an account nobody selected", got)
		}
	})
}
func TestReleasedWorkerIsNeverRemoved(t *testing.T) {
	g, p, work := source(t)
	earlier, err := g.Save(t.Context(), p.ID, work, "", "First")
	must(t, err)
	w, calls := fakeWrangler(t, "exit 1")
	w.Source = g
	if err := w.Rollback(t.Context(), core.Release{Project: p, Commit: strings.Repeat("a", 40), Previous: earlier}); err == nil {
		t.Fatal("failed restore reported as a success")
	}
	if got := calls(); len(got) != 1 || !strings.HasPrefix(got[0], "deploy ") {
		t.Fatal("expected one attempt to deploy the earlier version", got)
	}
}

// The real Wrangler must delete exactly this game's Worker and report a missing
// one in the form the adapter recognizes.
func TestWranglerRemovesOnlyTheGameWorker(t *testing.T) {
	if os.Getenv("ACOGB_WORKER_TEST") != "1" {
		t.Skip("Wrangler integration")
	}
	real, err := filepath.Abs("../../node_modules/.bin/wrangler")
	must(t, err)
	p := core.NewProject("local", "Mushrooms")
	exists := true
	var changes []string
	api := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" {
			changes = append(changes, r.Method+" "+r.URL.Path)
			if !exists {
				rw.WriteHeader(404)
				io.WriteString(rw, `{"success":false,"errors":[{"code":10007,"message":"This Worker does not exist on your account."}],"messages":[],"result":null}`)
				return
			}
			exists = false
		}
		io.WriteString(rw, `{"success":true,"errors":[],"messages":[],"result":[],"result_info":{"page":1,"per_page":100,"count":0,"total_count":0,"total_pages":1}}`)
	}))
	defer api.Close()
	w, _ := fakeWrangler(t, "CLOUDFLARE_API_BASE_URL='"+api.URL+"' exec '"+real+"' \"$@\"")
	ctx, end := context.WithTimeout(t.Context(), 50*time.Second)
	defer end()
	for range 2 {
		must(t, w.Rollback(ctx, core.Release{Project: p}))
	}
	request := "DELETE /accounts/fixture/workers/workers/" + WorkerName(p.ID)
	if !slices.Equal(changes, []string{request, request}) {
		t.Fatal("unexpected changes", changes)
	}
}

type answers func(*http.Request) (*http.Response, error)

func (f answers) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNewAddressGetsTimeToAnswer(t *testing.T) {
	commit := strings.Repeat("a", 40)
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	for _, tc := range []struct {
		previous string
		after    time.Duration
		want     error
	}{
		{"", 90 * time.Second, nil},
		{"", time.Hour, core.ErrDeploy},
		{strings.Repeat("b", 40), 10 * time.Second, nil},
		{strings.Repeat("b", 40), 90 * time.Second, core.ErrDeploy},
	} {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			http.DefaultTransport = answers(func(*http.Request) (*http.Response, error) {
				if time.Since(start) < tc.after {
					return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(commit))}, nil
			})
			err := Workers{}.Healthy(t.Context(), core.Release{Commit: commit, Previous: tc.previous, URL: "https://game.invalid"})
			if took := time.Since(start); err != tc.want || took > 3*time.Minute {
				t.Error("wrong wait", tc, err, took)
			}
		})
	}
}
func TestTunnelLoopback(t *testing.T) {
	if os.Getenv("ACOGB_CONTAINER_TEST") != "1" {
		t.Skip("container integration")
	}
	g, p, work := source(t)
	ctx := t.Context()
	instance := core.ID()
	d := &agent.Docker{Instance: instance}
	if d.Check(ctx) != nil {
		must(t, d.Prepare(ctx, t.TempDir()))
	}
	must(t, d.Execute(ctx, core.Process{Dir: work, Program: "node", Args: []string{"/opt/acogb/verify.mjs"}}, io.Discard))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	p.Hosting = core.Tunnel
	p.Port = ln.Addr().(*net.TCPAddr).Port
	p.Host = "test.invalid"
	ln.Close()
	hash, err := g.Save(ctx, p.ID, work, "", "ok")
	must(t, err)
	tunnel := &Tunnel{Root: t.TempDir(), Source: g, Instance: instance}
	defer tunnel.Close()
	rel := core.Release{Project: p, Path: work, Commit: hash}
	_, err = tunnel.Deploy(ctx, rel)
	must(t, err)
	must(t, tunnel.Healthy(ctx, rel))
	addr := "127.0.0.1:" + strconv.Itoa(p.Port)
	res, err := http.Post("http://"+addr+"/api", "application/json", strings.NewReader("7"))
	must(t, err)
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if string(body) != `{"echo":7}` {
		t.Fatal(res.StatusCode, string(body))
	}
	c, _, err := websocket.DefaultDialer.DialContext(ctx, "ws://"+addr+"/ws/main", http.Header{"Origin": []string{"https://test.invalid"}})
	must(t, err)
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err = c.ReadMessage()
	must(t, err)
	must(t, c.WriteJSON(3))
	_, packet, err := c.ReadMessage()
	must(t, err)
	if !bytes.Contains(packet, []byte(`"score":3`)) {
		t.Fatal(string(packet))
	}
}

func TestTunnelRecoversFromHangingGame(t *testing.T) {
	if os.Getenv("ACOGB_CONTAINER_TEST") != "1" {
		t.Skip("container integration")
	}
	g, p, work := source(t)
	ctx := t.Context()
	must(t, os.WriteFile(filepath.Join(work, "server.mjs"), []byte("export function api(s,v){ if(v==='loop') for(;;); if(v==='exit') process.exit(1); return {echo:v} }; export function update(s,v){return {score:(s.score||0)+v}}"), 0600))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	p.Hosting, p.Host, p.Port = core.Tunnel, "test.invalid", ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	hash, err := g.Save(ctx, p.ID, work, "", "ok")
	must(t, err)
	tunnel := &Tunnel{Root: t.TempDir(), Source: g, Instance: core.ID()}
	defer tunnel.Close()
	rel := core.Release{Project: p, Path: work, Commit: hash}
	_, err = tunnel.Deploy(ctx, rel)
	must(t, err)
	live := tunnel.servers[p.ID].live
	saved := filepath.Join(live.states, "sea.json")
	must(t, os.WriteFile(saved, []byte(`{"score":4}`), 0600))
	call := func(body string) int {
		res, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/api", p.Port), "application/json", strings.NewReader(body))
		must(t, err)
		res.Body.Close()
		return res.StatusCode
	}
	for _, crash := range []string{`"loop"`, `"exit"`} {
		if call(crash) == 200 {
			t.Fatal("crash reported success")
		}
		if crash == `"loop"` {
			out, err := exec.CommandContext(ctx, "docker", "ps", "-q", "--filter", "label=acogb.job="+tunnel.Instance).Output()
			if err != nil || len(out) != 0 {
				t.Fatal("looping container still uses the host", err)
			}
		}
		if tunnel.Healthy(ctx, rel) == nil || call("7") == 200 {
			t.Fatal("restarted without a pause")
		}
		live.mu.Lock()
		live.started = time.Now().Add(-time.Minute)
		live.mu.Unlock()
		must(t, tunnel.Healthy(ctx, rel))
		if call("7") != 200 {
			t.Fatal("game did not recover")
		}
	}
	if data, err := os.ReadFile(saved); err != nil || string(data) != `{"score":4}` {
		t.Fatal("room state lost in a restart", err)
	}
}

func TestUnusedRoomStatesExpire(t *testing.T) {
	now := time.Now()
	g := &game{states: t.TempDir(), rooms: map[string]map[*websocket.Conn]string{"joined": {}}}
	for room, age := range map[string]time.Duration{"main": 2 * stateLife, "joined": 2 * stateLife, "recent": stateLife - time.Hour, "old": stateLife + time.Hour, "late": stateLife - time.Hour} {
		file := filepath.Join(g.states, room+".json")
		must(t, os.WriteFile(file, []byte("{}"), 0600))
		must(t, os.Chtimes(file, now.Add(-age), now.Add(-age)))
	}
	left := func() string {
		files, err := os.ReadDir(g.states)
		must(t, err)
		var names []string
		for _, f := range files {
			names = append(names, strings.TrimSuffix(f.Name(), ".json"))
		}
		return strings.Join(names, " ")
	}
	g.sweep(now)
	if got := left(); got != "joined late main recent" {
		t.Fatal("wrong rooms deleted", got)
	}
	g.sweep(now.Add(2 * time.Hour))
	if got := left(); got != "joined late main recent" {
		t.Fatal("swept more than once a day", got)
	}
	g.sweep(now.Add(25 * time.Hour))
	if got := left(); got != "joined main" {
		t.Fatal("expired rooms kept", got)
	}
}

func TestBackupBetweenGitFormats(t *testing.T) {
	for _, pair := range [][2]string{{"sha1", "sha256"}, {"sha256", "sha1"}} {
		t.Run(pair[0]+"-to-"+pair[1], func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			src := Git{Root: root, Scratch: filepath.Join(root, "work")}
			id := core.ID()
			remote := filepath.Join(root, "private.git")
			must(t, src.git(ctx, id, "init", "--bare", "--initial-branch=main", "--object-format="+pair[0]).Run())
			must(t, exec.CommandContext(ctx, "git", "init", "--bare", "--object-format="+pair[1], remote).Run())
			revision := ""
			for _, version := range []string{"one", "two"} {
				dir, e := src.Checkout(ctx, id, revision)
				must(t, e)
				writeTestGame(t, dir, version)
				revision, e = src.Save(ctx, id, dir, revision, version)
				must(t, e)
				must(t, src.SetLive(ctx, id, revision))
				must(t, src.pushBackup(ctx, id, revision, remote))
				content, e := exec.CommandContext(ctx, "git", "--git-dir="+remote, "show", "acogb-"+id+":DESIGN.md").Output()
				must(t, e)
				if string(content) != version {
					t.Fatal("wrong backup tree")
				}
				local, e := src.git(ctx, id, "rev-parse", "HEAD").Output()
				must(t, e)
				if strings.TrimSpace(string(local)) != revision {
					t.Fatal("local revision was changed")
				}
				refs, e := src.git(ctx, id, "for-each-ref", "refs/acogb").Output()
				must(t, e)
				if len(refs) != 0 {
					t.Fatal("temporary export ref leaked")
				}
				must(t, os.RemoveAll(dir))
			}
			versions, e := exec.CommandContext(ctx, "git", "--git-dir="+remote, "rev-list", "--count", "acogb-"+id).Output()
			must(t, e)
			if strings.TrimSpace(string(versions)) != "2" {
				t.Fatal("history lost")
			}
			entries, e := os.ReadDir(src.Scratch)
			must(t, e)
			if len(entries) != 0 {
				t.Fatal("temporary mirror leak")
			}
		})
	}
}
