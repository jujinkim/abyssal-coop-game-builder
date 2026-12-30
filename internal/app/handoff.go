package app

import (
	"slices"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// Handoff is stored only inside the encrypted host config. The pairing's
// account digest and link go to the private access snapshot, never to a browser.
type Handoff struct {
	Room  string    `json:"room"`
	Link  core.Link `json:"link"`
	Actor string    `json:"actor"`
}

type SetupRequest struct {
	Code             string `json:"code"`
	TelegramApproved bool   `json:"telegramApproved"`
	Start            string `json:"start,omitempty"`
	RoomName         string `json:"roomName,omitempty"`
	GameName         string `json:"gameName,omitempty"`
}

// The authenticated local host can finish now or delegate the remaining
// choices to the paired account on the dashboard.
func (a *App) beginHandoff(in SetupRequest) error {
	c := a.Config()
	if c.Enabled || c.Pending != nil || c.Dashboard == "" || c.Account == "" {
		return core.ErrDenied
	}
	rooms, err := a.Store.Rooms()
	if err != nil {
		return err
	}
	if len(rooms) != 0 {
		return core.ErrChanged
	}
	pair := a.Pair()
	if in.Code == "" || pair.Code != in.Code || pair.Link == nil || pair.actor == "" {
		return core.ErrExpired
	}
	link := *pair.Link
	if link.Platform == core.Telegram {
		if !in.TelegramApproved {
			return core.ErrDenied
		}
		link.TelegramApproved = true
	}
	client := c.DiscordClient
	if link.Platform == core.Telegram {
		client = c.TelegramClient
	}
	if client == "" || c.Secrets[link.Platform] == "" || c.Secrets[link.Platform+"Secret"] == "" ||
		c.RunnerImage == "" && c.Secrets[c.Default.Provider] == "" {
		return core.ErrAuth
	}
	c.Pending = &Handoff{Room: core.ID(), Link: link, Actor: pair.actor}
	c.Revoke = ""
	c.Step = 5
	switch in.Start {
	case "":
		if in.RoomName != "" || in.GameName != "" {
			return core.ErrInvalid
		}
		err = a.persist(c)
	case "room", "game":
		action := remoteAction{Action: core.Action{Room: c.Pending.Room, Kind: "room-only", Value: in.GameName}, RoomName: in.RoomName, Actor: pair.actor}
		if in.Start == "game" {
			project := core.NewProject(c.Pending.Room, in.GameName)
			action.Kind = "first-game"
			action.Settings = &project
		}
		err = a.finishHandoff(c, action)
	default:
		return core.ErrInvalid
	}
	if err != nil {
		return err
	}
	a.syncSoon()
	return nil
}
func (a *App) cancelHandoff() error {
	c := a.Config()
	if c.Pending == nil || c.Enabled {
		return core.ErrDenied
	}
	// Reject the old session now. Retry the empty snapshot on reconnect,
	// including after a host restart, without exposing unfinished local rooms.
	c.Revoke = c.Pending.Room
	c.Pending = nil
	c.Step = 5
	if err := a.persist(c); err != nil {
		return err
	}
	a.syncSoon()
	return nil
}

type remoteAction struct {
	core.Action
	Actor     string `json:"actor"`
	RoomName  string `json:"roomName"`
	RoomRules string `json:"roomRules"`
}

// A fresh random room id scopes the command to a particular handoff. Both
// sides check the signed-in account. Hosting and agent settings stay local.
func (a *App) finishHandoff(c Config, v remoteAction) error {
	pending := c.Pending
	if c.Enabled || pending == nil || v.Room != pending.Room || v.Actor != pending.Actor || v.Actor == "" {
		return core.ErrDenied
	}
	if v.Project != "" || v.Window != nil {
		return core.ErrInvalid
	}
	r := core.Room{ID: pending.Room, Name: strings.TrimSpace(v.RoomName), Language: c.Language, Rules: strings.TrimSpace(v.RoomRules), Links: []core.Link{pending.Link}}
	var p *core.Project
	switch v.Kind {
	case "first-game":
		if v.Settings == nil {
			return core.ErrInvalid
		}
		game := core.NewProject(r.ID, strings.TrimSpace(v.Value))
		settings := v.Settings
		game.Rules = strings.TrimSpace(settings.Rules)
		game.Schedule, game.Limit, game.Length = settings.Schedule, settings.Limit, settings.Length
		game.Daily, game.Images = settings.Daily, settings.Images
		p = &game
	case "room-only":
		if v.Settings != nil || v.Value != "" {
			return core.ErrInvalid
		}
	default:
		return core.ErrDenied
	}
	if !slices.Contains(c.Admins, pending.Actor) {
		c.Admins = append(c.Admins, pending.Actor)
	}
	c.Pending = nil
	c.Enabled = true
	c.Step = 6
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.Store.Initialize(r, p, c, time.Now()); err != nil {
		return err
	}
	a.pair = Pair{}
	a.receipts = nil
	a.setConfig(c)
	return nil
}

func (a *App) acceptCommands(sent Config, commands []remoteAction) []string {
	if len(commands) == 0 {
		return nil
	}
	// Setting up the cloud can hold this lock for minutes. Keep the heartbeat
	// going: the dashboard repeats unacknowledged commands at the next sync.
	if !a.writes.TryLock() {
		return nil
	}
	defer a.writes.Unlock()
	c := a.Config()
	var ack []string
	for _, v := range commands {
		if !core.ValidID.MatchString(v.ID) {
			continue
		}
		ack = append(ack, v.ID)
		if c.Dashboard != sent.Dashboard {
			continue
		}
		if sent.Pending != nil || c.Pending != nil {
			if c.Pending == nil || sent.Pending == nil || c.Pending.Room != sent.Pending.Room || v.Room != c.Pending.Room {
				continue
			}
			err := a.finishHandoff(c, v)
			a.mu.Lock()
			a.handoffError = ""
			if err != nil {
				a.handoffError = core.Code(err)
			}
			a.mu.Unlock()
			c = a.Config()
			a.syncSoon()
			continue
		}
		if c.Enabled && v.Kind != "first-game" && v.Kind != "room-only" {
			// A queued cloud action can arrive after the last native chat
			// has been unlinked. External-only rooms are local.
			r, err := a.Store.Room(v.Room)
			if err != nil || !slices.ContainsFunc(r.Links, func(l core.Link) bool { return l.Platform == core.Discord || l.Platform == core.Telegram }) {
				continue
			}
			err = core.ErrInvalid
			if !core.HasSecret([]byte(v.Value), a.Deny(c)) {
				err = a.Store.Apply(core.Owner, v.Action, time.Now())
			}
			if v.Kind == "start-game" {
				a.mu.Lock()
				if a.startErrors == nil {
					a.startErrors = map[string]string{}
				}
				delete(a.startErrors, v.Room)
				if err != nil {
					a.startErrors[v.Room] = core.Code(err)
				} else {
					a.requestCheck()
				}
				a.mu.Unlock()
				a.syncSoon()
			}
		}
	}
	return ack
}
