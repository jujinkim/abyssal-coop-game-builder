package app

import (
	"context"
	"net/http"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// guard says what a local change must not overlap with.
type guard int

const (
	settings  guard = iota // saves settings or rooms
	tools                  // can take minutes, saves nothing: settings and shutdown must stay usable
	unguarded              // slow checks that save nothing
)

type route struct {
	guard   guard
	pending bool // also available while a remote handoff is pending
	handle  func(*Local, context.Context, *http.Request) (any, error)
}

var changes = map[string]route{
	"/api/config":         {handle: body((*Local).saveConfig)},
	"/api/bridge/key":     {handle: body((*Local).bridgeKey)},
	"/api/bridge/unlink":  {handle: body((*Local).unlinkBridge)},
	"/api/handoff":        {handle: body((*Local).handoff)},
	"/api/handoff/cancel": {pending: true, handle: (*Local).cancelHandoff},
	"/api/pair":           {handle: body((*Local).pair)},
	"/api/admin":          {handle: body((*Local).admin)},
	"/api/room":           {handle: body((*Local).room)},
	"/api/project":        {handle: body((*Local).project)},
	"/api/action":         {handle: body((*Local).action)},
	"/api/enable":         {handle: body((*Local).enable)},
	"/api/provision":      {handle: (*Local).provision},
	"/api/service":        {pending: true, handle: body((*Local).service)},
	"/api/shutdown":       {pending: true, handle: (*Local).shutdown},
	"/api/prepare":        {guard: tools, pending: true, handle: (*Local).prepare},
	"/api/login":          {guard: tools, handle: (*Local).login},
	"/api/agent":          {guard: unguarded, handle: body((*Local).checkAgent)},
	"/api/link":           {guard: unguarded, handle: body((*Local).checkLink)},
	"/api/accounts":       {guard: unguarded, handle: (*Local).accounts},
	"/api/check":          {guard: unguarded, pending: true, handle: (*Local).check},
	"/api/invite":         {guard: unguarded, handle: body((*Local).invite)},
}

// body decodes the request strictly before calling the handler.
func body[T any](handle func(*Local, context.Context, T) (any, error)) func(*Local, context.Context, *http.Request) (any, error) {
	return func(t *Local, ctx context.Context, r *http.Request) (any, error) {
		var in T
		if decode(r, &in) != nil {
			return nil, core.ErrInvalid
		}
		return handle(t, ctx, in)
	}
}

func (t *Local) post(r *http.Request) (any, error) {
	a := t.App
	to, known := changes[r.URL.Path]
	switch to.guard {
	case settings:
		a.writes.Lock()
		defer a.writes.Unlock()
	case tools:
		a.tools.Lock()
		defer a.tools.Unlock()
	}
	if a.Config().Pending != nil && !to.pending {
		return nil, core.ErrDenied
	}
	if !known {
		return nil, core.ErrInvalid
	}
	ctx, end := context.WithTimeout(r.Context(), 12*time.Minute)
	defer end()
	return to.handle(t, ctx, r)
}

func (t *Local) saveConfig(_ context.Context, in struct {
	Settings Settings          `json:"settings"`
	Secrets  map[string]string `json:"secrets"`
	Clear    []string          `json:"clear"`
}) (any, error) {
	if err := t.App.Update(in.Settings, in.Secrets, in.Clear); err != nil {
		return nil, err
	}
	return t.App.configView(), nil
}
func (t *Local) bridgeKey(_ context.Context, in BridgeKeyRequest) (any, error) {
	return t.App.issueBridgeKey(in)
}
func (t *Local) unlinkBridge(_ context.Context, in struct{ Room, Channel string }) (any, error) {
	return nil, t.App.unlinkBridge(in.Room, in.Channel)
}
func (t *Local) handoff(_ context.Context, in SetupRequest) (any, error) {
	return nil, t.App.beginHandoff(in)
}
func (t *Local) cancelHandoff(context.Context, *http.Request) (any, error) {
	return nil, t.App.cancelHandoff()
}
func (t *Local) pair(_ context.Context, in struct {
	Platform string `json:"platform"`
}) (any, error) {
	return t.App.BeginPair(in.Platform)
}
func (t *Local) admin(_ context.Context, in struct {
	Platform string `json:"platform"`
	Account  string `json:"account"`
	Grant    bool   `json:"grant"`
}) (any, error) {
	if err := t.App.SetAdmin(in.Platform, in.Account, in.Grant); err != nil {
		return nil, err
	}
	return t.App.configView(), nil
}
func (t *Local) room(_ context.Context, in RoomChange) (any, error) { return t.App.SaveRoom(in) }
func (t *Local) project(_ context.Context, in core.Project) (any, error) {
	return t.App.SaveProject(in)
}
func (t *Local) action(_ context.Context, in core.Action) (any, error) { return nil, t.App.Act(in) }
func (t *Local) enable(_ context.Context, in struct {
	Enabled     bool   `json:"enabled"`
	WaitingRoom string `json:"waitingRoom"`
}) (any, error) {
	return nil, t.App.Enable(in.Enabled, in.WaitingRoom)
}
func (t *Local) provision(ctx context.Context, _ *http.Request) (any, error) {
	url, err := t.App.Provision(ctx)
	return map[string]string{"url": url}, err
}
func (t *Local) service(ctx context.Context, in struct {
	Action string `json:"action"`
}) (any, error) {
	if Service(ctx, t.App.Root, in.Action) != nil {
		return nil, core.ErrUnavailable
	}
	return nil, nil
}
func (t *Local) shutdown(context.Context, *http.Request) (any, error) {
	if t.Shutdown != nil {
		t.Shutdown()
	}
	return nil, nil
}
func (t *Local) prepare(ctx context.Context, _ *http.Request) (any, error) {
	defer t.App.requestCheck()
	return nil, t.App.Docker(t.App.Config()).Prepare(ctx, t.App.Scratch)
}
func (t *Local) login(ctx context.Context, _ *http.Request) (any, error) {
	return nil, t.App.Wrangler(t.App.Config()).Login(ctx)
}
func (t *Local) checkAgent(ctx context.Context, in struct {
	Name string `json:"name"`
}) (any, error) {
	return nil, t.App.agentCheck(ctx, t.App.Config(), in.Name)
}
func (t *Local) checkLink(ctx context.Context, in core.Link) (any, error) {
	return t.App.CheckLink(ctx, in)
}
func (t *Local) accounts(ctx context.Context, _ *http.Request) (any, error) {
	return t.App.Wrangler(t.App.Config()).Accounts(ctx)
}
func (t *Local) check(ctx context.Context, _ *http.Request) (any, error) {
	return t.App.checkHealth(ctx, true), nil
}
func (t *Local) invite(ctx context.Context, in struct {
	Room string `json:"room"`
}) (any, error) {
	return nil, t.App.Invite(ctx, in.Room)
}
