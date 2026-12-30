package core

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Action is the entire remote management protocol. Only the local host
// chooses deployment, credentials, agent configuration and linked accounts.
type Action struct {
	ID       string       `json:"id,omitempty"`
	Room     string       `json:"room"`
	Project  string       `json:"project,omitempty"`
	Kind     string       `json:"kind"`
	Value    string       `json:"value,omitempty"`
	Settings *Project     `json:"settings,omitempty"`
	Window   *StartWindow `json:"window,omitempty"`
}

func (s *Store) Apply(role Role, a Action, now time.Time) error {
	if role < Owner {
		return ErrDenied
	}
	if a.ID != "" {
		if !ValidID.MatchString(a.ID) {
			return ErrInvalid
		}
		var done int
		err := s.db.QueryRow("SELECT 1 FROM actions WHERE id=?", a.ID).Scan(&done)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	r, err := s.Room(a.Room)
	if err != nil {
		return ErrUnknown
	}
	switch a.Kind {
	case "start-game":
		if a.Window == nil || a.Project != "" {
			return ErrInvalid
		}
		p := NewProject(a.Room, strings.TrimSpace(a.Value))
		if a.Settings != nil {
			p.Rules = strings.TrimSpace(a.Settings.Rules)
		}
		err = s.startFromChat(p, *a.Window, now)
	case "room-rules":
		r.Rules = strings.TrimSpace(a.Value)
		err = s.SaveRoom(r)
	case "create":
		p := NewProject(a.Room, strings.TrimSpace(a.Value))
		if a.Settings != nil {
			p.Rules = strings.TrimSpace(a.Settings.Rules)
		}
		err = s.SaveProject(p, now)
	default:
		p, e := s.Project(a.Project)
		if e != nil || p.Room != r.ID {
			return ErrUnknown
		}
		switch a.Kind {
		case "default":
			r.Default = p.ID
			err = s.SaveRoom(r)
		case "pause", "resume":
			p.Paused = a.Kind == "pause"
			err = s.SaveProject(p, now)
		case "restore":
			err = s.Restore(p.ID, a.Value, now)
		case "rules":
			p.Rules = strings.TrimSpace(a.Value)
			err = s.SaveProject(p, now)
		case "settings":
			v := a.Settings
			if v == nil {
				return ErrInvalid
			}
			p.Daily, p.Images, p.Schedule, p.Length, p.Limit, p.Rules = v.Daily, v.Images, v.Schedule, v.Length, v.Limit, strings.TrimSpace(v.Rules)
			err = s.SaveProject(p, now)
		default:
			return ErrInvalid
		}
	}
	if err == nil && a.ID != "" {
		_, err = s.db.Exec("INSERT OR IGNORE INTO actions VALUES(?,?)", a.ID, now.Unix())
	}
	return err
}
