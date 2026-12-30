package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/chat"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/console"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type Local struct {
	App      *App
	Host     string
	Token    string
	Shutdown func()
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return core.ErrInvalid
	}
	return nil
}
func (t *Local) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-src https:; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
	if r.Host != t.Host {
		w.WriteHeader(403)
		return
	}
	path := r.URL.Path
	if !strings.HasPrefix(path, "/api/") {
		if _, err := fs.Stat(console.UI(), "index.html"); err != nil {
			http.Error(w, "Embedded interface missing. Run npm ci and npm run build, then rebuild the Go binary.", 503)
			return
		}
		http.FileServer(http.FS(console.UI())).ServeHTTP(w, r)
		return
	}
	if r.Method == "GET" && path == "/api/mode" {
		answer(w, 200, map[string]any{"local": true})
		return
	}
	if r.Method != "GET" {
		if r.Method != "POST" || r.Header.Get("Origin") != "http://"+t.Host || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			w.WriteHeader(403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	}
	cookie, err := r.Cookie("acogb")
	if r.Method == "POST" && path == "/api/session" {
		var token struct {
			Key string `json:"key"`
		}
		if decode(r, &token) != nil || subtle.ConstantTimeCompare([]byte(t.Token), []byte(token.Key)) != 1 {
			w.WriteHeader(401)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "acogb", Value: t.Token, Path: "/api/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		answer(w, 200, map[string]bool{"ok": true})
		return
	}
	if err != nil || cookie == nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(t.Token)) != 1 {
		answer(w, 401, map[string]string{"error": "auth"})
		return
	}
	if path == "/api/export" && r.Method == "GET" {
		id := r.URL.Query().Get("project")
		commit, _, e := t.App.Store.Live(id)
		if e != nil || commit == "" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", "attachment; filename=acogb-"+id+"-"+commit[:8]+".zip")
		_ = t.App.Git(t.App.Config()).Export(r.Context(), id, commit, w)
		return
	}
	var result any
	if r.Method == "GET" {
		result, err = t.get(r)
	} else {
		switch path {
		case "/api/agent", "/api/link", "/api/accounts", "/api/check", "/api/invite":
			// Slow checks that save no settings.
		case "/api/prepare", "/api/login":
			// These can take minutes. Settings and shutdown must stay usable.
			t.App.tools.Lock()
			defer t.App.tools.Unlock()
		default:
			t.App.writes.Lock()
			defer t.App.writes.Unlock()
		}
		result, err = t.post(r)
	}
	if err != nil {
		status := 400
		if errors.Is(err, core.ErrDenied) {
			status = 403
		}
		answer(w, status, map[string]string{"error": core.Code(err)})
		return
	}
	if result == nil {
		result = map[string]bool{"ok": true}
	}
	answer(w, 200, result)
}
func (t *Local) get(r *http.Request) (any, error) {
	a := t.App
	ctx, end := context.WithTimeout(r.Context(), 20*time.Second)
	defer end()
	switch r.URL.Path {
	case "/api/state":
		return a.State()
	case "/api/config":
		return a.configView(), nil
	case "/api/pair":
		return a.Pair(), nil
	case "/api/bridge":
		return a.BridgeInfo()
	case "/api/docker":
		c := a.Config()
		return map[string]any{"status": a.Docker(c).Status(ctx), "language": c.Language}, nil
	case "/api/environment":
		env := a.Environment(ctx)
		env["autostart"] = Service(ctx, a.Root, "status") == nil
		return env, nil
	case "/api/history":
		q := r.URL.Query()
		before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
		return a.Store.History(q.Get("project"), before, 50)
	}
	return nil, core.ErrInvalid
}
func (t *Local) post(r *http.Request) (any, error) {
	a := t.App
	ctx, end := context.WithTimeout(r.Context(), 12*time.Minute)
	defer end()
	c := a.Config()
	if c.Pending != nil && r.URL.Path != "/api/shutdown" && r.URL.Path != "/api/handoff/cancel" && r.URL.Path != "/api/service" && r.URL.Path != "/api/prepare" && r.URL.Path != "/api/check" {
		return nil, core.ErrDenied
	}
	switch r.URL.Path {
	case "/api/bridge/key":
		var v BridgeKeyRequest
		if decode(r, &v) != nil {
			return nil, core.ErrInvalid
		}
		return a.issueBridgeKey(v)
	case "/api/bridge/unlink":
		var v struct{ Room, Channel string }
		if decode(r, &v) != nil {
			return nil, core.ErrInvalid
		}
		return nil, a.unlinkBridge(v.Room, v.Channel)
	case "/api/handoff":
		var v SetupRequest
		if decode(r, &v) != nil {
			return nil, core.ErrInvalid
		}
		return nil, a.beginHandoff(v)
	case "/api/handoff/cancel":
		return nil, a.cancelHandoff()
	case "/api/config":
		var in struct {
			Settings Settings          `json:"settings"`
			Secrets  map[string]string `json:"secrets"`
			Clear    []string          `json:"clear"`
		}
		if decode(r, &in) != nil {
			return nil, core.ErrInvalid
		}
		if err := a.Update(in.Settings, in.Secrets, in.Clear); err != nil {
			return nil, err
		}
		return a.configView(), nil
	case "/api/prepare":
		defer a.requestCheck()
		return nil, a.Docker(c).Prepare(ctx, a.Scratch)
	case "/api/agent":
		var in struct {
			Name string `json:"name"`
		}
		if decode(r, &in) != nil {
			return nil, core.ErrInvalid
		}
		return nil, a.agentCheck(ctx, c, in.Name)
	case "/api/link":
		var in core.Link
		if decode(r, &in) != nil {
			return nil, core.ErrInvalid
		}
		return a.CheckLink(ctx, in)
	case "/api/pair":
		var in struct {
			Platform string `json:"platform"`
		}
		if decode(r, &in) != nil {
			return nil, core.ErrInvalid
		}
		return a.BeginPair(in.Platform)
	case "/api/admin":
		var v struct {
			Platform string `json:"platform"`
			Account  string `json:"account"`
			Grant    bool   `json:"grant"`
		}
		if decode(r, &v) != nil {
			return nil, core.ErrInvalid
		}
		if err := a.SetAdmin(v.Platform, v.Account, v.Grant); err != nil {
			return nil, err
		}
		return a.configView(), nil
	case "/api/room":
		var v RoomChange
		if decode(r, &v) != nil {
			return nil, core.ErrInvalid
		}
		return a.SaveRoom(v)
	case "/api/project":
		var p core.Project
		if decode(r, &p) != nil {
			return nil, core.ErrInvalid
		}
		if p.ID == "" {
			p.ID = core.ID()
		}
		if core.HasSecret([]byte(p.Name+p.Rules), a.Deny(c)) {
			return nil, core.ErrInvalid
		}
		if err := a.Store.Configure(p, time.Now()); err != nil {
			return nil, err
		}
		a.syncSoon()
		return p, nil
	case "/api/action":
		var cmd core.Action
		if decode(r, &cmd) != nil || core.HasSecret([]byte(cmd.Value), a.Deny(c)) {
			return nil, core.ErrInvalid
		}
		cmd.ID = ""
		if err := a.Store.Apply(core.Admin, cmd, time.Now()); err != nil {
			return nil, err
		}
		if cmd.Kind == "start-game" {
			a.requestCheck()
		}
		a.syncSoon()
		return nil, nil
	case "/api/accounts":
		return a.Wrangler(c).Accounts(ctx)
	case "/api/login":
		return nil, a.Wrangler(c).Login(ctx)
	case "/api/provision":
		url, err := a.Provision(ctx)
		return map[string]string{"url": url}, err
	case "/api/check":
		return a.checkHealth(ctx, true), nil
	case "/api/enable":
		var in struct {
			Enabled     bool   `json:"enabled"`
			WaitingRoom string `json:"waitingRoom"`
		}
		if decode(r, &in) != nil {
			return nil, core.ErrInvalid
		}
		if in.Enabled {
			rooms, err := a.Store.Rooms()
			if err != nil || len(rooms) == 0 {
				return nil, core.ErrInvalid
			}
			var begin bool
			for _, room := range rooms {
				if len(room.Links) == 0 {
					return nil, core.ErrInvalid
				}
				if room.Default == "" {
					waiting, err := a.Store.Waiting(room.ID, time.Now())
					if err != nil {
						return nil, err
					}
					if waiting == nil {
						if in.WaitingRoom != room.ID {
							return nil, core.ErrInvalid
						}
						begin = true
					}
				}
			}
			c.Step = 6
			c.Revoke = ""
			if begin {
				c.Enabled = true
				a.mu.Lock()
				defer a.mu.Unlock()
				if err := a.Store.BeginWaiting(in.WaitingRoom, c, time.Now()); err != nil {
					return nil, err
				}
				a.setConfig(c)
				a.syncSoon()
				return nil, nil
			}
		}
		c.Enabled = in.Enabled
		if err := a.persist(c); err != nil {
			return nil, err
		}
		a.syncSoon()
		return nil, nil
	case "/api/invite":
		var in struct {
			Room string `json:"room"`
		}
		if decode(r, &in) != nil || !c.Enabled {
			return nil, core.ErrInvalid
		}
		room, err := a.Store.Room(in.Room)
		if err != nil {
			return nil, core.ErrUnknown
		}
		return nil, a.Hub(c).Broadcast(ctx, room, chat.Invitation(room.Language))
	case "/api/service":
		var in struct {
			Action string `json:"action"`
		}
		if decode(r, &in) != nil {
			return nil, core.ErrInvalid
		}
		if err := Service(ctx, a.Root, in.Action); err != nil {
			return nil, core.ErrUnavailable
		}
		return nil, nil
	case "/api/shutdown":
		if t.Shutdown != nil {
			t.Shutdown()
		}
		return nil, nil
	}
	return nil, core.ErrInvalid
}
