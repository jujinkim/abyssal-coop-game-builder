package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/app"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func TestBridgeCLIPrivateFile(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	a, err := app.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	room, err := a.SaveRoom(app.RoomChange{Room: core.Room{Name: "Test", Language: "en"}})
	if err != nil {
		t.Fatal(err)
	}
	local := &app.Local{App: a, Token: core.ID()}
	server := httptest.NewUnstartedServer(local)
	local.Host = server.Listener.Addr().String()
	server.Start()
	defer server.Close()
	admin := session{Host: local.Host, Token: local.Token}
	request := app.BridgeKeyRequest{Room: room.ID, Channel: "lounge", Attach: true}
	file := filepath.Join(root, "connection.json")
	wrong := session{Host: local.Host, Token: "invalid"}
	if saveBridgeKey(ctx, wrong, request, file) != core.ErrAuth {
		t.Fatal("anonymous issuance")
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("failed issuance left a file")
	}
	if err = saveBridgeKey(ctx, admin, request, file); err != nil {
		t.Fatal(err)
	}
	read := func(path string) app.BridgeCredential {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
			t.Fatal("credential permissions")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var v app.BridgeCredential
		if json.Unmarshal(raw, &v) != nil || v.URL == "" || v.Token == "" || bytes.Contains(raw, []byte(local.Token)) {
			t.Fatal("invalid connection file")
		}
		return v
	}
	v := read(file)
	bot := session{Host: local.Host, Token: v.Token}
	if bot.request(ctx, "bridge", nil, nil) != core.ErrAuth {
		t.Fatal("bot became admin")
	}
	var list json.RawMessage
	if admin.request(ctx, "bridge", nil, &list) != nil || bytes.Contains(list, []byte(v.Token)) || !bytes.Contains(list, []byte(request.Channel)) {
		t.Fatal("unsafe or missing metadata")
	}
	fresh := filepath.Join(root, "new.json")
	if !errors.Is(saveBridgeKey(ctx, admin, request, fresh), core.ErrChanged) {
		t.Fatal("existing key overwritten")
	}
	request.Attach = false
	request.Rotate = true
	if saveBridgeKey(ctx, admin, request, file) != core.ErrInvalid {
		t.Fatal("clobbered connection file")
	}
	valid := func(core.Link, string) error { return nil }
	if a.Store.WithBridge(v.Token, valid) != nil || read(file) != v {
		t.Fatal("failed rotation invalidated working key")
	}
	if err = saveBridgeKey(ctx, admin, request, fresh); err != nil {
		t.Fatal(err)
	}
	next := read(fresh)
	if a.Store.WithBridge(v.Token, valid) != core.ErrAuth || a.Store.WithBridge(next.Token, valid) != nil {
		t.Fatal("failed rotation")
	}
	if err = admin.request(ctx, "bridge/unlink", map[string]string{"room": room.ID, "channel": request.Channel}, nil); err != nil {
		t.Fatal(err)
	}
	if a.Store.WithBridge(next.Token, valid) != core.ErrAuth {
		t.Fatal("failed revocation")
	}
}
