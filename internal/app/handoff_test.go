package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func pairedSetup(t *testing.T, platform string) (*App, Pair) {
	t.Helper()
	a := setup(t)
	c := a.Config()
	c.Account = strings.Repeat("a", 32)
	c.Dashboard = "https://acogb-dash-" + a.Instance + ".example.workers.dev"
	c.Secrets["codex"] = "synthetic-model-credential"
	c.Secrets[platform] = "synthetic-bot-credential"
	c.Secrets[platform+"Secret"] = "synthetic-signin-credential"
	link := core.Link{Platform: platform, Channel: "431234567899", Guild: "721234567899"}
	if platform == core.Telegram {
		c.TelegramClient = "67890"
		link.Channel = "-431234567899"
		link.Guild = ""
	} else {
		c.DiscordClient = "67890"
	}
	must(t, a.persist(c))
	pair, err := a.BeginPair(platform)
	must(t, err)
	if a.beginHandoff(SetupRequest{Code: pair.Code, TelegramApproved: true}) != core.ErrExpired {
		t.Fatal("unpaired session accepted")
	}
	command := "!link "
	if platform == core.Telegram {
		command = "/link "
	}
	a.capture(core.Incoming{Link: link, Author: "831234567899", Text: command + pair.Code})
	if a.Pair().Link == nil {
		t.Fatal("missing pairing receipt")
	}
	return a, a.Pair()
}

func firstRequest(p *Handoff) remoteAction {
	return remoteAction{Action: core.Action{
		ID: "first-" + p.Room, Room: p.Room, Kind: "first-game", Value: "Reef",
		Settings: &core.Project{Rules: "Stay underwater", Daily: true, Images: true, Limit: 12, Length: 540, Schedule: 40},
	}, RoomName: "Ocean", RoomRules: "Cooperate", Actor: p.Actor}
}

func TestPendingHandoffSurvivesRestartAndStartsExactlyOnce(t *testing.T) {
	a, pair := pairedSetup(t, core.Discord)
	if a.beginHandoff(SetupRequest{Code: "other", TelegramApproved: false}) != core.ErrExpired {
		t.Fatal("wrong code")
	}
	must(t, a.beginHandoff(SetupRequest{Code: pair.Code, TelegramApproved: false}))
	c := a.Config()
	if c.Enabled || c.Pending == nil || len(c.Admins) != 0 || a.Pair().Code != "" || c.Pending.Actor != a.Store.Vault.Account(core.Discord, "831234567899") {
		t.Fatal("unexpected pending identity or state")
	}
	if a.configView()["handoff"] != "discord" {
		t.Fatal("missing handoff view")
	}
	data, _, err := a.cloudBody(c, nil, "")
	must(t, err)
	var state struct {
		Snapshot json.RawMessage
		Access   struct {
			SetupRoom, SetupError string
			Admins                []string
			Rooms                 []accessRoom
		}
	}
	must(t, json.Unmarshal(data, &state))
	if state.Access.SetupRoom != c.Pending.Room || !slices.Equal(state.Access.Admins, []string{c.Pending.Actor}) || len(state.Access.Rooms) != 1 || len(state.Access.Rooms[0].Links) != 1 {
		t.Fatal("missing access restrictions")
	}
	for _, bad := range []string{pair.Code, "831234567899", "synthetic-bot-credential", "synthetic-signin-credential", "synthetic-model-credential", c.Account} {
		if bytes.Contains(data, []byte(bad)) {
			t.Fatal("unexpected private data in sync")
		}
	}
	for _, bad := range []string{c.Pending.Actor, pair.Link.Channel, pair.Link.Guild} {
		if bytes.Contains(state.Snapshot, []byte(bad)) || strings.Contains(stringJSON(a.configView()), bad) {
			t.Fatal("access data in browser response")
		}
		for _, file := range []string{"state.db", "state.db-wal"} {
			db, err := os.ReadFile(filepath.Join(a.Root, file))
			must(t, err)
			if bytes.Contains(db, []byte(bad)) {
				t.Fatal("pending identity persisted in plaintext")
			}
		}
	}
	must(t, a.Store.Close())
	host, err := Open(a.Root)
	must(t, err)
	defer host.Store.Close()
	loaded := host.Config()
	if loaded.Pending == nil || *loaded.Pending != *c.Pending || loaded.Enabled {
		t.Fatal("handoff lost on restart")
	}
	action := firstRequest(c.Pending)
	for _, change := range []func(*remoteAction){
		func(v *remoteAction) { v.Actor = "another-account" },
		func(v *remoteAction) { v.Room = "another-room" },
		func(v *remoteAction) { v.Kind = "create" },
		func(v *remoteAction) { v.Settings = nil },
		func(v *remoteAction) { v.Value = "synthetic-model-credential" },
		func(v *remoteAction) { v.RoomName = "invalid/room" },
		func(v *remoteAction) { v.Settings.Schedule = 21 },
	} {
		invalid := firstRequest(c.Pending)
		change(&invalid)
		host.acceptCommands(loaded, []remoteAction{invalid})
		rooms, e := host.Store.Rooms()
		must(t, e)
		if len(rooms) != 0 || host.Config().Enabled || host.Config().Pending == nil {
			t.Fatal("bad first request left partial state")
		}
	}
	body, _, err := host.cloudBody(host.Config(), nil, "")
	must(t, err)
	must(t, json.Unmarshal(body, &state))
	if state.Access.SetupError != "invalid" {
		t.Fatal("missing retry feedback")
	}
	action.Settings.Hosting = core.Tunnel
	action.Settings.Agent.Provider = "claude"
	action.Settings.Host = "example.org"
	action.Settings.Backup = "private/test"
	if ack := host.acceptCommands(loaded, []remoteAction{action}); !slices.Equal(ack, []string{action.ID}) {
		t.Fatal("missing acknowledgment")
	}
	host.acceptCommands(loaded, []remoteAction{action})
	host.acceptCommands(host.Config(), []remoteAction{action})
	must(t, host.Store.Close())
	reopened, err := Open(a.Root)
	must(t, err)
	defer reopened.Store.Close()
	active := reopened.Config()
	if !active.Enabled || active.Pending != nil || active.Step != 6 || !slices.Equal(active.Admins, []string{c.Pending.Actor}) {
		t.Fatal("start did not persist")
	}
	room, _, err := reopened.Store.Lookup(*pair.Link)
	must(t, err)
	projects, err := reopened.Store.Projects(room.ID)
	must(t, err)
	if room.Name != "Ocean" || room.Rules != "Cooperate" || len(projects) != 1 || projects[0].ID != room.Default {
		t.Fatal("wrong first room or project")
	}
	p := projects[0]
	if p.Name != "Reef" || p.Hosting != core.Workers || p.Backup != "" || p.Host != "" || p.Agent.Provider != "" || !p.Images || !p.Daily || p.Schedule != 40 || p.Limit != 12 || p.Length != 540 || p.Rules != "Stay underwater" {
		t.Fatal("unsafe or missing project settings")
	}
	if !reopened.Store.Deadline().After(time.Now().Add(39 * time.Minute)) {
		t.Fatal("wrong first collection deadline")
	}
}

func TestCancelHandoffAndRePair(t *testing.T) {
	a, pair := pairedSetup(t, core.Telegram)
	l := &Local{App: a, Host: "127.0.0.1:45112", Token: core.ID()}
	post := func(path string, v any) int {
		r := httptest.NewRequest("POST", "http://"+l.Host+"/api/"+path, strings.NewReader(stringJSON(v)))
		r.Header.Set("Origin", "http://"+l.Host)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "acogb", Value: l.Token})
		out := httptest.NewRecorder()
		l.ServeHTTP(out, r)
		return out.Code
	}
	if post("handoff", map[string]any{"code": pair.Code}) != 403 {
		t.Fatal("telegram approval bypassed")
	}
	if post("handoff", map[string]any{"code": pair.Code, "telegramApproved": true}) != 200 {
		t.Fatal("cannot begin handoff")
	}
	sent := a.Config()
	if !sent.Pending.Link.TelegramApproved {
		t.Fatal("approval lost")
	}
	for _, path := range []string{"room", "config", "project", "pair", "admin", "provision", "invite", "enable"} {
		if post(path, struct{}{}) != 403 {
			t.Fatalf("pending mutation allowed: %s", path)
		}
	}
	if post("handoff/cancel", struct{}{}) != 200 || post("handoff/cancel", struct{}{}) != 403 {
		t.Fatal("cancel state")
	}
	if a.Config().Pending != nil || a.Config().Secrets[core.Telegram] == "" || a.Config().Dashboard != sent.Dashboard {
		t.Fatal("cancel removed credentials")
	}
	action := firstRequest(sent.Pending)
	a.acceptCommands(sent, []remoteAction{action})
	next, err := a.BeginPair(core.Telegram)
	must(t, err)
	a.capture(core.Incoming{Link: *pair.Link, Author: "831234567899", Text: "/link " + next.Code})
	must(t, a.beginHandoff(SetupRequest{Code: next.Code, TelegramApproved: true}))
	current := a.Config()
	a.acceptCommands(sent, []remoteAction{action})
	a.acceptCommands(current, []remoteAction{action})
	if a.Config().Enabled || current.Pending.Room == sent.Pending.Room {
		t.Fatal("cancelled request accepted")
	}
	a.acceptCommands(current, []remoteAction{firstRequest(current.Pending)})
	if !a.Config().Enabled {
		t.Fatal("fresh handoff could not start")
	}
}

func TestDirectSetupModes(t *testing.T) {
	for _, mode := range []string{"room", "game"} {
		t.Run(mode, func(t *testing.T) {
			a, pair := pairedSetup(t, core.Discord)
			in := SetupRequest{Code: pair.Code, Start: mode, RoomName: "Ocean"}
			if mode == "game" {
				in.GameName = "Reef"
			}
			must(t, a.beginHandoff(in))
			c := a.Config()
			if !c.Enabled || c.Pending != nil || len(c.Admins) != 1 || a.Pair().Code != "" {
				t.Fatal("incomplete direct setup")
			}
			rooms, err := a.Store.Snapshot(true)
			must(t, err)
			if len(rooms) != 1 || rooms[0].Name != "Ocean" {
				t.Fatal("missing room")
			}
			if mode == "room" {
				if rooms[0].Waiting == nil || rooms[0].Default != "" || len(rooms[0].Projects) != 0 {
					t.Fatal("created premature project")
				}
			} else if rooms[0].Waiting != nil || len(rooms[0].Projects) != 1 || rooms[0].Projects[0].Name != "Reef" {
				t.Fatal("missing direct game")
			}
			if a.beginHandoff(in) != core.ErrDenied {
				t.Fatal("duplicate start accepted")
			}
		})
	}
}

type fakeCloud func(*http.Request) (*http.Response, error)

func (f fakeCloud) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockSync(t *testing.T, a *App, answer func(string) string) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = fakeCloud(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer "+a.Store.Vault.Hash("sync") || r.URL.String() != a.Config().Dashboard+"/api/sync" {
			t.Fatal("unexpected outgoing request")
		}
		data, err := io.ReadAll(r.Body)
		must(t, err)
		r.Body.Close()
		response := answer(string(data))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response)), Header: http.Header{}}, nil
	})
}

func TestSyncRoomThenStartFromChat(t *testing.T) {
	a, pair := pairedSetup(t, core.Discord)
	must(t, a.beginHandoff(SetupRequest{Code: pair.Code}))
	h := a.Config().Pending
	first := remoteAction{Action: core.Action{ID: "first-" + h.Room, Room: h.Room, Kind: "room-only"}, Actor: h.Actor, RoomName: "Ocean"}
	start := core.Action{ID: "start-" + h.Room, Kind: "start-game", Room: h.Room, Value: "Reef", Settings: &core.Project{Rules: "Underwater"}, Window: &core.StartWindow{Unit: "hours", Amount: 2}}
	var body string
	var commands []any
	mockSync(t, a, func(data string) string {
		body = data
		if strings.Contains(data, "Private message") {
			t.Fatal("raw input synchronized")
		}
		return stringJSON(map[string]any{"actions": commands})
	})
	var ack []string
	sync := func(actions ...any) {
		commands = actions
		var err error
		ack, err = a.syncCloud(t.Context(), a.Config(), ack)
		must(t, err)
	}
	sync(first)
	room, _, err := a.Store.Lookup(*pair.Link)
	must(t, err)
	if !a.Config().Enabled || room.Default != "" || !slices.Equal(ack, []string{first.ID}) {
		t.Fatal("room-only start failed")
	}
	sync(start)
	if !strings.Contains(body, `"count":0`) || !strings.Contains(body, first.ID) {
		t.Fatal("backlog or receipt missing")
	}
	sync()
	if !strings.Contains(body, `"error":"empty"`) {
		t.Fatal("no feedback when the selected range is empty")
	}
	now := time.Now()
	must(t, a.Store.Consent(room, *pair.Link, "88877", true, now))
	ok, err := a.Store.Collect(t.Context(), core.Incoming{Link: *pair.Link, ID: core.ID(), Author: "88877", Text: "Private message", At: now}, now)
	must(t, err)
	if !ok {
		t.Fatal("missing chat input")
	}
	sync(start)
	if !strings.Contains(body, `"count":1`) || !slices.Equal(ack, []string{start.ID}) {
		t.Fatal("missing range preview or acknowledgment")
	}
	sync()
	if strings.Contains(body, `"waiting":{`) || !strings.Contains(body, `"name":"Reef"`) {
		t.Fatal("missing active dashboard")
	}
	j, err := a.Store.Claim(time.Now())
	must(t, err)
	if j.ID == 0 {
		t.Fatal("initial job not ready")
	}
}

func TestCancelledHandoffClearsRemoteStateAfterRestart(t *testing.T) {
	a, pair := pairedSetup(t, core.Discord)
	must(t, a.beginHandoff(SetupRequest{Code: pair.Code}))
	id := a.Config().Pending.Room
	must(t, a.cancelHandoff())
	must(t, a.Store.Close())
	host, err := Open(a.Root)
	must(t, err)
	defer host.Store.Close()
	if host.Config().Revoke != id {
		t.Fatal("failed to persist cleanup")
	}
	mockSync(t, host, func(data string) string {
		var payload struct {
			Snapshot struct{ Rooms []core.RoomStatus }
			Access   struct {
				Rooms  []accessRoom
				Admins []string
			}
			Ack []string
		}
		must(t, json.Unmarshal([]byte(data), &payload))
		if len(payload.Access.Rooms)+len(payload.Access.Admins)+len(payload.Snapshot.Rooms) != 0 || !slices.Equal(payload.Ack, []string{"first-" + id}) {
			t.Fatal("cancellation did not clear access")
		}
		return `{"actions":[]}`
	})
	_, err = host.syncCloud(t.Context(), host.Config(), nil)
	must(t, err)
	if host.Config().Revoke != "" || host.Config().Enabled {
		t.Fatal("cancellation did not finish")
	}
}
