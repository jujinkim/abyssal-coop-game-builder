// Package app wires the persistent host, local web console and remote view.
package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/agent"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/chat"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/ship"
)

type Settings struct {
	Language       string             `json:"language"`
	Step           int                `json:"step"`
	Enabled        bool               `json:"enabled"`
	Concurrent     int                `json:"concurrent"`
	Minutes        int                `json:"minutes"`
	Default        core.AgentSettings `json:"agent"`
	Account        string             `json:"account"`
	DiscordClient  string             `json:"discordClient"`
	TelegramClient string             `json:"telegramClient"`
	Dashboard      string             `json:"dashboard"`
	RunnerImage    string             `json:"runnerImage,omitempty"`
	BridgePort     int                `json:"bridgePort"`
}
type Config struct {
	Settings
	Secrets map[string]string `json:"secrets"`
	Admins  []string          `json:"admins,omitempty"`
	Pending *Handoff          `json:"pending,omitempty"`
	Revoke  string            `json:"revoke,omitempty"`
}
type Pair struct {
	Platform string     `json:"platform"`
	Code     string     `json:"code"`
	Expires  int64      `json:"expires"`
	Link     *core.Link `json:"link,omitempty"`
	actor    string
}
type App struct {
	writes                  sync.Mutex // read-modify-write of saved settings
	tools                   sync.Mutex // image builds and Wrangler login
	checkMu                 sync.Mutex // health checks and the account fields
	accountKey              string
	accountAt               time.Time
	dockerAlerts            map[string]core.DockerStatus
	handoffError            string
	startErrors             map[string]string
	connected               *chat.Hub
	Store                   *core.Store
	Root, Scratch, Instance string
	mu                      sync.RWMutex
	cfg                     Config
	health                  core.Health
	pair                    Pair
	receipts                map[string]Pair
	lastSync                int64
	cloudHistory            string // version of the ended jobs the dashboard holds
	signal                  chan struct{}
	syncNow                 chan struct{}
	probe                   chan struct{}
	reports                 chan core.Cycle
}

var secretKeys = append(agent.Names(), "discord", "telegram", "cloudflare", "discordSecret", "telegramSecret")
var accountID = regexp.MustCompile(`^[a-zA-Z0-9]{32}$`)
var localImage = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,120}:[a-zA-Z0-9_.-]{1,80}$`)

func Open(root string) (*App, error) {
	dir, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	s, err := core.OpenStore(dir)
	if err != nil {
		return nil, err
	}
	a := &App{Store: s, Root: dir, Scratch: filepath.Join(dir, "scratch"), Instance: s.Vault.Hash("instance")[:14], signal: make(chan struct{}, 1), syncNow: make(chan struct{}, 1), probe: make(chan struct{}, 1), reports: make(chan core.Cycle, 64)}
	a.cfg = Config{Settings: Settings{Language: "ko", Concurrent: 2, Minutes: 30, BridgePort: 41771, Default: core.AgentSettings{Provider: agent.Providers[0].Name}}, Secrets: map[string]string{}}
	if err = s.Get("config", &a.cfg); err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.Close()
		return nil, err
	}
	// Only successfully delivered faults need a recovery notice after restart.
	_ = s.Get("docker-alerts", &a.dockerAlerts)
	s.Protect(a.Deny(a.cfg))
	if err = os.MkdirAll(a.Scratch, 0700); err != nil {
		s.Close()
		return nil, err
	}
	return a, nil
}
func (a *App) Config() Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	c := a.cfg
	if c.Pending != nil {
		copy := *c.Pending
		c.Pending = &copy
	}
	c.Admins = slices.Clone(c.Admins)
	c.Secrets = map[string]string{}
	for k, v := range a.cfg.Secrets {
		c.Secrets[k] = v
	}
	return c
}
func (a *App) configView() map[string]any {
	c := a.Config()
	set := map[string]bool{}
	for _, key := range secretKeys {
		set[key] = c.Secrets[key] != ""
	}
	var platform string
	if c.Pending != nil {
		platform = c.Pending.Link.Platform
	}
	return map[string]any{"settings": c.Settings, "configured": set, "adminCount": len(c.Admins), "instance": a.Instance, "handoff": platform}
}
func (a *App) persist(c Config) error {
	if c.BridgePort < 1024 || c.BridgePort > 65535 {
		return core.ErrInvalid
	}
	if c.Language != "ko" && c.Language != "en" || c.Step < 0 || c.Step > 6 || c.Concurrent < 1 || c.Concurrent > 16 || c.Minutes < 1 || c.Minutes > 180 || !c.Default.Valid() || c.Default.Provider == "" || c.Account != "" && !accountID.MatchString(c.Account) || c.RunnerImage != "" && !localImage.MatchString(c.RunnerImage) {
		return core.ErrInvalid
	}
	for _, id := range []string{c.DiscordClient, c.TelegramClient} {
		if id != "" && !core.ValidAccount(id) {
			return core.ErrInvalid
		}
	}
	for k, v := range c.Secrets {
		if !slices.Contains(secretKeys, k) || len(v) > 2048 || strings.ContainsAny(v, "\n\r\x00") {
			return core.ErrInvalid
		}
	}
	deny := a.Deny(c)
	if core.HasSecret([]byte(stringJSON(c.Settings)), deny) {
		return core.ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.Store.Put("config", c); err != nil {
		return err
	}
	a.setConfig(c)
	return nil
}

// Caller holds mu and has durably saved the same configuration.
func (a *App) setConfig(c Config) {
	if c.Pending != nil && a.cfg.Pending == nil || c.Revoke != "" && a.cfg.Revoke == "" {
		a.lastSync = 0
		a.handoffError = ""
		a.pair = Pair{}
		a.receipts = nil
	}
	a.Store.Protect(a.Deny(c))
	if c.Enabled != a.cfg.Enabled || c.Pending == nil && a.cfg.Pending != nil {
		// The paired setup preview never counts as an alert sent to a room.
		a.health = core.Health{}
	}
	a.cfg = c
	a.Store.Signal()
	if c.Enabled || c.Pending != nil {
		a.requestCheck()
	}
	a.refreshChat()
}
func (a *App) requestCheck() {
	select {
	case a.probe <- struct{}{}:
	default:
	}
}
func (a *App) Update(set Settings, secrets map[string]string, clear []string) error {
	c := a.Config()
	if set.BridgePort == 0 {
		set.BridgePort = c.BridgePort
	}
	// Provisioned destinations and daemon state change only on their own paths.
	set.Dashboard = c.Dashboard
	set.Enabled = c.Enabled
	if c.Account != set.Account {
		set.Dashboard = ""
		c.Revoke = ""
	}
	c.Settings = set
	for k, v := range secrets {
		if v = strings.TrimSpace(v); v != "" {
			c.Secrets[k] = v
		}
	}
	for _, k := range clear {
		delete(c.Secrets, k)
	}
	return a.persist(c)
}
func (a *App) Deny(c Config) []string {
	secrets := []string{a.Store.Vault.Hash("sync"), a.Store.Vault.Hash("session"), a.Store.Vault.AccountKey()}
	for _, v := range c.Secrets {
		if v != "" {
			secrets = append(secrets, v)
		}
	}
	return secrets
}
func (a *App) Docker(c Config) *agent.Docker {
	keys := map[string]string{}
	for _, name := range agent.Names() {
		keys[name] = c.Secrets[name]
	}
	return &agent.Docker{Instance: a.Instance, Keys: keys, CustomImage: c.RunnerImage}
}
func (a *App) Git(c Config) ship.Git {
	return ship.Git{Root: filepath.Join(a.Root, "repos"), Scratch: a.Scratch, Deny: a.Deny(c)}
}
func (a *App) Wrangler(c Config) ship.Wrangler {
	return ship.Wrangler{Token: c.Secrets["cloudflare"], Account: c.Account, Scratch: a.Scratch}
}
func (a *App) Hub(c Config) *chat.Hub {
	h := chat.NewHub(c.Secrets["discord"], c.Secrets["telegram"])
	h.AddBridge(a.Store, c.BridgePort)
	return h
}
func (a *App) Pair() Pair {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.pair.Expires <= time.Now().Unix() {
		return Pair{}
	}
	return a.pair
}
func (a *App) BeginPair(platform string) (Pair, error) {
	if platform != core.Discord && platform != core.Telegram || a.Config().Secrets[platform] == "" {
		return Pair{}, core.ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for code, pair := range a.receipts {
		if pair.Expires <= time.Now().Unix() {
			delete(a.receipts, code)
		}
	}
	a.pair = Pair{Platform: platform, Code: core.ID()[:12], Expires: time.Now().Add(5 * time.Minute).Unix()}
	select {
	case a.signal <- struct{}{}:
	default:
	}
	return a.pair, nil
}
func (a *App) capture(in core.Incoming) bool {
	fields := strings.Fields(in.Text)
	if len(fields) != 2 || strings.Split(fields[0], "@")[0] != "!link" && strings.Split(fields[0], "@")[0] != "/link" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &a.pair
	if !in.Bot && p.Expires > time.Now().Unix() && p.Platform == in.Link.Platform && p.Link == nil && p.Code == fields[1] && core.ValidAccount(in.Author) {
		link := in.Link
		p.Link = &link
		p.actor = a.Store.Vault.Account(p.Platform, in.Author)
		if a.receipts == nil {
			a.receipts = map[string]Pair{}
		}
		a.receipts[p.Code] = *p
	}
	return true
}

// SetAdmin is available only to the authenticated local console. Neither
// the raw account ID nor the digest is returned by the settings endpoint.
func (a *App) SetAdmin(platform, account string, grant bool) error {
	if platform != core.Discord && platform != core.Telegram || !core.ValidAccount(account) {
		return core.ErrInvalid
	}
	id := a.Store.Vault.Account(platform, account)
	c := a.Config()
	c.Admins = slices.DeleteFunc(c.Admins, func(v string) bool { return v == id })
	if grant {
		c.Admins = append(c.Admins, id)
	}
	if err := a.persist(c); err != nil {
		return err
	}
	a.syncSoon()
	return nil
}

type RoomChange struct {
	Room          core.Room         `json:"room"`
	PairCodes     map[string]string `json:"pairCodes"`
	Owner         string            `json:"owner"`
	OwnerPlatform string            `json:"ownerPlatform"`
	ClearOwners   bool              `json:"clearOwners"`
}

func (a *App) SaveRoom(v RoomChange) (core.Room, error) {
	r := v.Room
	r.Owners = nil
	if r.ID == "" {
		r.ID = core.ID()
	} else {
		old, err := a.Store.Room(r.ID)
		if err != nil {
			return r, core.ErrUnknown
		}
		// The form cannot edit the default game, and may predate its last change.
		r.Default = old.Default
		if !v.ClearOwners {
			r.Owners = old.Owners
		}
	}
	if v.Owner != "" {
		if !core.ValidAccount(v.Owner) || v.OwnerPlatform != core.Discord && v.OwnerPlatform != core.Telegram {
			return r, core.ErrInvalid
		}
		id := a.Store.Vault.Account(v.OwnerPlatform, v.Owner)
		if !slices.Contains(r.Owners, id) {
			r.Owners = append(r.Owners, id)
		}
	}
	c := a.Config()
	for key, code := range v.PairCodes {
		a.mu.RLock()
		pair, ok := a.receipts[code]
		a.mu.RUnlock()
		if !ok || pair.Expires <= time.Now().Unix() || pair.Link == nil {
			return r, core.ErrExpired
		}
		if key != pair.Link.Key() || !slices.ContainsFunc(r.Links, func(l core.Link) bool {
			return l.Key() == pair.Link.Key() && l.Guild == pair.Link.Guild
		}) {
			return r, core.ErrDenied
		}
		if !slices.Contains(c.Admins, pair.actor) {
			c.Admins = append(c.Admins, pair.actor)
		}
	}
	if core.HasSecret([]byte(r.Name+r.Rules), a.Deny(c)) {
		return r, core.ErrInvalid
	}
	if err := a.Store.SaveRoom(r); err != nil {
		return r, err
	}
	if len(v.PairCodes) > 0 {
		if err := a.persist(c); err != nil {
			return r, err
		}
		a.mu.Lock()
		for _, code := range v.PairCodes {
			delete(a.receipts, code)
			if a.pair.Code == code {
				a.pair = Pair{}
			}
		}
		a.mu.Unlock()
	}
	r.Owners = nil
	if c.Enabled {
		a.refreshChat()
		a.requestCheck()
	}
	a.syncSoon()
	return r, nil
}

// SaveProject creates a game when the ID is empty.
func (a *App) SaveProject(p core.Project) (core.Project, error) {
	if p.ID == "" {
		p.ID = core.ID()
	}
	if core.HasSecret([]byte(p.Name+p.Rules), a.Deny(a.Config())) {
		return p, core.ErrInvalid
	}
	if err := a.Store.Configure(p, time.Now()); err != nil {
		return p, err
	}
	a.syncSoon()
	return p, nil
}

// Act runs a command from the authenticated local console.
func (a *App) Act(cmd core.Action) error {
	if core.HasSecret([]byte(cmd.Value), a.Deny(a.Config())) {
		return core.ErrInvalid
	}
	cmd.ID = ""
	if err := a.Store.Apply(core.Admin, cmd, time.Now()); err != nil {
		return err
	}
	if cmd.Kind == "start-game" {
		a.requestCheck()
	}
	a.syncSoon()
	return nil
}

// Enable starts or stops the service. A room without a game must be named in
// waitingRoom, which confirms that it starts by collecting chat.
func (a *App) Enable(on bool, waitingRoom string) error {
	c := a.Config()
	begin := false
	if on {
		var err error
		if begin, err = a.readyToStart(waitingRoom); err != nil {
			return err
		}
		c.Step = 6
		c.Revoke = ""
	}
	c.Enabled = on
	if begin {
		a.mu.Lock()
		defer a.mu.Unlock()
		if err := a.Store.BeginWaiting(waitingRoom, c, time.Now()); err != nil {
			return err
		}
		a.setConfig(c)
	} else if err := a.persist(c); err != nil {
		return err
	}
	a.syncSoon()
	return nil
}
func (a *App) readyToStart(waitingRoom string) (begin bool, err error) {
	rooms, err := a.Store.Rooms()
	if err != nil || len(rooms) == 0 {
		return false, core.ErrInvalid
	}
	for _, room := range rooms {
		if len(room.Links) == 0 {
			return false, core.ErrInvalid
		}
		if room.Default != "" {
			continue
		}
		waiting, err := a.Store.Waiting(room.ID, time.Now())
		if err != nil {
			return false, err
		}
		if waiting == nil {
			if waitingRoom != room.ID {
				return false, core.ErrInvalid
			}
			begin = true
		}
	}
	return begin, nil
}
func (a *App) Invite(ctx context.Context, id string) error {
	c := a.Config()
	if !c.Enabled {
		return core.ErrInvalid
	}
	room, err := a.Store.Room(id)
	if err != nil {
		return core.ErrUnknown
	}
	return a.Hub(c).Broadcast(ctx, room, chat.Invitation(room.Language))
}
func (a *App) syncSoon() {
	select {
	case a.syncNow <- struct{}{}:
	default:
	}
}
func (a *App) State() (map[string]any, error) {
	rooms, err := a.Store.Snapshot(false)
	if err != nil {
		return nil, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return map[string]any{"rooms": rooms, "health": a.health, "seen": time.Now().Unix(), "online": a.cfg.Enabled, "lastSync": a.lastSync}, nil
}
func (a *App) CheckLink(ctx context.Context, l core.Link) (map[string]string, error) {
	p := a.Hub(a.Config()).Providers[l.Platform]
	if p == nil {
		return nil, core.ErrAuth
	}
	if l.Channel != "" {
		if err := p.Check(ctx, l); err != nil {
			return nil, err
		}
	}
	var id, invite string
	switch provider := p.(type) {
	case *chat.Discord:
		v, e := provider.Identity(ctx)
		if e != nil {
			return nil, e
		}
		id = v
		invite = "https://discord.com/oauth2/authorize?client_id=" + id + "&scope=bot&permissions=3072&integration_type=0"
	case *chat.Telegram:
		v, e := provider.Identity(ctx)
		if e != nil {
			return nil, e
		}
		id = v
		invite = "https://t.me/" + id + "?startgroup=true"
	}
	return map[string]string{"id": id, "invite": invite}, nil
}
func stringJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
