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
