package app

import (
	"fmt"
	"slices"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type BridgeKeyRequest struct {
	Room     string `json:"room"`
	RoomName string `json:"roomName,omitempty"`
	GameName string `json:"gameName,omitempty"`
	Channel  string `json:"channel"`
	Rotate   bool   `json:"rotate"`
	Attach   bool   `json:"attach"`
}

// BridgeInfo is local admin metadata. Never include a key in a list or a
// snapshot. The operator hands over only the single-channel credential.
type BridgeInfo struct {
	URL       string       `json:"url"`
	Enabled   bool         `json:"enabled"`
	Listening bool         `json:"listening"`
	Rooms     []BridgeRoom `json:"rooms"`
}

type BridgeRoom struct {
	ID       string                       `json:"id"`
	Name     string                       `json:"name"`
	Channels map[string]core.BridgeStatus `json:"channels"`
}

type BridgeCredential struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func (a *App) bridgeURL() string { return fmt.Sprintf("http://127.0.0.1:%d/v1", a.Config().BridgePort) }

func (a *App) BridgeInfo() (BridgeInfo, error) {
	c := a.Config()
	v := BridgeInfo{URL: a.bridgeURL(), Enabled: c.Enabled, Rooms: []BridgeRoom{}}
	a.mu.RLock()
	v.Listening = c.Enabled && a.connected != nil && a.connected.BridgeListening(c.BridgePort)
	a.mu.RUnlock()
	rooms, err := a.Store.Rooms()
	if err != nil {
		return v, err
	}
	for _, r := range rooms {
		room := BridgeRoom{ID: r.ID, Name: r.Name, Channels: make(map[string]core.BridgeStatus)}
		for _, l := range r.Links {
			if l.Platform == core.Bridge {
				status := a.Store.BridgeStatus(l, time.Now())
				status.Connected = status.Connected && v.Listening
				room.Channels[l.Channel] = status
			}
		}
		v.Rooms = append(v.Rooms, room)
	}
	return v, nil
}

func (a *App) issueBridgeKey(v BridgeKeyRequest) (BridgeCredential, error) {
	var cred BridgeCredential
	if v.RoomName != "" || v.GameName != "" {
		return a.initBridge(v)
	}
	if v.Attach {
		if v.Rotate || !core.ValidID.MatchString(v.Channel) {
			return cred, core.ErrInvalid
		}
		r, err := a.Store.Room(v.Room)
		if err != nil {
			return cred, core.ErrUnknown
		}
		link := core.Link{Platform: core.Bridge, Channel: v.Channel}
		if !slices.ContainsFunc(r.Links, func(l core.Link) bool { return l.Key() == link.Key() }) {
			r.Links = append(r.Links, link)
			if _, err = a.SaveRoom(RoomChange{Room: r}); err != nil {
				return cred, err
			}
		}
	}
	token, err := a.Store.IssueBridgeKey(v.Room, v.Channel, v.Rotate)
	if err != nil {
		return cred, err
	}
	a.refreshChat()
	a.requestCheck()
	return BridgeCredential{URL: a.bridgeURL(), Token: token}, nil
}

func (a *App) initBridge(v BridgeKeyRequest) (BridgeCredential, error) {
	var cred BridgeCredential
	if v.Attach || v.Rotate || v.Room != "" || !core.ValidName(v.RoomName) || !core.ValidID.MatchString(v.Channel) {
		return cred, core.ErrInvalid
	}
	c := a.Config()
	if c.Enabled || c.Pending != nil || c.Revoke != "" {
		return cred, core.ErrChanged
	}
	r := core.Room{ID: core.ID(), Name: v.RoomName, Language: c.Language, Links: []core.Link{{Platform: core.Bridge, Channel: v.Channel}}}
	var p *core.Project
	if v.GameName != "" {
		game := core.NewProject(r.ID, v.GameName)
		p = &game
	}
	c.Enabled = true
	c.Step = 6
	cred.URL = a.bridgeURL()
	a.mu.Lock()
	defer a.mu.Unlock()
	token, err := a.Store.InitializeBridge(r, p, c, time.Now())
	if err != nil {
		return BridgeCredential{}, err
	}
	a.pair = Pair{}
	a.receipts = nil
	a.setConfig(c)
	cred.Token = token
	return cred, nil
}

func (a *App) unlinkBridge(room, channel string) error {
	r, err := a.Store.Room(room)
	if err != nil {
		return core.ErrUnknown
	}
	prev := len(r.Links)
	r.Links = slices.DeleteFunc(r.Links, func(l core.Link) bool { return l.Platform == core.Bridge && l.Channel == channel })
	if len(r.Links) == prev {
		return core.ErrUnknown
	}
	_, err = a.SaveRoom(RoomChange{Room: r})
	return err
}

func (a *App) refreshChat() {
	select {
	case a.signal <- struct{}{}:
	default:
	}
}
