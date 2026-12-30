// Package chat translates platform events at the trust boundary. Provider
// credentials, raw author profiles and API errors do not cross it.
package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type button struct {
	Label  string `json:"text"`
	Action string `json:"callback_data"`
}

func buttons(n core.Notice) []button {
	if n.Join {
		return []button{{"참여 · Join", "join"}, {"철회 · Withdraw", "leave"}}
	}
	var out []button
	if n.Poll != nil {
		for i := range n.Poll.Options {
			out = append(out, button{fmt.Sprint(i + 1), fmt.Sprintf("vote:%s:%d", n.Poll.ID, i)})
		}
	}
	return out
}

var client = &http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func download(ctx context.Context, raw, host string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host != host || u.User != nil || u.Scheme != "https" {
		return nil, core.ErrDenied
	}
	timeout, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(timeout, "GET", raw, nil)
	if err != nil {
		return nil, core.ErrInvalid
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, core.ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > 8<<20 {
		return nil, core.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20+1))
	if err != nil || len(data) > 8<<20 {
		return nil, core.ErrInvalid
	}
	return data, nil
}

type Hub struct {
	Providers map[string]core.ChatProvider
	mu        sync.RWMutex
	failed    map[string]bool
	Changed   func()
}

func NewHub(discord, telegram string) *Hub {
	h := &Hub{Providers: map[string]core.ChatProvider{}, failed: map[string]bool{}}
	if discord != "" {
		bot := NewDiscord(discord)
		bot.ready = func() { h.failure(core.Discord, false) }
		h.Providers[core.Discord] = bot
	}
	if telegram != "" {
		bot := NewTelegram(telegram)
		bot.ready = func() { h.failure(core.Telegram, false) }
		h.Providers[core.Telegram] = bot
	}
	return h
}
func (h *Hub) Broadcast(ctx context.Context, r core.Room, n core.Notice) error {
	if len(r.Links) == 0 {
		return core.ErrUnavailable
	}
	send, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	done := make(chan error, len(r.Links))
	for _, l := range r.Links {
		go func() {
			p := h.Providers[l.Platform]
			if p == nil {
				done <- core.ErrUnavailable
				return
			}
			done <- p.Send(send, l, n)
		}()
	}
	delivered := 0
wait:
	for range r.Links {
		select {
		case e := <-done:
			if e == nil {
				delivered++
			}
		case <-send.Done():
			break wait
		}
	}
	switch delivered {
	case len(r.Links):
		return nil
	case 0:
		return core.ErrUnavailable
	}
	return core.ErrPartial
}
func (h *Hub) failure(name string, down bool) {
	h.mu.Lock()
	if h.failed == nil {
		h.failed = map[string]bool{}
	}
	change := h.failed[name] != down
	h.failed[name] = down
	h.mu.Unlock()
	if change && h.Changed != nil {
		h.Changed()
	}
}
func (h *Hub) Serve(ctx context.Context, receive func(context.Context, core.Incoming) error) {
	var wg sync.WaitGroup
	for name, p := range h.Providers {
		wg.Go(func() {
			delay := time.Second
			for ctx.Err() == nil {
				since := time.Now()
				err := p.Listen(ctx, receive)
				if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
					h.failure(name, true)
				}
				if time.Since(since) > time.Minute {
					delay = time.Second
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
				delay = min(delay*2, 30*time.Second)
			}
		})
	}
	wg.Wait()
}
func (h *Hub) Check(ctx context.Context, rooms []core.Room) string {
	count := 0
	for _, r := range rooms {
		for _, l := range r.Links {
			count++
			p := h.Providers[l.Platform]
			if p == nil || p.Check(ctx, l) != nil {
				return l.Platform
			}
			h.mu.RLock()
			down := h.failed[l.Platform]
			h.mu.RUnlock()
			if down {
				return l.Platform
			}
		}
	}
	if count == 0 {
		return "unconfigured"
	}
	return "ok"
}
func reply(action string, err error) string {
	if err != nil {
		return "처리 실패 · " + core.Code(err)
	}
	if action == "join" {
		return "참여 중 · Joined"
	}
	if action == "leave" {
		return "철회 완료 · Withdrawn"
	}
	if strings.HasPrefix(action, "vote:") {
		return "투표 반영 · Vote recorded"
	}
	return "OK"
}
