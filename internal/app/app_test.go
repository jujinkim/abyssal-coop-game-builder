package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/console"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func setup(t *testing.T) *App {
	a, e := Open(t.TempDir())
	must(t, e)
	t.Cleanup(func() { a.Store.Close() })
	return a
}
func TestLoopbackAndSavedSettings(t *testing.T) {
	a := setup(t)
	l := &Local{App: a, Host: "127.0.0.1:41234", Token: core.ID()}
	call := func(path, host, origin, key string, data any) *httptest.ResponseRecorder {
		method := "GET"
		if data != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, "http://"+host+"/api/"+path, strings.NewReader(stringJSON(data)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		if key != "" {
			req.AddCookie(&http.Cookie{Name: "acogb", Value: key})
		}
		out := httptest.NewRecorder()
		l.ServeHTTP(out, req)
		return out
	}
	origin := "http://" + l.Host
	if r := call("state", l.Host, "", "", nil); r.Code != 401 {
		t.Fatal("unauthenticated state")
	}
	if r := call("state", "malicious.invalid", "", l.Token, nil); r.Code != 403 {
		t.Fatal("unexpected Host")
	}
	if r := call("config", l.Host, "https://game.example", l.Token, struct{}{}); r.Code != 403 {
		t.Fatal("cross-site POST")
	}
	if r := call("session", l.Host, origin, "", map[string]any{"key": l.Token}); r.Code != 200 || !r.Result().Cookies()[0].HttpOnly {
		t.Fatal("session")
	}
	set := a.Config().Settings
	set.Step = 3
	secret := "synthetic-test-fixture"
	r := call("config", l.Host, origin, l.Token, map[string]any{"settings": set, "secrets": map[string]string{"discord": secret}})
	if r.Code != 200 || strings.Contains(r.Body.String(), secret) {
		t.Fatal("settings exposed")
	}
	for _, name := range []string{"state.db", "state.db-wal"} {
		data, e := os.ReadFile(filepath.Join(a.Root, name))
		must(t, e)
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("plaintext token")
		}
	}
	must(t, a.Store.Close())
	reopened, e := Open(a.Root)
	must(t, e)
	defer reopened.Store.Close()
	c := reopened.Config()
	if c.Step != 3 || c.Secrets["discord"] != secret || c.Enabled {
		t.Fatal("failed to resume setup")
	}
}
func TestPairOnlyChosenRoomAndRole(t *testing.T) {
	a := setup(t)
	c := a.Config()
	c.Secrets["discord"] = "local-bot-secret"
	must(t, a.persist(c))
	pair, e := a.BeginPair("discord")
	must(t, e)
	link := core.Link{Platform: core.Discord, Channel: "41234567890", Guild: "234"}
	in := core.Incoming{Link: link, Author: "81234567891", Text: "!link " + pair.Code}
	if !a.capture(in) {
		t.Fatal("missing pairing command")
	}
	in.Author = "999"
	a.capture(in)
	r, e := a.SaveRoom(RoomChange{Room: core.Room{Name: "Algae", Language: "en", Links: []core.Link{link}}, PairCodes: map[string]string{link.Key(): pair.Code}})
	must(t, e)
	if a.Pair().Code != "" || len(a.Config().Admins) != 1 || a.Config().Admins[0] != a.Store.Vault.Account(core.Discord, "81234567891") {
		t.Fatal("pairing was replayed")
	}
	p := core.NewProject(r.ID, "Garden")
	must(t, a.Store.SaveProject(p, time.Now()))
	data, _, e := a.cloudBody(a.Config(), nil, "")
	must(t, e)
	for _, bad := range []string{"81234567891", "local-bot-secret", "control.json"} {
		if bytes.Contains(data, []byte(bad)) {
			t.Fatal("private data in sync")
		}
	}
	var state struct {
		Snapshot json.RawMessage `json:"snapshot"`
	}
	must(t, json.Unmarshal(data, &state))
	if bytes.Contains(state.Snapshot, []byte(link.Channel)) || bytes.Contains(state.Snapshot, []byte(a.Config().Admins[0])) {
		t.Fatal("authorization data exposed")
	}
	if _, err := a.SaveRoom(RoomChange{Room: r, PairCodes: map[string]string{link.Key(): pair.Code}}); err != core.ErrExpired {
		t.Fatal("pair not single use")
	}
}
func TestRoomFormKeepsLaterDefaultGame(t *testing.T) {
	a := setup(t)
	form, err := a.SaveRoom(RoomChange{Room: core.Room{Name: "Algae", Language: "en", Links: []core.Link{{Platform: core.Discord, Channel: "31415926535", Guild: "123"}}}})
	must(t, err)
	first, second := core.NewProject(form.ID, "Farm"), core.NewProject(form.ID, "Sky")
	must(t, a.Store.SaveProject(first, time.Now()))
	form.Default = first.ID
	must(t, a.Store.SaveProject(second, time.Now()))
	must(t, a.Store.Apply(core.Owner, core.Action{Room: form.ID, Project: second.ID, Kind: "default"}, time.Now()))
	form.Name = "Kelp"
	_, err = a.SaveRoom(RoomChange{Room: form})
	must(t, err)
	r, err := a.Store.Room(form.ID)
	must(t, err)
	if r.Name != "Kelp" || r.Default != second.ID {
		t.Fatal("saving an older form reverted the default game", r.Name, r.Default)
	}
}

func TestGeneratedServiceEscaping(t *testing.T) {
	unit := unitFile("/opt/ACOGB %test", "/home/user dir", "/a:/b")
	if !strings.Contains(unit, `"/opt/ACOGB %%test" --data "/home/user dir" serve`) {
		t.Fatal(unit)
	}
	plist := launchFile("/Mac & OS", "data", "/bin")
	if !strings.Contains(plist, "Mac &amp; OS") {
		t.Fatal(plist)
	}
}
func TestProvisioningFiles(t *testing.T) {
	if os.Getenv("ACOGB_WORKER_TEST") != "1" {
		t.Skip("run npm run build first")
	}
	if _, err := console.Bundle("dashboard.mjs"); err != nil {
		t.Fatal("missing embedded Worker")
	}
	a := setup(t)
	c := a.Config()
	dir := t.TempDir()
	c.Secrets["discord"] = "local-only-credential"
	must(t, a.packageCloud(dir, "acogb-db-test", "00000000-0000-4000-8000-000000000001", c))
	w := a.Wrangler(c)
	w.Bin, _ = filepath.Abs("../../node_modules/.bin/wrangler")
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	for _, name := range []string{"dashboard", "monitor"} {
		data, err := os.ReadFile(filepath.Join(dir, name+".jsonc"))
		must(t, err)
		if bytes.Contains(data, []byte(c.Secrets["discord"])) {
			t.Fatal("credential in config")
		}
		cmd := w.Command(ctx, dir, "deploy", "--dry-run", "--config", name+".jsonc", "--no-bundle", "--secrets-file", name+".secret.json")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("dry run %s: %s", name, out)
		}
	}
}

func TestCombinedPairingAndAdminRevocation(t *testing.T) {
	a := setup(t)
	c := a.Config()
	c.Secrets["discord"] = "local-discord-credential"
	c.Secrets["telegram"] = "local-telegram-credential"
	must(t, a.persist(c))
	links := []core.Link{{Platform: core.Discord, Channel: "501", Guild: "511"}, {Platform: core.Telegram, Channel: "-601"}}
	codes := map[string]string{}
	for _, l := range links {
		pair, e := a.BeginPair(l.Platform)
		must(t, e)
		a.capture(core.Incoming{Link: l, Author: "401", Text: "!link " + pair.Code})
		codes[l.Key()] = pair.Code
	}
	r, e := a.SaveRoom(RoomChange{Room: core.Room{Name: "Joint", Language: "ko", Links: links}, PairCodes: codes})
	must(t, e)
	if len(a.Config().Admins) != 2 {
		t.Fatal("lost a pairing")
	}
	must(t, a.SetAdmin(core.Discord, "401", false))
	if len(a.Config().Admins) != 1 || a.Config().Admins[0] != a.Store.Vault.Account(core.Telegram, "401") {
		t.Fatal("platform mixup")
	}
	if _, e = a.SaveRoom(RoomChange{Room: r, PairCodes: codes}); e != core.ErrExpired {
		t.Fatal("consumed code accepted")
	}
}
