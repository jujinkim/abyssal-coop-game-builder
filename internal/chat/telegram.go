package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type Telegram struct {
	token    string
	endpoint string
	offset   int64
	ready    func()
}

func NewTelegram(token string) *Telegram {
	return &Telegram{token: token, endpoint: "https://api.telegram.org"}
}
func (*Telegram) Name() string { return core.Telegram }

type tgUser struct {
	ID       int64  `json:"id"`
	Bot      bool   `json:"is_bot"`
	Username string `json:"username"`
	First    string `json:"first_name"`
	Last     string `json:"last_name"`
}
type tgMedia struct {
	Thumbnail *tgMedia `json:"thumbnail"`
	Video     bool     `json:"is_video"`
	Animated  bool     `json:"is_animated"`
	File      string   `json:"file_id"`
	Size      int      `json:"file_size"`
	Mime      string   `json:"mime_type"`
}
type tgEntity struct {
	User tgUser `json:"user"`
}
type tgMessage struct {
	ID   int64 `json:"message_id"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	From            tgUser          `json:"from"`
	Text            string          `json:"text"`
	Caption         string          `json:"caption"`
	Date            int64           `json:"date"`
	Photos          []tgMedia       `json:"photo"`
	Sticker         tgMedia         `json:"sticker"`
	Document        tgMedia         `json:"document"`
	Forward         json.RawMessage `json:"forward_origin"`
	Entities        []tgEntity      `json:"entities"`
	CaptionEntities []tgEntity      `json:"caption_entities"`
}
type tgUpdate struct {
	ID       int64      `json:"update_id"`
	Message  *tgMessage `json:"message"`
	Callback *struct {
		ID      string     `json:"id"`
		From    tgUser     `json:"from"`
		Data    string     `json:"data"`
		Message *tgMessage `json:"message"`
	} `json:"callback_query"`
}

func (p *Telegram) call(ctx context.Context, method string, args any, out any) error {
	body, err := json.Marshal(args)
	if err != nil {
		return core.ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, "POST", p.endpoint+"/bot"+p.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return core.ErrAuth
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return core.ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 404 {
		return core.ErrAuth
	}
	var payload struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&payload) != nil || !payload.OK {
		return core.ErrUnavailable
	}
	if out != nil && json.Unmarshal(payload.Result, out) != nil {
		return core.ErrUnavailable
	}
	return nil
}
func (p *Telegram) decode(u tgUpdate) (core.Incoming, bool) {
	m := u.Message
	var action string
	var from tgUser
	if c := u.Callback; c != nil {
		m = c.Message
		action = c.Data
		from = c.From
	} else if m != nil {
		from = m.From
	}
	if m == nil || m.Chat.ID >= 0 || m.Chat.Type == "channel" || from.Bot || from.ID < 1 || len(m.Forward) > 0 {
		return core.Incoming{}, false
	}
	in := core.Incoming{Link: core.Link{Platform: core.Telegram, Channel: strconv.FormatInt(m.Chat.ID, 10)}, ID: fmt.Sprint(m.ID), Author: fmt.Sprint(from.ID), Names: []string{from.Username, from.First, from.Last}, At: time.Unix(m.Date, 0), Action: action}
	if action != "" {
		return in, true
	}
	in.Text = m.Text
	if in.Text == "" {
		in.Text = m.Caption
		m.Entities = m.CaptionEntities
	}
	for _, e := range m.Entities {
		in.Names = append(in.Names, e.User.First, e.User.Last, e.User.Username)
	}
	media := m.Sticker
	if media.Thumbnail != nil && (media.Video || media.Animated) {
		media = *media.Thumbnail
	}
	if strings.HasPrefix(m.Document.Mime, "image/") {
		media = m.Document
	}
	for _, photo := range m.Photos {
		if photo.Size <= 8<<20 {
			media = photo
		}
	}
	if media.File != "" && media.Size <= 8<<20 {
		in.Image = func(ctx context.Context) ([]byte, error) {
			var f struct {
				Path string `json:"file_path"`
			}
			if err := p.call(ctx, "getFile", map[string]string{"file_id": media.File}, &f); err != nil {
				return nil, err
			}
			if f.Path == "" || strings.Contains(f.Path, "..") {
				return nil, core.ErrInvalid
			}
			return download(ctx, p.endpoint+"/file/bot"+p.token+"/"+f.Path, "api.telegram.org")
		}
	}
	return in, true
}
func (p *Telegram) Listen(ctx context.Context, receive func(context.Context, core.Incoming) error) error {
	for ctx.Err() == nil {
		var updates []tgUpdate
		if err := p.call(ctx, "getUpdates", map[string]any{"offset": p.offset, "timeout": 25, "limit": 40, "allowed_updates": []string{"message", "callback_query"}}, &updates); err != nil {
			return err
		}
		if p.ready != nil {
			p.ready()
		}
		for _, u := range updates {
			if in, ok := p.decode(u); ok {
				err := receive(ctx, in)
				if c := u.Callback; c != nil {
					_ = p.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": c.ID, "text": reply(in.Action, err)}, nil)
				}
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			p.offset = u.ID + 1
		}
	}
	return ctx.Err()
}
func (p *Telegram) Send(ctx context.Context, l core.Link, n core.Notice) error {
	data := map[string]any{"chat_id": l.Channel, "text": core.Truncate(n.Text, 3900), "link_preview_options": map[string]bool{"is_disabled": true}}
	if opts := buttons(n); len(opts) > 0 {
		data["reply_markup"] = map[string]any{"inline_keyboard": [][]button{opts}}
	}
	return p.call(ctx, "sendMessage", data, nil)
}
func (p *Telegram) status(ctx context.Context, l core.Link, user string) (string, error) {
	id, err := strconv.ParseInt(user, 10, 64)
	if err != nil {
		return "", core.ErrDenied
	}
	var m struct {
		Status string `json:"status"`
		Member bool   `json:"is_member"`
	}
	err = p.call(ctx, "getChatMember", map[string]any{"chat_id": l.Channel, "user_id": id}, &m)
	if m.Status == "restricted" && m.Member {
		m.Status = "member"
	}
	return m.Status, err
}
func (p *Telegram) Member(ctx context.Context, l core.Link, user string) (bool, error) {
	role, err := p.status(ctx, l, user)
	return role == "member" || role == "creator" || role == "administrator", err
}
func (p *Telegram) Check(ctx context.Context, l core.Link) error {
	var me tgUser
	if err := p.call(ctx, "getMe", struct{}{}, &me); err != nil {
		return err
	}
	if l.Channel == "" {
		return nil
	}
	role, err := p.status(ctx, l, fmt.Sprint(me.ID))
	if err != nil || role != "administrator" && role != "creator" {
		return core.ErrDenied
	}
	return nil
}

func (p *Telegram) Identity(ctx context.Context) (string, error) {
	var me tgUser
	if err := p.call(ctx, "getMe", struct{}{}, &me); err != nil {
		return "", err
	}
	return me.Username, nil
}
