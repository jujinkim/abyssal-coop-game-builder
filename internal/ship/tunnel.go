package ship

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/agent"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// Tunnel owns only loopback listeners. The operator binds these ports to
// named Cloudflare Tunnels. No tunnel credentials reach a game process.
type Tunnel struct {
	Root, Instance, Image string
	Source                core.SourceProvider
	mu                    sync.Mutex
	servers               map[string]*origin
}
type origin struct {
	mu   sync.RWMutex
	http *http.Server
	port int
	live *game
}
type game struct {
	dir, states, host, commit string
	instance, image           string
	server                    bool // has server.mjs, fixed before going live
	closed                    bool
	started, swept            time.Time
	name                      string
	life                      context.Context
	cancel                    context.CancelFunc
	cmd                       *exec.Cmd
	in                        io.WriteCloser
	lines                     chan string
	mu                        sync.Mutex
	rooms                     map[string]map[*websocket.Conn]string
}

func (t *Tunnel) Check(_ context.Context, r core.Release) error {
	if !r.Project.Valid() || r.Project.Hosting != core.Tunnel {
		return core.ErrInvalid
	}
	if err := core.Inspect(r.Path, nil, true); err != nil {
		return err
	}
	return nil
}
func (t *Tunnel) Deploy(ctx context.Context, r core.Release) (string, error) {
	id := r.Project.ID
	if err := t.Check(ctx, r); err != nil {
		return "", err
	}
	dir, err := t.Source.Checkout(ctx, id, r.Commit)
	if err != nil {
		return "", err
	}
	next := &game{dir: dir, host: r.Project.Host, states: filepath.Join(t.Root, id), commit: r.Commit, instance: t.Instance, image: t.Image, rooms: map[string]map[*websocket.Conn]string{}}
	ok := false
	defer func() {
		if !ok {
			next.stop()
		}
	}()
	if err = os.MkdirAll(next.states, 0700); err != nil {
		return "", err
	}
	if _, err = os.Stat(filepath.Join(dir, "server.mjs")); err == nil {
		next.server = true
		if err = next.start(ctx); err != nil {
			return "", err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.servers == nil {
		t.servers = map[string]*origin{}
	}
	o := t.servers[id]
	if o == nil || o.port != r.Project.Port {
		ln, e := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", r.Project.Port))
		if e != nil {
			return "", e
		}
		if o != nil {
			o.close()
		}
		o = &origin{port: r.Project.Port}
		o.http = &http.Server{Handler: o, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
		t.servers[id] = o
		go o.http.Serve(ln)
	}
	o.mu.Lock()
	old := o.live
	o.live = next
	o.mu.Unlock()
	ok = true
	if old != nil {
		old.stop()
	}
	return "https://" + r.Project.Host, nil
}
func (t *Tunnel) Healthy(ctx context.Context, r core.Release) error {
	return CheckURL(ctx, fmt.Sprintf("http://127.0.0.1:%d", r.Project.Port), r.Commit)
}
func (t *Tunnel) Rollback(ctx context.Context, r core.Release) error {
	if r.Previous == "" {
		t.mu.Lock()
		defer t.mu.Unlock()
		if o := t.servers[r.Project.ID]; o != nil && o.live != nil && o.live.commit == r.Commit {
			o.close()
			delete(t.servers, r.Project.ID)
		}
		return nil
	}
	dir, err := t.Source.Checkout(ctx, r.Project.ID, r.Previous)
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	r.Commit = r.Previous
	r.Path = dir
	if _, err = t.Deploy(ctx, r); err != nil {
		return err
	}
	return t.Healthy(ctx, r)
}
func (t *Tunnel) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, o := range t.servers {
		o.close()
		delete(t.servers, id)
	}
}
func (o *origin) close() {
	_ = o.http.Close()
	if o.live != nil {
		o.live.stop()
	}
}
func (g *game) start(ctx context.Context) error {
	image := g.image
	if image == "" {
		image = agent.Image()
	}
	g.started = time.Now()
	life, cancel := context.WithCancel(context.Background())
	g.cancel = cancel
	g.life = life
	g.name = "acogb-game-" + core.ID()
	args := agent.SandboxArgs(g.dir, g.name, "acogb.job="+g.instance)
	g.cmd = exec.CommandContext(life, "docker", append(args, "--entrypoint", "node", image, "/opt/acogb/server.mjs")...)
	var err error
	if g.in, err = g.cmd.StdinPipe(); err != nil {
		return err
	}
	out, err := g.cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = g.cmd.Start(); err != nil {
		return err
	}
	lines := make(chan string, 1)
	g.lines = lines
	go func() {
		defer close(lines)
		defer cancel()
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-life.Done():
				return
			}
		}
	}()
	select {
	case line := <-lines:
		if line == "ready" {
			return nil
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
	}
	return core.ErrDeploy
}

// halt removes the container. Killing only the Docker client would leave a
// looping game running on the host.
func (g *game) halt() {
	if g.cancel == nil {
		return
	}
	if g.in != nil {
		g.in.Close()
	}
	g.cancel()
	if g.cmd != nil && g.cmd.Process != nil {
		_ = g.cmd.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, "docker", "rm", "-f", g.name).Run()
	}
	g.cancel = nil
}

// revive restarts a game server that crashed or was halted. Saved room states
// survive. A server that keeps failing gets one attempt every 10 seconds.
func (g *game) revive() error {
	if g.closed {
		return core.ErrUnavailable
	}
	if !g.server || g.life.Err() == nil {
		return nil
	}
	if time.Since(g.started) < 10*time.Second {
		return core.ErrUnavailable
	}
	g.halt()
	if err := g.start(context.Background()); err != nil {
		g.halt()
		return core.ErrUnavailable
	}
	return nil
}
func (g *game) stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return
	}
	g.closed = true
	for _, peers := range g.rooms {
		for c := range peers {
			c.Close()
		}
	}
	g.halt()
	os.RemoveAll(g.dir)
}
func (g *game) state(room string) json.RawMessage {
	data, err := os.ReadFile(filepath.Join(g.states, room+".json"))
	if err != nil {
		return json.RawMessage("{}")
	}
	return data
}

// sweep deletes states of rooms nobody has joined or played in for 30 days,
// at most once a day. The main room also backs POST /api and is always kept.
func (g *game) sweep(now time.Time) {
	if now.Sub(g.swept) < 24*time.Hour {
		return
	}
	g.swept = now
	files, err := os.ReadDir(g.states)
	if err != nil {
		return
	}
	for _, f := range files {
		room := strings.TrimSuffix(f.Name(), ".json")
		info, err := f.Info()
		if err != nil || !info.Mode().IsRegular() || room == "main" || g.rooms[room] != nil || now.Sub(info.ModTime()) < stateLife {
			continue
		}
		_ = os.Remove(filepath.Join(g.states, f.Name()))
	}
}
func (g *game) invoke(op, room, player string, input []byte) (json.RawMessage, error) {
	if !g.server || !json.Valid(input) || len(input) > 8192 {
		return nil, core.ErrInvalid
	}
	if err := g.revive(); err != nil {
		return nil, err
	}
	req := map[string]any{"op": op, "input": json.RawMessage(input), "state": g.state(room), "player": player}
	done := make(chan error, 1)
	in := g.in
	go func() { done <- json.NewEncoder(in).Encode(req) }()
	limit := time.NewTimer(3 * time.Second)
	defer limit.Stop()
	select {
	case err := <-done:
		if err != nil {
			return nil, err
		}
	case <-limit.C:
		g.halt()
		return nil, core.ErrUnavailable
	}
	select {
	case line, ok := <-g.lines:
		if !ok {
			return nil, core.ErrUnavailable
		}
		if len(line) > 65000 || !json.Valid([]byte(line)) {
			return nil, core.ErrInvalid
		}
		if op == "update" {
			target := filepath.Join(g.states, room+".json")
			if err := os.WriteFile(target+".tmp", []byte(line), 0600); err != nil {
				return nil, err
			}
			if err := os.Rename(target+".tmp", target); err != nil {
				return nil, err
			}
			g.sweep(time.Now())
		}
		return json.RawMessage(line), nil
	case <-limit.C:
		g.halt()
		return nil, core.ErrUnavailable
	}
}

const stateLife = 30 * 24 * time.Hour

var sessionID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)

func (o *origin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.RLock()
	g := o.live
	o.mu.RUnlock()
	if g == nil {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", GamePolicy)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/__acogb/status" {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.revive() != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, g.commit)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "https://"+g.host {
		w.WriteHeader(403)
		return
	}
	if r.URL.Path == "/api" && r.Method == "POST" {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
		if err != nil {
			w.WriteHeader(413)
			return
		}
		g.mu.Lock()
		res, err := g.invoke("api", "main", "", data)
		g.mu.Unlock()
		if err != nil {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(res)
		return
	}
	if room, ok := strings.CutPrefix(r.URL.Path, "/ws/"); ok && sessionID.MatchString(room) && g.server {
		g.socket(w, r, room)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		w.WriteHeader(405)
		return
	}
	http.FileServer(http.Dir(filepath.Join(g.dir, "public"))).ServeHTTP(w, r)
}
func (g *game) socket(w http.ResponseWriter, r *http.Request, room string) {
	up := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "https://"+g.host }}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(8192)
	g.mu.Lock()
	if g.closed || len(g.rooms[room]) >= 64 || len(g.rooms) >= 128 && g.rooms[room] == nil {
		g.mu.Unlock()
		return
	}
	if g.rooms[room] == nil {
		g.rooms[room] = map[*websocket.Conn]string{}
	}
	player := core.ID()
	g.rooms[room][conn] = player
	// Joining counts as use, even without input.
	now := time.Now()
	_ = os.Chtimes(filepath.Join(g.states, room+".json"), now, now)
	conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	err = conn.WriteJSON(map[string]any{"state": g.state(room), "you": player})
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.rooms[room], conn)
		if len(g.rooms[room]) == 0 {
			delete(g.rooms, room)
		}
	}()
	for err == nil {
		conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
		typ, data, e := conn.ReadMessage()
		if e != nil || typ != websocket.TextMessage {
			return
		}
		g.mu.Lock()
		var next json.RawMessage
		next, err = g.invoke("update", room, player, data)
		if err == nil {
			packet := map[string]any{"state": next, "player": player}
			deadline := time.Now().Add(2 * time.Second)
			for peer := range g.rooms[room] {
				peer.SetWriteDeadline(deadline)
				if peer.WriteJSON(packet) != nil {
					peer.Close()
				}
			}
		}
		g.mu.Unlock()
	}
}
