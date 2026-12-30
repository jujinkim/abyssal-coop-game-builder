package chat

import (
	"context"
	"strings"
	"time"

	d "github.com/bwmarrin/discordgo"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type Discord struct {
	session *d.Session
	ready   func()
}

func NewDiscord(token string) *Discord {
	s, _ := d.New("Bot " + token)
	s.Identify.Intents = d.IntentsGuilds | d.IntentsGuildMessages | d.IntentsMessageContent
	s.LogLevel = -1
	s.SyncEvents = true
	s.StateEnabled = false
	s.ShouldReconnectOnError = false
	s.Client.Timeout = 12 * time.Second
	return &Discord{session: s}
}
func (*Discord) Name() string { return core.Discord }
func fromDiscord(m *d.Message) core.Incoming {
	in := core.Incoming{Link: core.Link{Platform: core.Discord, Channel: m.ChannelID, Guild: m.GuildID}, ID: m.ID, At: m.Timestamp, Text: m.Content}
	if m.Author == nil || m.Author.Bot || m.WebhookID != "" || m.GuildID == "" || m.Type != d.MessageTypeDefault && m.Type != d.MessageTypeReply {
		in.Bot = true
		return in
	}
	in.Author = m.Author.ID
	in.Names = []string{m.Author.Username, m.Author.GlobalName}
	if m.Member != nil {
		in.Names = append(in.Names, m.Member.Nick)
	}
	for _, u := range m.Mentions {
		if u != nil {
			in.Names = append(in.Names, u.Username, u.GlobalName)
		}
	}
	var raw string
	for _, a := range m.Attachments {
		if a != nil && a.Size <= 8<<20 && strings.HasPrefix(a.ContentType, "image/") {
			raw = a.URL
			break
		}
	}
	if raw == "" && len(m.StickerItems) > 0 && m.StickerItems[0] != nil {
		sticker := m.StickerItems[0]
		ext := ".png"
		if sticker.FormatType == d.StickerFormatTypeGIF {
			ext = ".gif"
		}
		raw = "https://cdn.discordapp.com/stickers/" + sticker.ID + ext
	}
	if raw != "" {
		in.Image = func(ctx context.Context) ([]byte, error) { return download(ctx, raw, "cdn.discordapp.com") }
	}
	return in
}
func (p *Discord) Listen(ctx context.Context, receive func(context.Context, core.Incoming) error) error {
	s := p.session
	// Preserve Gateway ordering. Backpressure caps memory when media is slow.
	events := make(chan core.Incoming, 128)
	ended := make(chan struct{}, 1)
	off := s.AddHandler(func(_ *d.Session, m *d.MessageCreate) {
		if m.Message == nil {
			return
		}
		in := fromDiscord(m.Message)
		if !in.Bot {
			select {
			case events <- in:
			case <-ctx.Done():
			}
		}
	})
	defer off()
	stop := s.AddHandler(func(_ *d.Session, _ *d.Disconnect) {
		select {
		case ended <- struct{}{}:
		default:
		}
	})
	defer stop()
	click := s.AddHandler(func(s *d.Session, i *d.InteractionCreate) {
		if i.Type != d.InteractionMessageComponent || i.Member == nil || i.Member.User == nil || i.Member.User.Bot {
			return
		}
		action := i.MessageComponentData().CustomID
		err := receive(ctx, core.Incoming{Link: core.Link{Platform: core.Discord, Guild: i.GuildID, Channel: i.ChannelID}, Author: i.Member.User.ID, ID: i.ID, Action: action, At: time.Now()})
		_ = s.InteractionRespond(i.Interaction, &d.InteractionResponse{Type: d.InteractionResponseChannelMessageWithSource, Data: &d.InteractionResponseData{Content: reply(action, err), Flags: d.MessageFlagsEphemeral}}, d.WithContext(ctx))
	})
	defer click()
	if err := s.Open(); err != nil {
		return core.ErrUnavailable
	}
	defer s.Close()
	if p.ready != nil {
		p.ready()
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ended:
			return core.ErrUnavailable
		case in := <-events:
			_ = receive(ctx, in)
		}
	}
}
func (p *Discord) Send(ctx context.Context, l core.Link, n core.Notice) error {
	msg := &d.MessageSend{Content: core.Truncate(n.Text, 1900), AllowedMentions: &d.MessageAllowedMentions{Parse: []d.AllowedMentionType{}}}
	row := d.ActionsRow{}
	for _, b := range buttons(n) {
		row.Components = append(row.Components, d.Button{Label: b.Label, Style: d.PrimaryButton, CustomID: b.Action})
	}
	if len(row.Components) > 0 {
		msg.Components = []d.MessageComponent{row}
	}
	if _, err := p.session.ChannelMessageSendComplex(l.Channel, msg, d.WithContext(ctx)); err != nil {
		return core.ErrUnavailable
	}
	return nil
}
func (p *Discord) Member(ctx context.Context, l core.Link, user string) (bool, error) {
	perms, err := p.session.UserChannelPermissions(user, l.Channel, d.WithContext(ctx))
	if err != nil {
		return false, core.ErrDenied
	}
	return perms&d.PermissionViewChannel != 0, nil
}
func (p *Discord) Check(ctx context.Context, l core.Link) error {
	opt := d.WithContext(ctx)
	self, err := p.session.User("@me", opt)
	if err != nil {
		return core.ErrAuth
	}
	if l.Channel == "" {
		return nil
	}
	ch, err := p.session.Channel(l.Channel, opt)
	if err != nil || ch.GuildID != l.Guild || ch.Type != d.ChannelTypeGuildText && ch.Type != d.ChannelTypeGuildNews {
		return core.ErrDenied
	}
	perms, err := p.session.UserChannelPermissions(self.ID, l.Channel, opt)
	need := int64(d.PermissionViewChannel | d.PermissionSendMessages)
	if err != nil || perms&need != need {
		return core.ErrDenied
	}
	return nil
}

func (p *Discord) Identity(ctx context.Context) (string, error) {
	user, err := p.session.User("@me", d.WithContext(ctx))
	if err != nil || !core.ValidAccount(user.ID) {
		return "", core.ErrAuth
	}
	return user.ID, nil
}
