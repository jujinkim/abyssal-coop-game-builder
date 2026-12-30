package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/console"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/ship"
)

type accessRoom struct {
	ID       string      `json:"id"`
	Language string      `json:"language"`
	Owners   []string    `json:"owners"`
	Links    []core.Link `json:"links"`
	Interval int         `json:"interval"`
}

func (a *App) cloudBody(c Config, ack []string) ([]byte, error) {
	if c.Revoke != "" {
		return json.Marshal(map[string]any{
			"snapshot": map[string]any{"rooms": []core.RoomStatus{}, "health": core.Health{}},
			"access":   map[string]any{"rooms": []accessRoom{}, "admins": []string{}},
			"ack":      []string{"first-" + c.Revoke},
		})
	}
	if ack == nil {
		ack = []string{}
	}
	if h := c.Pending; h != nil {
		// No room or project exists yet. Send only the data needed to check
		// membership, authorize the paired admin and render the first form.
		a.mu.RLock()
		issue := a.handoffError
		docker := a.health.Docker
		a.mu.RUnlock()
		name := "Discord"
		if h.Link.Platform == core.Telegram {
			name = "Telegram"
		}
		preview := core.RoomStatus{Room: core.Room{ID: h.Room, Language: c.Language, Name: name}, Projects: []core.Status{}}
		route := accessRoom{ID: h.Room, Language: c.Language, Links: []core.Link{h.Link}}
		return json.Marshal(map[string]any{
			"snapshot": map[string]any{"rooms": []core.RoomStatus{preview}, "health": core.Health{Docker: docker}},
			"access":   map[string]any{"rooms": []accessRoom{route}, "admins": []string{h.Actor}, "setupRoom": h.Room, "setupError": issue},
			"ack":      ack,
		})
	}
	snapshots, err := a.Store.Snapshot(true)
	if err != nil {
		return nil, err
	}
	routes := []accessRoom{}
	shared := []core.RoomStatus{}
	for _, rs := range snapshots {
		r, err := a.Store.Room(rs.ID)
		if err != nil {
			return nil, err
		}
		// Custom bot credentials never confer dashboard access. The cloud
		// monitor can only deliver to the two native, verified providers.
		r.Links = slices.DeleteFunc(r.Links, func(l core.Link) bool { return l.Platform != core.Discord && l.Platform != core.Telegram })
		if len(r.Links) == 0 {
			continue
		}
		interval := 120
		for _, p := range rs.Projects {
			interval = min(interval, p.Schedule)
		}
		if len(rs.Projects) == 0 {
			interval = 20
		}
		routes = append(routes, accessRoom{r.ID, r.Language, r.Owners, r.Links, interval})
		rs.Role = core.Viewer
		if rs.Waiting != nil {
			a.mu.RLock()
			rs.Waiting.Error = a.startErrors[rs.ID]
			a.mu.RUnlock()
		}
		shared = append(shared, rs)
	}
	snapshots = shared
	a.mu.RLock()
	health := a.health
	a.mu.RUnlock()
	// Keep the heartbeat deliverable even after years of development: drop
	// older timeline detail first. Full Git and job history remain local.
	for keep := 30; keep > 0; keep /= 2 {
		for i := range snapshots {
			for j := range snapshots[i].Projects {
				p := &snapshots[i].Projects[j]
				p.Jobs = p.Jobs[:min(keep, len(p.Jobs))]
			}
		}
		data, err := json.Marshal(map[string]any{
			"snapshot": map[string]any{"rooms": snapshots, "health": health},
			"access":   map[string]any{"rooms": routes, "admins": c.Admins}, "ack": ack})
		if err != nil {
			return nil, err
		}
		if len(data) < 1450000 {
			return data, nil
		}
	}
	return nil, core.ErrInvalid
}
func (a *App) syncCloud(ctx context.Context, c Config, ack []string) ([]string, error) {
	if !strings.HasPrefix(c.Dashboard, "https://acogb-dash-"+a.Instance+".") || !strings.HasSuffix(c.Dashboard, ".workers.dev") {
		return ack, core.ErrInvalid
	}
	data, err := a.cloudBody(c, ack)
	if err != nil {
		return ack, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.Dashboard+"/api/sync", bytes.NewReader(data))
	if err != nil {
		return ack, err
	}
	req.Header.Set("Authorization", "Bearer "+a.Store.Vault.Hash("sync"))
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return ack, core.ErrUnavailable
	}
	defer resp.Body.Close()
	var commands struct {
		Actions []remoteAction `json:"actions"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&commands) != nil {
		return ack, core.ErrUnavailable
	}
	if c.Revoke != "" {
		a.writes.Lock()
		defer a.writes.Unlock()
		current := a.Config()
		if current.Revoke == c.Revoke && current.Dashboard == c.Dashboard {
			current.Revoke = ""
			return nil, a.persist(current)
		}
		return nil, nil
	}
	a.mu.Lock()
	if a.cfg.Dashboard == c.Dashboard && (a.cfg.Pending == nil && c.Pending == nil || a.cfg.Pending != nil && c.Pending != nil && a.cfg.Pending.Room == c.Pending.Room) {
		a.lastSync = time.Now().Unix()
	}
	a.mu.Unlock()
	return a.acceptCommands(c, commands.Actions), nil
}
func (a *App) syncLoop(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	var ack []string
	for {
		c := a.Config()
		if (c.Enabled || c.Pending != nil || c.Revoke != "") && c.Dashboard != "" {
			ack, _ = a.syncCloud(ctx, c, ack)
		}
		select {
		case <-ctx.Done():
			return
		case <-a.syncNow:
		case <-tick.C:
		}
	}
}

type database struct {
	Name string `json:"name"`
	ID   string `json:"uuid"`
}

func ensureDB(ctx context.Context, w ship.Wrangler, dir, name string) (string, error) {
	for i := 0; i < 2; i++ {
		out, err := w.Run(ctx, dir, "d1", "list", "--json")
		var list []database
		if err != nil || json.Unmarshal(out, &list) != nil {
			return "", core.ErrDeploy
		}
		for _, db := range list {
			if db.Name == name && db.ID != "" {
				return db.ID, nil
			}
		}
		if i == 0 {
			if _, err = w.Run(ctx, dir, "d1", "create", name, "--update-config=false"); err != nil {
				return "", err
			}
		}
	}
	return "", core.ErrDeploy
}
func (a *App) packageCloud(dir, dbName, dbID string, c Config) error {
	bots := stringJSON(map[string]string{"discord": c.Secrets["discord"], "telegram": c.Secrets["telegram"]})
	login := stringJSON(map[string]any{
		"discord":  map[string]string{"client": c.DiscordClient, "secret": c.Secrets["discordSecret"]},
		"telegram": map[string]string{"client": c.TelegramClient, "secret": c.Secrets["telegramSecret"]}})
	if len(login) > 5000 || len(bots) > 5000 {
		return core.ErrInvalid
	}
	for _, kind := range []string{"dashboard", "monitor"} {
		isDashboard := kind == "dashboard"
		config := "monitor.jsonc"
		prefix := "acogb-watch-"
		if isDashboard {
			config = "wrangler.jsonc"
			prefix = "acogb-dash-"
		}
		data, err := console.Bundle(config)
		if err != nil {
			return err
		}
		var cfg map[string]any
		if err = json.Unmarshal(data, &cfg); err != nil {
			return err
		}
		delete(cfg, "$schema")
		cfg["main"] = kind + ".mjs"
		cfg["find_additional_modules"] = false
		cfg["name"] = prefix + a.Instance
		cfg["d1_databases"] = []any{map[string]string{"binding": "DB", "database_name": dbName, "database_id": dbID}}
		secrets := map[string]string{"BOT_KEYS": bots}
		if isDashboard {
			secrets["SYNC_TOKEN"] = a.Store.Vault.Hash("sync")
			secrets["SESSION_KEY"] = a.Store.Vault.Hash("session")
			secrets["ACCOUNT_KEY"] = a.Store.Vault.AccountKey()
			secrets["LOGIN"] = login
			cfg["assets"].(map[string]any)["directory"] = "./dist"
			if err = os.CopyFS(filepath.Join(dir, "dist"), console.UI()); err != nil {
				return err
			}
		}
		if err = ship.WriteJSON(filepath.Join(dir, kind+".jsonc"), cfg); err != nil {
			return err
		}
		if err = ship.WriteJSON(filepath.Join(dir, kind+".secret.json"), secrets); err != nil {
			return err
		}
		script, err := console.Bundle(kind + ".mjs")
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, kind+".mjs"), script, 0600); err != nil {
			return err
		}
	}
	schema, err := console.Bundle("schema.sql")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "schema.sql"), schema, 0600)
}
func (a *App) Provision(ctx context.Context) (string, error) {
	c := a.Config()
	w := a.Wrangler(c)
	if c.Account == "" {
		return "", core.ErrAuth
	}
	accounts, err := w.Accounts(ctx)
	if err != nil || !slices.ContainsFunc(accounts, func(acc ship.Account) bool { return acc.ID == c.Account }) {
		return "", core.ErrAuth
	}
	dir, err := os.MkdirTemp(a.Scratch, "cloud-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	dbName := "acogb-state-" + a.Instance
	dbID, err := ensureDB(ctx, w, dir, dbName)
	if err != nil {
		return "", err
	}
	if err = a.packageCloud(dir, dbName, dbID, c); err != nil {
		return "", err
	}
	if _, err = w.Run(ctx, dir, "d1", "execute", dbName, "--config", "dashboard.jsonc", "--remote", "--yes", "--file", "schema.sql"); err != nil {
		return "", err
	}
	var url string
	for _, kind := range []string{"dashboard", "monitor"} {
		out, err := w.Run(ctx, dir, "deploy", "--config", kind+".jsonc", "--no-bundle", "--secrets-file", kind+".secret.json")
		if err != nil {
			return "", err
		}
		if kind == "dashboard" {
			url, err = ship.WorkerURL("acogb-dash-"+a.Instance, out)
			if err != nil {
				return "", err
			}
		}
	}
	c.Dashboard = url
	if err = a.persist(c); err != nil {
		return "", err
	}
	a.syncSoon()
	return url, nil
}
