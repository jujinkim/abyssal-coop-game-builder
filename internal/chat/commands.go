package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// Another bot in the same chat may own a command this registry does not know.
var errUnregistered = errors.New("unregistered command")

type Registry struct{ commands []core.Command }

func (g *Registry) Register(c core.Command) { g.commands = append(g.commands, c) }
func (g *Registry) Help(role core.Role, lang string) string {
	lines := []string{core.Local(lang, "!명령 · /명령", "!command · /command")}
	for _, c := range g.commands {
		if role >= c.Required {
			lines = append(lines, c.Name+"  "+core.Local(lang, c.Korean, c.English))
		}
	}
	return strings.Join(lines, "\n")
}
func command(text string) (string, string) {
	k, arg, _ := strings.Cut(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(text), "!/")), " ")
	k, _, _ = strings.Cut(k, "@")
	return strings.ToLower(k), strings.TrimSpace(arg)
}
func (g *Registry) Execute(ctx context.Context, r core.Room, role core.Role, text string) (core.Notice, error) {
	key, arg := command(text)
	if key == "help" {
		return core.Notice{Text: g.Help(role, r.Language)}, nil
	}
	for _, c := range g.commands {
		if c.Name == key {
			if role < c.Required {
				return core.Notice{}, core.ErrDenied
			}
			return c.Apply(ctx, r, arg)
		}
	}
	return core.Notice{}, errUnregistered
}
func Invitation(lang string) core.Notice {
	return core.Notice{Join: true, Text: core.Local(lang,
		"심연빌더 · 참여 후 보내는 대화의 식별정보를 걸러 설정된 AI에 전달하고 공개 웹 게임에 반영합니다. 첫 게임 대기 중에는 텍스트를 암호화해 보관하고 시작할 때 선택한 기간만 사용합니다. 이미지 해석 시 색상·구도만 사용합니다. 개인 정보·비밀은 보내지 마세요. 철회하면 미처리 자료를 삭제합니다. 이미 공개된 변경은 남습니다. 동의하면 참여를 누르세요.",
		"ACOGB · Join to send future conversation and ideas here, with identifiers filtered, to the configured AI for a public web game. Before the first project, text is stored encrypted until a range is selected. Only that range is used. Optional image analysis uses color and composition only. Never share secrets or personal data. Withdraw to delete pending input. Published changes remain. Select Join to consent.") + "\nhttps://github.com/jujinkim/abyssal-coop-game-builder/blob/main/docs/privacy.md"}
}

type Handler struct {
	Store        *core.Store
	Hub          *Hub
	Admins       []string
	Commands     core.CommandRegistry
	DockerStatus func() core.DockerStatus
}

func NewHandler(s *core.Store, h *Hub, admins []string) *Handler {
	g := &Registry{}
	receiver := &Handler{Store: s, Hub: h, Admins: admins, Commands: g}
	g.Register(core.Command{Name: "join", English: "Participation and withdrawal", Korean: "참여 및 철회", Apply: func(_ context.Context, r core.Room, _ string) (core.Notice, error) {
		return Invitation(r.Language), nil
	}})
	g.Register(core.Command{Name: "leave", English: "Withdraw and delete pending input", Korean: "철회 및 미처리 자료 삭제"})
	g.Register(core.Command{Name: "status", English: "Games, alerts and play links", Korean: "게임 현황, 장애 안내와 플레이 링크", Apply: func(_ context.Context, r core.Room, _ string) (core.Notice, error) {
		ps, e := s.Projects(r.ID)
		if e != nil {
			return core.Notice{}, e
		}
		lines := []string{r.Name}
		if receiver.DockerStatus != nil {
			if alert := receiver.DockerStatus().Alert(r.Language); alert != "" {
				lines = append(lines, alert)
			}
		}
		if len(ps) == 0 {
			waiting, err := s.Waiting(r.ID, time.Now())
			if err != nil {
				return core.Notice{}, err
			}
			if waiting != nil {
				lines = append(lines, fmt.Sprintf(core.Local(r.Language, "첫 게임 대기 · 대화 %d개 · 방장이나 관리자가 대시보드에서 기간을 선택하세요.", "Waiting for first game · %d messages · An owner or administrator can choose a range on the dashboard."), waiting.Count))
			}
		}
		for _, p := range ps {
			_, u, _ := s.Live(p.ID)
			mark := ""
			if p.ID == r.Default {
				mark = "★ "
			}
			if p.Paused {
				mark += "Ⅱ "
			}
			lines = append(lines, fmt.Sprintf("%s[%s] %dm %s", mark, p.Name, p.Schedule, u))
		}
		return core.Notice{Text: strings.Join(lines, "\n")}, nil
	}})
	for _, spec := range [][3]string{
		{"create", "게임명 | 절대 규칙", "game | absolute rules"},
		{"pause", "게임명", "game"},
		{"resume", "게임명", "game"},
		{"default", "게임명", "game"},
		{"room-rules", "방 규칙", "room rules"},
		{"rules", "게임명 | 절대 규칙", "game | absolute rules"},
		{"restore", "게임명 | 버전 해시", "game | commit"},
		{"settings", "게임명 | 주기 개인한도 글자수 일상(0/1) 이미지(0/1)", "game | minutes limit length daily(0/1) images(0/1)"},
	} {
		g.Register(core.Command{Name: spec[0], Korean: spec[1], English: spec[2], Required: core.Owner, Apply: func(_ context.Context, r core.Room, arg string) (core.Notice, error) {
			name, value, _ := strings.Cut(arg, "|")
			action := core.Action{Room: r.ID, Kind: spec[0], Value: strings.TrimSpace(value)}
			switch spec[0] {
			case "create":
				action.Settings = &core.Project{Rules: action.Value}
				action.Value = strings.TrimSpace(name)
			case "room-rules":
				action.Value = arg
			default:
				list, e := s.Projects(r.ID)
				if e != nil {
					return core.Notice{}, e
				}
				for _, p := range list {
					if strings.EqualFold(p.Name, strings.TrimSpace(name)) {
						action.Project = p.ID
						if spec[0] == "settings" {
							var daily, images int
							if n, err := fmt.Sscan(value, &p.Schedule, &p.Limit, &p.Length, &daily, &images); err != nil || n != 5 || daily < 0 || daily > 1 || images < 0 || images > 1 {
								return core.Notice{}, core.ErrInvalid
							}
							p.Daily, p.Images = daily == 1, images == 1
							action.Settings = &p
						}
					}
				}
			}
			err := s.Apply(core.Owner, action, time.Now())
			return core.Notice{Text: core.Local(r.Language, "설정을 반영했습니다.", "Settings updated.")}, err
		}})
	}
	return receiver
}
func (h *Handler) Receive(ctx context.Context, in core.Incoming) error {
	if in.Bot || !core.ValidActor(in.Link.Platform, in.Author) {
		return nil
	}
	s := h.Store
	r, l, err := s.Lookup(in.Link)
	if err != nil {
		return nil
	}
	text := strings.TrimSpace(in.Text)
	key, _ := command(text)
	switch {
	case in.Action == "join":
		return s.Consent(r, l, in.Author, true, time.Now())
	case in.Action == "leave" || (strings.HasPrefix(text, "!") || strings.HasPrefix(text, "/")) && key == "leave":
		err = s.Consent(r, l, in.Author, false, time.Now())
		if in.Action == "" && err == nil {
			return h.Hub.Providers[l.Platform].Send(ctx, l, core.Notice{Text: reply("leave", nil)})
		}
		return err
	case strings.HasPrefix(in.Action, "vote:"):
		parts := strings.Split(in.Action, ":")
		if len(parts) != 3 {
			return core.ErrInvalid
		}
		choice, e := strconv.Atoi(parts[2])
		if e != nil {
			return core.ErrInvalid
		}
		return s.Vote(r.ID, parts[1], l.Platform, in.Author, choice, time.Now())
	case in.Action != "":
		return core.ErrInvalid
	}
	p := h.Hub.Providers[l.Platform]
	if p == nil {
		return core.ErrUnavailable
	}
	if strings.HasPrefix(text, "!") || strings.HasPrefix(text, "/") {
		id := s.Vault.Account(l.Platform, in.Author)
		role := core.Participant
		if l.Platform != core.Bridge && slices.Contains(h.Admins, id) {
			role = core.Admin
		} else if l.Platform != core.Bridge && slices.Contains(r.Owners, id) {
			role = core.Owner
		}
		notice, e := h.Commands.Execute(ctx, r, role, text)
		if e == nil && key == "help" && l.Platform == core.Bridge {
			notice.Text += core.Local(r.Language, "\n!agree  안내 확인 후 참여 동의\n!vote 투표ID 보기번호  투표", "\n!agree  Consent after reading the invitation\n!vote poll-id option-number  Vote")
		}
		if e == errUnregistered {
			return nil
		}
		if e != nil {
			notice.Text = core.Local(r.Language, "명령 실패", "Command failed") + " · " + core.Code(e)
		}
		return p.Send(ctx, l, notice)
	}
	_, err = s.Collect(ctx, in, time.Now())
	if errors.Is(err, core.ErrUnknown) || errors.Is(err, core.ErrPaused) {
		return p.Send(ctx, l, core.Notice{Text: core.Local(r.Language, "해당 게임을 찾을 수 없거나 중지되었습니다. !status 또는 /status 로 확인하세요.", "Unknown or paused game. Check !status or /status.")})
	}
	if errors.Is(err, core.ErrDenied) {
		return nil
	}
	return err
}
