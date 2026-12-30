package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type bridgeFixture struct {
	t          *testing.T
	s          *core.Store
	h          *Hub
	r          core.Room
	handler    http.Handler
	key, other string
}

type bridgeResult struct {
	OK, Duplicate bool
	Reply, Error  string
	Notices       []bridgeNotice
}

const actor = "U42:test.9"

func newBridgeFixture(t *testing.T) *bridgeFixture {
	t.Helper()
	s, err := core.OpenStore(t.TempDir())
	must(t, err)
	t.Cleanup(func() { s.Close() })
	r := core.Room{ID: core.ID(), Name: "Ocean", Language: "en", Links: []core.Link{
		{Platform: core.Bridge, Channel: "external-1"},
		{Platform: core.Bridge, Channel: "external-2"},
	}}
	must(t, s.SaveRoom(r))
	must(t, s.BeginWaiting(r.ID, struct{}{}, time.Now()))
	r, err = s.Room(r.ID)
	must(t, err)
	h := NewHub("", "")
	h.AddBridge(s, 41771)
	// An external actor never becomes an admin, even if a digest matches.
	id := s.Vault.Account(core.Bridge, s.Vault.Hash("bridge-actor", r.Links[0].Channel, actor))
	receiver := NewHandler(s, h, []string{id})
	receiver.DockerStatus = func() core.DockerStatus { return core.DockerMissing }
	b := h.Providers[core.Bridge].(*Bridge)
	f := &bridgeFixture{t: t, s: s, h: h, r: r, handler: b.handler(receiver.Receive)}
	f.key, err = s.IssueBridgeKey(r.ID, r.Links[0].Channel, false)
	must(t, err)
	f.other, err = s.IssueBridgeKey(r.ID, r.Links[1].Channel, false)
	must(t, err)
	return f
}

func (f *bridgeFixture) post(key, path string, body any, code int, edit ...func(*http.Request)) bridgeResult {
	f.t.Helper()
	var raw []byte
	if text, ok := body.(string); ok {
		raw = []byte(text)
	} else {
		var err error
		raw, err = json.Marshal(body)
		must(f.t, err)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:41771/"+path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	for _, fn := range edit {
		fn(r)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != code || w.Header().Get("Cache-Control") != "no-store" || bytes.Contains(w.Body.Bytes(), []byte(f.key)) {
		f.t.Fatalf("unexpected response for %s: HTTP %d, want %d", path, w.Code, code)
	}
	var out bridgeResult
	must(f.t, json.Unmarshal(w.Body.Bytes(), &out))
	if out.OK != (code == 200) || (code != 200 && out.Error == "") {
		f.t.Fatal("invalid result shape")
	}
	return out
}

func (f *bridgeFixture) event(key, id, text string) bridgeResult {
	f.t.Helper()
	return f.post(key, "v1/events", bridgeEvent{ID: id, Author: actor, At: time.Now().UnixMilli(), Text: text}, 200)
}

func (f *bridgeFixture) poll(key string, ids ...string) []bridgeNotice {
	f.t.Helper()
	items := f.post(key, "v1/poll", map[string]any{"ack": ids}, 200).Notices
	if items == nil {
		f.t.Fatal("notices must be an array")
	}
	return items
}

func (f *bridgeFixture) count(want int) {
	f.t.Helper()
	st, err := f.s.Waiting(f.r.ID, time.Now())
	must(f.t, err)
	if st == nil || st.Count != want {
		f.t.Fatalf("unexpected waiting count, want %d", want)
	}
}

func TestBridgeHTTPBoundary(t *testing.T) {
	f := newBridgeFixture(t)
	f.post("", "v1/poll", "{}", 401)
	f.post("acogb_bridge_"+strings.Repeat("0", 64), "v1/poll", "{}", 401)
	f.post(f.key, "v1/poll", "{}", 401, func(r *http.Request) { r.Header.Add("Authorization", "Bearer "+f.other) })
	f.post(f.key, "api/config", "{}", 404)
	f.post(f.key, "v1/poll", "{}", 403, func(r *http.Request) { r.Host = "example.org" })
	f.post(f.key, "v1/poll", "{}", 403, func(r *http.Request) { r.Header.Set("Origin", "http://localhost") })
	f.post(f.key, "v1/poll?room=1", "{}", 403)
	f.post(f.key, "v1/poll", "{}", 405, func(r *http.Request) { r.Method = "GET" })
	f.post(f.key, "v1/poll", "{}", 415, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
	for _, raw := range []string{`null`, `{}{}`, `{"room":"a"}`, `{"ack":["/"]}`, strings.Repeat(" ", 32768) + "{}"} {
		f.post(f.key, "v1/poll", raw, 400)
	}
	f.post(f.key, "v1/poll", map[string]any{"ack": make([]string, 21)}, 400)
	for _, field := range []string{"room", "link", "platform", "channel", "role", "admin", "image"} {
		f.post(f.key, "v1/events", map[string]any{"id": "x", "author": actor, "at": time.Now().UnixMilli(), "text": "hello", field: "ignored"}, 400)
	}
	now := time.Now()
	for _, ev := range []bridgeEvent{
		{ID: "x", Author: actor, Text: "no timestamp"},
		{ID: "x", Author: " ", Text: "hi", At: now.UnixMilli()},
		{ID: "x", Author: actor, Text: "hi", Action: "join", At: now.UnixMilli()},
		{ID: "x", Author: actor, Action: "link", At: now.UnixMilli()},
		{ID: "x", Author: actor, Action: "join", At: now.Add(-6 * time.Minute).UnixMilli()},
		{ID: "x", Author: actor, Text: "!agree", At: now.Add(-6 * time.Minute).UnixMilli()},
		{ID: "x", Author: actor, Text: "late", At: now.Add(-49 * time.Hour).UnixMilli()},
		{ID: "x", Author: actor, Text: "future", At: now.Add(2 * time.Minute).UnixMilli()},
		{ID: "x", Author: actor, Text: "!vote 123 0", At: now.UnixMilli()},
		{ID: "x", Author: actor, Text: strings.Repeat("x", 16001), At: now.UnixMilli()},
	} {
		f.post(f.key, "v1/events", ev, 400)
	}
	if f.s.BridgeStatus(f.r.Links[0], now).Connected {
		t.Fatal("bad request reported as polling")
	}
}

func TestBridgeConsentDeliveryAndWithdrawal(t *testing.T) {
	f := newBridgeFixture(t)
	f.post(f.key, "v1/events", bridgeEvent{ID: "bot", Author: actor, Bot: true, Text: "!agree", At: time.Now().UnixMilli()}, 200)
	f.event(f.key, "one", "ignored")
	f.event(f.key, "inv", "!join")
	f.event(f.key, "two", "still ignored")
	f.count(0)
	v := f.poll(f.key)
	if len(v) != 1 || len(v[0].Actions) != 2 || v[0].Actions[0].Action != "join" || !strings.Contains(v[0].Text, "!agree") {
		t.Fatal("consent invitation")
	}
	if len(f.poll(f.other, v[0].ID)) != 0 {
		t.Fatal("other channel read notices")
	}
	again := f.poll(f.key)
	if len(again) != 1 || again[0].ID != v[0].ID || len(f.poll(f.key, v[0].ID)) != 0 {
		t.Fatal("ack boundary or redelivery")
	}
	if !strings.Contains(f.event(f.key, "accept", "!agree").Reply, "Joined") {
		t.Fatal("missing consent reply")
	}
	f.post(f.key, "v1/events", bridgeEvent{ID: "delayed", Author: actor, Text: "before consent", At: time.Now().Add(-time.Minute).UnixMilli()}, 200)
	f.event(f.other, "one", "wrong chat")
	f.event(f.key, "one", "ignored retry")
	f.count(0)
	f.event(f.key, "three", "first idea")
	if !f.event(f.key, "three", "retry").Duplicate {
		t.Fatal("duplicate not acknowledged")
	}
	f.count(1)
	f.event(f.key, "role", "!room-rules changed")
	f.event(f.key, "status", "!status")
	f.event(f.key, "help", "!help")
	n := f.poll(f.key)
	if len(n) != 3 || !strings.Contains(n[0].Text, "denied") || !strings.Contains(n[1].Text, "Docker") || !strings.Contains(n[2].Text, "!agree") || strings.Contains(n[2].Text, "room-rules") {
		t.Fatal("role, status or help")
	}
	if !strings.Contains(f.event(f.key, "out", "!leave").Reply, "Withdrawn") {
		t.Fatal("withdrawal reply")
	}
	f.count(0)
	if !f.event(f.key, "accept", "!agree").Duplicate {
		t.Fatal("replayed consent")
	}
	f.event(f.key, "four", "withdrawn")
	f.count(0)
	f.event(f.key, "again", "/agree")
	f.event(f.key, "five", "new idea")
	f.count(1)
}

func TestBridgeGameAndVote(t *testing.T) {
	f := newBridgeFixture(t)
	f.post(f.key, "v1/events", bridgeEvent{ID: "agree", Author: actor, At: time.Now().UnixMilli(), Action: "join"}, 200)
	f.post(f.key, "v1/events", bridgeEvent{ID: "idea", Author: actor, At: time.Now().UnixMilli(), Text: actor + " Diver wants a reef", Names: []string{"Diver"}}, 200)
	f.count(1)
	now := time.Now()
	must(t, f.s.Apply(core.Admin, core.Action{Room: f.r.ID, Kind: "start-game", Value: "Ocean Game", Window: &core.StartWindow{Unit: "all"}}, now))
	j, err := f.s.Claim(now)
	must(t, err)
	var text string
	must(t, f.s.Ideas(t.Context(), j, 5000, func(ideas []core.Idea) error {
		for _, idea := range ideas {
			text += idea.Text
		}
		return nil
	}))
	if !strings.Contains(text, "reef") || strings.Contains(text, "Diver") || strings.Contains(text, actor) {
		t.Fatal("unfiltered project material")
	}
	p, err := f.s.StartPoll(j, f.r.ID, core.Question{Prompt: "Which color?", Options: []string{"Blue", "Red"}}, now)
	must(t, err)
	n := core.Notice{Text: p.Prompt, Poll: &p}
	if !errors.Is(f.h.Broadcast(t.Context(), f.r, n), core.ErrUnavailable) {
		t.Fatal("no active poller")
	}
	f.poll(f.key)
	f.poll(f.other)
	must(t, f.h.Broadcast(t.Context(), f.r, n))
	v := f.poll(f.key)
	if len(v) != 1 || len(v[0].Actions) != 2 || !strings.Contains(v[0].Text, "!vote "+p.ID) || v[0].Until != p.Until {
		t.Fatal("vote announcement")
	}
	f.post(f.key, "v1/events", bridgeEvent{ID: "button", Author: actor, At: time.Now().UnixMilli(), Action: v[0].Actions[0].Action}, 200)
	if f.event(f.key, "vote", "!vote "+p.ID+" 2").Reply == "" {
		t.Fatal("vote reply")
	}
	f.event(f.other, "vote", "/vote "+p.ID+" 2")
	state, err := f.s.Poll(j.Project)
	must(t, err)
	if state.Counts[0] != 0 || state.Counts[1] != 2 {
		t.Fatal("vote replacement or channel separation")
	}
	if f.s.ClosePoll(p, false, time.Now()) != 1 || len(f.poll(f.key)) != 0 || len(f.poll(f.other)) != 0 {
		t.Fatal("closed poll")
	}
	f.post(f.key, "v1/events", bridgeEvent{ID: "late", Author: actor, At: time.Now().UnixMilli(), Action: v[0].Actions[0].Action}, 400)
}

func TestBridgeRetryOnFailure(t *testing.T) {
	f := newBridgeFixture(t)
	calls := 0
	f.handler = f.h.Providers[core.Bridge].(*Bridge).handler(func(context.Context, core.Incoming) error {
		calls++
		if calls == 1 {
			return core.ErrUnavailable
		}
		return nil
	})
	f.post(f.key, "v1/events", bridgeEvent{ID: "retry", Author: actor, At: time.Now().UnixMilli(), Text: "hello"}, 503)
	if f.event(f.key, "retry", "hello").Duplicate || !f.event(f.key, "retry", "hello").Duplicate || calls != 2 {
		t.Fatal("failed requests must allow retry")
	}
}
