package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func TestBridgeAccessStaysLocal(t *testing.T) {
	a := setup(t)
	base := core.Link{Platform: core.Bridge, Channel: "private-alias"}
	mixed, err := a.SaveRoom(RoomChange{Room: core.Room{Name: "Mixed", Language: "ko", Links: []core.Link{base, {Platform: core.Discord, Guild: "123", Channel: "456"}}}})
	must(t, err)
	solo, err := a.SaveRoom(RoomChange{Room: core.Room{Name: "OnlyLocal", Language: "ko", Links: []core.Link{{Platform: core.Bridge, Channel: "local-alias"}}}})
	must(t, err)
	cred, err := a.issueBridgeKey(BridgeKeyRequest{Room: mixed.ID, Channel: base.Channel})
	must(t, err)
	if cred.URL != "http://127.0.0.1:41771/v1" || cred.Token == "" {
		t.Fatal("default connection address")
	}
	if _, err = a.BeginPair(core.Bridge); err != core.ErrInvalid {
		t.Fatal("bridge cannot pair")
	}
	if err = a.SetAdmin(core.Bridge, "123", true); err != core.ErrInvalid {
		t.Fatal("bridge cannot administer")
	}
	if _, err = a.issueBridgeKey(BridgeKeyRequest{Room: solo.ID, Channel: base.Channel, Attach: true}); err == nil {
		t.Fatal("alias already in use")
	}
	info, err := a.BridgeInfo()
	must(t, err)
	state, err := a.State()
	must(t, err)
	for _, v := range []any{info, state, a.configView()} {
		if strings.Contains(stringJSON(v), cred.Token) {
			t.Fatal("credential leaked to console")
		}
	}
	if len(info.Rooms) != 2 || !info.Rooms[0].Channels[base.Channel].Configured || info.Rooms[0].Channels[base.Channel].Connected || info.Enabled {
		t.Fatal("bridge metadata")
	}
	body, _, err := a.cloudBody(a.Config(), nil, "")
	must(t, err)
	for _, s := range []string{cred.Token, cred.URL, solo.ID, solo.Name, base.Channel, "local-alias", `"platform":"bridge"`} {
		if bytes.Contains(body, []byte(s)) {
			t.Fatal("external connection shared with cloud")
		}
	}
	var v struct {
		Access   struct{ Rooms []accessRoom }
		Snapshot struct{ Rooms []core.RoomStatus }
	}
	must(t, json.Unmarshal(body, &v))
	if len(v.Access.Rooms) != 1 || len(v.Access.Rooms[0].Links) != 1 || v.Access.Rooms[0].Links[0].Platform != core.Discord || len(v.Snapshot.Rooms) != 1 || v.Snapshot.Rooms[0].ID != mixed.ID {
		t.Fatal("native access lost")
	}
}

func TestBridgeListenerLifecycle(t *testing.T) {
	a := setup(t)
	c := a.Config()
	c.BridgePort = 1023
	if a.persist(c) != core.ErrInvalid {
		t.Fatal("invalid port")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	c.BridgePort = ln.Addr().(*net.TCPAddr).Port
	must(t, ln.Close())
	c.Enabled = true
	must(t, a.persist(c))
	room, err := a.SaveRoom(RoomChange{Room: core.Room{Name: "Bot Test", Language: "en", Links: []core.Link{{Platform: core.Bridge, Channel: "local"}}}})
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); a.listen(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("listener did not exit")
		}
	}()
	client := http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	try := func(key string, want int) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
			req, err := http.NewRequestWithContext(ctx, "POST", a.bridgeURL()+"/poll", strings.NewReader("{}"))
			must(t, err)
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Content-Type", "application/json")
			res, err := client.Do(req)
			if err != nil {
				if want == 0 {
					return
				}
				continue
			}
			res.Body.Close()
			if res.StatusCode == want {
				return
			}
		}
		t.Fatalf("unexpected bridge state, wanted HTTP %d (0 is closed)", want)
	}
	try("none", 0)
	v := BridgeKeyRequest{Room: room.ID, Channel: "local"}
	first, err := a.issueBridgeKey(v)
	must(t, err)
	try(first.Token, 200)
	try(core.ID(), 401)
	info, err := a.BridgeInfo()
	must(t, err)
	if !info.Rooms[0].Channels[v.Channel].Connected {
		t.Fatal("not marked connected")
	}
	v.Rotate = true
	rotated, err := a.issueBridgeKey(v)
	must(t, err)
	try(first.Token, 401)
	try(rotated.Token, 200)
	c.Enabled = false
	must(t, a.persist(c))
	try(rotated.Token, 0)
	c.Enabled = true
	must(t, a.persist(c))
	try(rotated.Token, 200)
	must(t, a.unlinkBridge(room.ID, v.Channel))
	try(rotated.Token, 0)
}

func TestBridgeFirstRoom(t *testing.T) {
	for _, game := range []string{"", "Reef"} {
		a := setup(t)
		req := BridgeKeyRequest{RoomName: "Local", Channel: "lounge", GameName: game}
		invalid := req
		invalid.GameName = "[bad]"
		if _, err := a.issueBridgeKey(invalid); err != core.ErrInvalid || a.Store.HasBridgeKeys() || a.Config().Enabled {
			t.Fatal("invalid setup left partial state")
		}
		cred, err := a.issueBridgeKey(req)
		must(t, err)
		c := a.Config()
		if !c.Enabled || c.Pending != nil || len(c.Admins) != 0 || c.Dashboard != "" || cred.Token == "" {
			t.Fatal("external setup granted extra privileges")
		}
		if _, err = a.issueBridgeKey(req); err != core.ErrChanged {
			t.Fatal("first room replaced")
		}
		rooms, err := a.Store.Rooms()
		must(t, err)
		if len(rooms) != 1 || rooms[0].Name != req.RoomName || (rooms[0].Default == "") != (game == "") {
			t.Fatal("unexpected first room")
		}
		st, err := a.Store.Waiting(rooms[0].ID, time.Now())
		must(t, err)
		if (st != nil) != (game == "") {
			t.Fatal("wrong startup mode")
		}
		a.acceptCommands(c, []remoteAction{{Action: core.Action{ID: core.ID(), Room: rooms[0].ID, Kind: "room-rules", Value: "stale"}}})
		r, err := a.Store.Room(rooms[0].ID)
		must(t, err)
		if r.Rules != "" {
			t.Fatal("stale remote command modified a local chat")
		}
	}
}
