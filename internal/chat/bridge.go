package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// Bridge has its own loopback listener. A bot key never opens the local
// console, and an administrator cookie cannot post chat events here.
type Bridge struct {
	store     *core.Store
	address   string
	ready     func()
	online    func()
	listening atomic.Bool
}

func (h *Hub) BridgeListening(port int) bool {
	b, ok := h.Providers[core.Bridge].(*Bridge)
	return ok && b.address == fmt.Sprintf("127.0.0.1:%d", port) && b.listening.Load()
}

func (h *Hub) AddBridge(s *core.Store, port int) {
	h.Providers[core.Bridge] = &Bridge{
		store: s, address: fmt.Sprintf("127.0.0.1:%d", port),
		ready: func() { h.failure(core.Bridge, false) },
		online: func() {
			if h.Changed != nil {
				h.Changed()
			}
		},
	}
}

func (*Bridge) Name() string                                            { return core.Bridge }
func (*Bridge) Member(context.Context, core.Link, string) (bool, error) { return false, core.ErrDenied }
func (b *Bridge) Check(_ context.Context, l core.Link) error {
	if !b.store.BridgeStatus(l, time.Now()).Connected {
		return core.ErrUnavailable
	}
	return nil
}
func (b *Bridge) Send(ctx context.Context, l core.Link, n core.Notice) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.store.EnqueueBridge(l, n, time.Now())
}

type receiveEvent func(context.Context, core.Incoming) error

func (b *Bridge) Listen(ctx context.Context, receive func(context.Context, core.Incoming) error) error {
	ln, err := net.Listen("tcp4", b.address)
	if err != nil {
		return core.ErrUnavailable
	}
	srv := &http.Server{
		Handler: b.handler(receive), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 25 * time.Second, MaxHeaderBytes: 8192,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ErrorLog:    log.New(io.Discard, "", 0),
	}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	b.listening.Store(true)
	defer b.listening.Store(false)
	b.ready()
	if err = srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return core.ErrUnavailable
	}
	return ctx.Err()
}

type bridgeEvent struct {
	ID     string   `json:"id"`
	Author string   `json:"author"`
	At     int64    `json:"at"`
	Text   string   `json:"text"`
	Action string   `json:"action"`
	Bot    bool     `json:"bot"`
	Names  []string `json:"names"`
}

type bridgeButton struct {
	Label  string `json:"label"`
	Action string `json:"action"`
}

type bridgeNotice struct {
	ID      string         `json:"id"`
	Text    string         `json:"text"`
	Actions []bridgeButton `json:"actions,omitempty"`
	Until   int64          `json:"until,omitempty"`
}

func bridgeNotices(items []core.BridgeDelivery, lang string) []bridgeNotice {
	out := make([]bridgeNotice, 0, len(items))
	for _, item := range items {
		n := item.Notice
		v := bridgeNotice{ID: item.ID, Text: n.Text}
		for _, b := range buttons(n) {
			v.Actions = append(v.Actions, bridgeButton{b.Label, b.Action})
		}
		if n.Join {
			v.Text += core.Local(lang, "\n참여에 동의하면 !agree · 철회는 !leave", "\nReply !agree to consent or !leave to withdraw.")
		}
		if n.Poll != nil {
			v.Until = n.Poll.Until
			v.Text += "\n!vote " + n.Poll.ID + core.Local(lang, " 보기번호", " option-number")
		}
		out = append(out, v)
	}
	return out
}

var externalID = regexp.MustCompile(`^[A-Za-z0-9_.:@+-]{1,128}$`)
var voteAction = regexp.MustCompile(`^vote:[a-f0-9]{18}:[0-4]$`)

func (ev bridgeEvent) incoming(s *core.Store, l core.Link, now time.Time) (core.Incoming, error) {
	in := core.Incoming{Link: l, ID: ev.ID, At: time.UnixMilli(ev.At), Text: strings.TrimSpace(ev.Text), Action: ev.Action, Bot: ev.Bot}
	if !externalID.MatchString(ev.ID) || !externalID.MatchString(ev.Author) ||
		len(ev.Text) > 16000 || len(ev.Names) > 16 || (in.Action == "") == (in.Text == "") {
		return in, core.ErrInvalid
	}
	for _, name := range ev.Names {
		if len(name) > 256 {
			return in, core.ErrInvalid
		}
	}
	in.Author = s.Vault.Hash("bridge-actor", l.Channel, ev.Author)
	in.Names = append(ev.Names, ev.Author)
	// Text-only clients don't need to emulate buttons.
	if in.Text == "!agree" || in.Text == "/agree" {
		in.Action, in.Text = "join", ""
	} else if in.Text == "!leave" || in.Text == "/leave" {
		in.Action, in.Text = "leave", ""
	} else if parts := strings.Fields(in.Text); len(parts) > 0 && (parts[0] == "!vote" || parts[0] == "/vote") {
		if len(parts) != 3 {
			return in, core.ErrInvalid
		}
		n, err := strconv.Atoi(parts[2])
		if err != nil || n < 1 || n > 5 {
			return in, core.ErrInvalid
		}
		in.Action, in.Text = fmt.Sprintf("vote:%s:%d", parts[1], n-1), ""
	}
	if in.Action != "" && in.Action != "join" && in.Action != "leave" && !voteAction.MatchString(in.Action) {
		return in, core.ErrInvalid
	}
	window := 48 * time.Hour
	if in.Action != "" || strings.HasPrefix(in.Text, "!") || strings.HasPrefix(in.Text, "/") {
		window = 5 * time.Minute
	}
	if in.At.Before(now.Add(-window)) || in.At.After(now.Add(time.Minute)) {
		return in, core.ErrExpired
	}
	return in, nil
}

func decodeBridge(r *http.Request, v any) error {
	body, err := io.ReadAll(r.Body)
	body = bytes.TrimSpace(body)
	if err != nil || len(body) == 0 || body[0] != '{' {
		return core.ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return core.ErrInvalid
	}
	return nil
}

func (b *Bridge) handler(receive receiveEvent) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		fail := func(code int, err error) {
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": core.Code(err)})
		}
		if r.Host != b.address || r.Header.Get("Origin") != "" || r.URL.RawQuery != "" {
			fail(403, core.ErrDenied)
			return
		}
		if r.URL.Path != "/v1/events" && r.URL.Path != "/v1/poll" {
			fail(404, core.ErrUnknown)
			return
		}
		if r.Method != http.MethodPost {
			fail(405, core.ErrInvalid)
			return
		}
		if media, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); !strings.EqualFold(strings.TrimSpace(media), "application/json") {
			fail(415, core.ErrInvalid)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || len(r.Header.Values("Authorization")) != 1 {
			fail(401, core.ErrAuth)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		var ev bridgeEvent
		var poll struct {
			Ack []string `json:"ack"`
		}
		var input any = &ev
		if r.URL.Path == "/v1/poll" {
			input = &poll
		}
		// Read the bounded body before locking a binding, so a slow client
		// cannot delay revocation or a local room edit.
		if err := decodeBridge(r, input); err != nil {
			fail(400, err)
			return
		}
		out := map[string]any{"ok": true}
		err := b.store.WithBridge(token, func(l core.Link, lang string) error {
			now := time.Now()
			if r.URL.Path == "/v1/poll" {
				items, connected, err := b.store.PollBridge(l, poll.Ack, now)
				if err != nil {
					return err
				}
				if connected && b.online != nil {
					b.online()
				}
				out["notices"] = bridgeNotices(items, lang)
				return nil
			}
			in, err := ev.incoming(b.store, l, now)
			if err != nil {
				return err
			}
			if in.Bot {
				return nil
			}
			duplicate, err := b.store.BridgeEvent(l, in.ID, now, func() error { return receive(r.Context(), in) })
			if err != nil {
				return err
			}
			out["duplicate"] = duplicate
			if !duplicate && in.Action != "" {
				out["reply"] = reply(in.Action, nil)
			}
			return nil
		})
		if err != nil {
			switch {
			case errors.Is(err, core.ErrAuth):
				fail(401, err)
			case errors.Is(err, core.ErrDenied):
				fail(403, err)
			case errors.Is(err, core.ErrInvalid), errors.Is(err, core.ErrExpired):
				fail(400, err)
			default:
				fail(503, core.ErrUnavailable)
			}
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	})
}
