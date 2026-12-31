package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	d "github.com/bwmarrin/discordgo"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func chatRoom(t *testing.T) (*Handler, core.Room, core.Project, *recorder, *recorder) {
	s, err := core.OpenStore(t.TempDir())
	must(t, err)
	t.Cleanup(func() { s.Close() })
	r := core.Room{ID: core.ID(), Language: "en", Name: "Night", Links: []core.Link{{Platform: core.Discord, Channel: "12345", Guild: "99"}, {Platform: core.Telegram, Channel: "-97999", TelegramApproved: true}}}
	must(t, s.SaveRoom(r))
	p := core.NewProject(r.ID, "Farm")
	must(t, s.SaveProject(p, time.Now()))
	r, err = s.Room(r.ID)
	must(t, err)
	discord, telegram := &recorder{}, &recorder{}
	h := NewHandler(s, &Hub{Providers: map[string]core.ChatProvider{core.Discord: discord, core.Telegram: telegram}}, []string{s.Vault.Account(core.Discord, "42")})
	must(t, h.Receive(t.Context(), core.Incoming{Link: r.Links[0], Author: "42", Action: "join"}))
	return h, r, p, discord, telegram
}

func TestPausedGameRepliesOnlyToItsTag(t *testing.T) {
	h, r, p, discord, _ := chatRoom(t)
	must(t, h.Store.Apply(core.Owner, core.Action{Room: r.ID, Project: p.ID, Kind: "pause"}, time.Now()))
	say := func(text string) {
		must(t, h.Receive(t.Context(), core.Incoming{Link: r.Links[0], Author: "42", ID: core.ID(), Text: text, At: time.Now()}))
	}
	say("lunch?")
	say("sure")
	if len(discord.sent) != 0 {
		t.Fatal("bot interrupted ordinary conversation", discord.sent)
	}
	say("[Farm] pears")
	if len(discord.sent) != 1 {
		t.Fatal("tagged idea dropped without a reply", discord.sent)
	}
}

func TestMistypedGameNameGetsReply(t *testing.T) {
	h, r, _, discord, _ := chatRoom(t)
	for _, text := range []string{"!play jazz", "!pause Frm"} {
		must(t, h.Receive(t.Context(), core.Incoming{Link: r.Links[0], Author: "42", ID: core.ID(), Text: text}))
	}
	if len(discord.sent) != 1 || !strings.Contains(discord.sent[0], core.ErrUnknown.Error()) {
		t.Fatal("expected one reply, to the known command", discord.sent)
	}
}

func TestVoteContinuesWhenOneChatIsDown(t *testing.T) {
	for _, tc := range []struct {
		name string
		down int
		open bool
	}{{"one chat", 1, true}, {"every chat", 2, false}} {
		t.Run(tc.name, func(t *testing.T) {
			h, r, p, discord, telegram := chatRoom(t)
			telegram.broken, discord.broken = true, tc.down == 2
			now := time.Now()
			must(t, h.Receive(t.Context(), core.Incoming{Link: r.Links[0], Author: "42", ID: "m", Text: "idea", At: now.Add(time.Second)}))
			_, err := h.Store.Advance(now.Add(21 * time.Minute))
			must(t, err)
			j, err := h.Store.Claim(now.Add(21 * time.Minute))
			must(t, err)
			ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
			defer stop()
			q := core.Question{Prompt: "Sea or sky?", Options: []string{"Sea", "Sky"}, Recommend: 1}
			sent := make(chan error, 1)
			done := make(chan int, 1)
			go func() {
				done <- h.Store.Ask(ctx, j, r, p.Name, q, func(ctx context.Context, r core.Room, n core.Notice) error {
					err := h.Hub.Broadcast(ctx, r, n)
					sent <- err
					return err
				})
			}()
			if err := <-sent; !errors.Is(err, core.ErrUnavailable) || errors.Is(err, core.ErrPartial) != tc.open {
				t.Fatal("wrong delivery result", err)
			}
			select {
			case <-done:
				if tc.open {
					t.Fatal("vote ended for the connected chat")
				}
			case <-time.After(300 * time.Millisecond):
				if !tc.open {
					t.Fatal("nobody can vote, yet the job waits")
				}
				stop()
				<-done
			}
		})
	}
}

func TestBotMessagesAreNotCollected(t *testing.T) {
	h, r, p, _, _ := chatRoom(t)
	now := time.Now()
	// Consent makes the sender the only difference between the messages.
	must(t, h.Receive(t.Context(), core.Incoming{Link: r.Links[1], Author: "42", Action: "join"}))
	discord := func(id string, author d.User, webhook string) core.Incoming {
		author.ID = "42"
		return fromDiscord(&d.Message{ID: id, GuildID: "99", ChannelID: "12345", Timestamp: now.Add(time.Second), Author: &author, WebhookID: webhook, Content: "pears"})
	}
	telegram := func(id int64, bot bool) core.Incoming {
		m := &tgMessage{ID: id, Date: now.Unix() + 1, From: tgUser{ID: 42, Bot: bot}, Text: "moon"}
		m.Chat.ID, m.Chat.Type = -97999, "group"
		in, _ := NewTelegram("").decode(tgUpdate{Message: m})
		return in
	}
	for _, in := range []core.Incoming{discord("1", d.User{Bot: true}, ""), discord("2", d.User{}, "77"), telegram(1, true), discord("3", d.User{}, ""), telegram(2, false)} {
		must(t, h.Receive(t.Context(), in))
	}
	later := now.Add(21 * time.Minute)
	cycles, err := h.Store.Advance(later)
	must(t, err)
	if len(cycles) != 1 || cycles[0].Project.ID != p.ID || cycles[0].Count != 2 {
		t.Fatal("expected only the two messages from people", cycles)
	}
}
