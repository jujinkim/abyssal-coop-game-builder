// Package core owns the contracts crossing the chat, storage and execution boundaries.
package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	Discord  = "discord"
	Telegram = "telegram"
	Bridge   = "bridge"
	Workers  = "workers"
	Tunnel   = "tunnel"
)

var (
	ErrInvalid           = errors.New("invalid")
	ErrDenied            = errors.New("denied")
	ErrUnknown           = errors.New("unknown-project")
	ErrPaused            = errors.New("paused")
	ErrChanged           = errors.New("changed")
	ErrEmpty             = errors.New("empty")
	ErrAgent             = errors.New("agent")
	ErrAuth              = errors.New("auth")
	ErrSandbox           = errors.New("sandbox")
	ErrRunnerUnavailable = errors.New("runner-unavailable")
	ErrBuild             = errors.New("build")
	ErrRules             = errors.New("rules")
	ErrDeploy            = errors.New("deploy")
	ErrRollback          = errors.New("rollback")
	ErrSource            = errors.New("source")
	ErrExpired           = errors.New("expired")
	ErrUnavailable       = errors.New("unavailable")
	// ErrPartial is an ErrUnavailable where at least one chat got the message.
	ErrPartial = fmt.Errorf("some chats: %w", ErrUnavailable)
)

func Code(err error) string {
	for _, e := range []error{ErrInvalid, ErrDenied, ErrUnknown, ErrPaused, ErrChanged, ErrEmpty, ErrAgent, ErrAuth, ErrSandbox, ErrRunnerUnavailable, ErrBuild, ErrRules, ErrDeploy, ErrRollback, ErrSource, ErrExpired, ErrUnavailable} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	return "internal"
}

type Role int

const (
	Viewer Role = iota
	Participant
	Owner
	Admin
)

type Link struct {
	Platform         string `json:"platform"`
	Channel          string `json:"channel"`
	Guild            string `json:"guild,omitempty"`
	TelegramApproved bool   `json:"telegramApproved,omitempty"`
	// Bind queued replies to the original room even if an alias is reused.
	bridgeRoom string
}

func (l Link) Key() string { return l.Platform + ":" + l.Channel }

type Room struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Language string `json:"language"`
	Default  string `json:"default"`
	Rules    string `json:"rules"`
	Links    []Link `json:"links,omitempty"`
	// Account entries are keyed digests created on the host.
	Owners []string `json:"owners,omitempty"`
}

func (r Room) Public() Room { r.Owners = nil; r.Links = nil; return r }

type AgentSettings struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	Fallback string `json:"fallback"`
}
type Project struct {
	ID       string        `json:"id"`
	Room     string        `json:"room"`
	Name     string        `json:"name"`
	Rules    string        `json:"rules"`
	Schedule int           `json:"schedule"`
	Limit    int           `json:"limit"`
	Length   int           `json:"length"`
	Daily    bool          `json:"daily"`
	Images   bool          `json:"images"`
	Paused   bool          `json:"paused"`
	Agent    AgentSettings `json:"agent"`
	Hosting  string        `json:"hosting"`
	Backup   string        `json:"backup,omitempty"`
	// Public hostname assigned to an admin-operated named Cloudflare Tunnel.
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
}

const (
	defaultSchedule = 20
	defaultLimit    = 10
	defaultLength   = 500
)

func NewProject(room, name string) Project {
	return Project{ID: ID(), Room: room, Name: name, Schedule: defaultSchedule, Limit: defaultLimit, Length: defaultLength, Daily: true, Hosting: Workers}
}
func (p Project) Public() Project { p.Backup = ""; p.Host = ""; p.Port = 0; return p }

var (
	ValidID     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	ValidModel  = regexp.MustCompile(`^[A-Za-z0-9][a-zA-Z0-9._:/-]{0,119}$`)
	account     = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)
	bridgeActor = regexp.MustCompile(`^[a-f0-9]{64}$`)
	repoName    = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_-][a-zA-Z0-9._-]*$`)
	hostname    = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)
)

func ValidAccount(a string) bool { return account.MatchString(a) }

// Bridge adapters scope opaque sender IDs to the linked chat. These digests
// must never be accepted by the account or dashboard login endpoints.
func ValidActor(platform, id string) bool {
	switch platform {
	case Bridge:
		return bridgeActor.MatchString(id)
	case Discord, Telegram:
		return ValidAccount(id)
	}
	return false
}
func ValidName(a string) bool {
	return a != "" && a == strings.TrimSpace(a) && !strings.ContainsAny(a, "[]\n\r\t|/\\") && utf8.RuneCountInString(a) <= 48 && Clean(a, 48) == a
}
func (a AgentSettings) Valid() bool {
	if a.Provider != "" && !ValidID.MatchString(a.Provider) || a.Fallback != "" && !ValidID.MatchString(a.Fallback) || a.Model != "" && !ValidModel.MatchString(a.Model) {
		return false
	}
	switch a.Effort {
	case "", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}
func (p Project) Valid() bool {
	if !ValidID.MatchString(p.ID) || !ValidID.MatchString(p.Room) || !ValidName(p.Name) || p.Schedule < 20 || p.Schedule > 120 || p.Schedule%20 != 0 || p.Limit < 1 || p.Limit > 200 || p.Length < 1 || p.Length > 4000 || !p.Agent.Valid() || p.Backup != "" && !repoName.MatchString(p.Backup) || Clean(p.Rules, 4000) != p.Rules {
		return false
	}
	return p.Hosting == Workers || (p.Hosting == Tunnel && hostname.MatchString(p.Host) && p.Port >= 1024 && p.Port <= 65535)
}
func (r Room) Valid() bool {
	if !ValidID.MatchString(r.ID) || !ValidName(r.Name) || r.Language != "ko" && r.Language != "en" || Clean(r.Rules, 4000) != r.Rules {
		return false
	}
	seen := map[string]bool{}
	for _, l := range r.Links {
		if seen[l.Key()] {
			return false
		}
		switch l.Platform {
		case Discord:
			if !ValidAccount(l.Channel) || !ValidAccount(l.Guild) {
				return false
			}
		case Telegram:
			if !strings.HasPrefix(l.Channel, "-") || !ValidAccount(l.Channel[1:]) {
				return false
			}
		case Bridge:
			if !ValidID.MatchString(l.Channel) || l.Guild != "" || l.TelegramApproved {
				return false
			}
		default:
			return false
		}
		seen[l.Key()] = true
	}
	return true
}

type Incoming struct {
	Link             Link
	ID, Author, Text string
	Names            []string
	Bot              bool
	At               time.Time
	// Fetch only after checking consent, routing and image settings.
	Image  func(context.Context) ([]byte, error)
	Action string
}
type Idea struct {
	Text   string `json:"text"`
	Visual string `json:"visual,omitempty"`
}
type Question struct {
	Prompt    string   `json:"prompt"`
	Options   []string `json:"options"`
	Recommend int      `json:"recommend"`
}
type Poll struct {
	Question
	ID      string `json:"id"`
	Room    string `json:"room"`
	Project string `json:"project"`
	Until   int64  `json:"until"`
	Counts  []int  `json:"counts"`
}
type Notice struct {
	Text string
	Join bool
	Poll *Poll
}
type ChatProvider interface {
	Name() string
	Listen(context.Context, func(context.Context, Incoming) error) error
	Send(context.Context, Link, Notice) error
	Member(context.Context, Link, string) (bool, error)
	Check(context.Context, Link) error
}
type Decision struct {
	Kind   string `json:"kind"`
	Change string `json:"change"`
	Reason string `json:"reason"`
}
type Result struct {
	Summary   string     `json:"summary"`
	Decisions []Decision `json:"decisions"`
	Question  *Question  `json:"question,omitempty"`
	Approved  bool       `json:"approved"`
	Tokens    int        `json:"tokens,omitempty"`
}
type Event struct {
	Kind     string
	Tokens   int
	Question *Question
}
type AgentHook func(context.Context, Event) (int, error)
type Request struct {
	Workspace string
	Phase     string
	Prompt    string
	Settings  AgentSettings
}
type Availability struct {
	Installed     bool     `json:"installed"`
	Authenticated bool     `json:"authenticated"`
	Version       string   `json:"version,omitempty"`
	Balance       *float64 `json:"balance,omitempty"`
}
type AgentProvider interface {
	Name() string
	Detect(context.Context) Availability
	// Cancellation is propagated through ctx to the entire isolation unit.
	Run(context.Context, Request, AgentHook) (Result, error)
}
type Process struct {
	Dir, Program string
	Args         []string
	Input        []byte
	ReadOnly     bool
	// Provider name selects the only allowed inference endpoint.
	Provider string
}
type IsolationProvider interface {
	Check(context.Context) error
	Execute(context.Context, Process, io.Writer) error
	Cleanup(context.Context) error
}
type Release struct {
	Project                     Project
	Path, Commit, Previous, URL string
}
type DeploymentProvider interface {
	Check(context.Context, Release) error
	Deploy(context.Context, Release) (string, error)
	Healthy(context.Context, Release) error
	Rollback(context.Context, Release) error
}
type SourceProvider interface {
	Checkout(context.Context, string, string) (string, error)
	Save(context.Context, string, string, string, string) (string, error)
	// SetLive moves the local branch only after deployment health checks.
	// An empty revision restores the initial, unborn branch.
	SetLive(context.Context, string, string) error
	Backup(context.Context, Project, string) error
	Export(context.Context, string, string, io.Writer) error
}
type Health struct {
	CPU        *int         `json:"cpu"`
	RAM        *int         `json:"ram"`
	Docker     DockerStatus `json:"docker,omitempty"`
	Agent      string       `json:"agent"`
	Deployment string       `json:"deployment"`
	Chat       string       `json:"chat"`
}
type HealthProvider interface{ Health(context.Context) Health }
type Command struct {
	Name            string
	Required        Role
	English, Korean string
	Apply           func(context.Context, Room, string) (Notice, error)
}
type CommandRegistry interface {
	Register(Command)
	Execute(context.Context, Room, Role, string) (Notice, error)
	Help(Role, string) string
}

func Local(lang, ko, en string) string {
	if lang == "ko" {
		return ko
	}
	return en
}
