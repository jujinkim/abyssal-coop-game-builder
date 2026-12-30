package core

import (
	"database/sql"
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

// Apply reads the current settings, changes them and records the action ID in
// one transaction. Concurrent commands therefore build on each other, and a
// redelivered command is never applied twice.
func (s *Store) Apply(role Role, a Action, now time.Time) error {
	if role < Owner {
		return ErrDenied
	}
	if a.ID != "" && !ValidID.MatchString(a.ID) {
		return ErrInvalid
	}
	err := s.tx(func(tx *sql.Tx) error {
		if a.ID != "" {
			res, err := tx.Exec("INSERT OR IGNORE INTO actions VALUES(?,?)", a.ID, now.Unix())
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return err
			}
		}
		return s.apply(tx, a, now)
	})
	if err == nil {
		s.Signal()
	}
	return err
}

func (s *Store) apply(tx *sql.Tx, a Action, now time.Time) error {
	r, err := s.getRoom(tx, a.Room)
	if err != nil {
		return ErrUnknown
	}
	switch a.Kind {
	case "start-game", "create":
		p := NewProject(a.Room, strings.TrimSpace(a.Value))
		if a.Settings != nil {
			p.Rules = strings.TrimSpace(a.Settings.Rules)
		}
		if a.Kind == "create" {
			return s.putProject(tx, p, now)
		}
		if a.Window == nil || a.Project != "" {
			return ErrInvalid
		}
		return s.startFromChat(tx, p, *a.Window, now)
	case "room-rules":
		r.Rules = strings.TrimSpace(a.Value)
		return s.saveRoom(tx, r)
	}
	p, err := s.getProject(tx, a.Project)
	if err != nil || p.Room != r.ID {
		return ErrUnknown
	}
	switch a.Kind {
	case "default":
		r.Default = p.ID
		return s.saveRoom(tx, r)
	case "restore":
		return restore(tx, p.ID, a.Value, now)
	case "pause", "resume":
		p.Paused = a.Kind == "pause"
	case "rules":
		p.Rules = strings.TrimSpace(a.Value)
	case "settings":
		v := a.Settings
		if v == nil {
			return ErrInvalid
		}
		p.Daily, p.Images, p.Schedule, p.Length, p.Limit, p.Rules = v.Daily, v.Images, v.Schedule, v.Length, v.Limit, strings.TrimSpace(v.Rules)
	default:
		return ErrInvalid
	}
	return s.putProject(tx, p, now)
}
