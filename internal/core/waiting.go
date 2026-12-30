package core

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// A collecting room has no game, schedule or AI job. Reserve only a random
// encryption scope so starting later never requires decrypting the backlog.
func (s *Store) BeginWaiting(room string, config any, now time.Time) error {
	lock := s.publication(room)
	lock.Lock()
	defer lock.Unlock()
	return s.tx(func(tx *sql.Tx) error {
		return s.beginWaiting(tx, room, config, now)
	})
}

func (s *Store) beginWaiting(tx *sql.Tx, room string, config any, now time.Time) error {
	r, err := s.getRoom(tx, room)
	if err != nil {
		return err
	}
	if r.Default != "" || len(r.Links) == 0 {
		return ErrInvalid
	}
	res, err := tx.Exec(`INSERT OR IGNORE INTO waiting_rooms(room,project,started)
  SELECT ?,?,? WHERE NOT EXISTS(SELECT 1 FROM projects WHERE room=?)`, room, ID(), now.Unix(), room)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrChanged
	}
	_, err = tx.Exec("INSERT OR REPLACE INTO private VALUES(?,?)", "config", s.Vault.Seal("config", encode(config)))
	return err
}

// Use the default project's text limits and independent, rotating author
// buckets. No attachments are downloaded while no project is configured.
func (s *Store) collectWaiting(r Room, l Link, in Incoming, now time.Time, seq int64, actor, seed string) (bool, error) {
	text := s.cleanText(in, strings.TrimSpace(in.Text), defaultLength)
	if text == "" {
		return false, nil
	}
	scope := s.linkID(r.ID, l)
	var inserted bool
	err := s.tx(func(tx *sql.Tx) error {
		var id string
		var started int64
		err := tx.QueryRow(`SELECT project,started FROM waiting_rooms WHERE room=?
   AND EXISTS(SELECT 1 FROM consent WHERE link=? AND actor=? AND seed=?)`, r.ID, scope, actor, seed).Scan(&id, &started)
		if errors.Is(err, sql.ErrNoRows) {
			// If the project started during intake, retry against the new default.
			live, e := s.getRoom(tx, r.ID)
			if e == nil && live.Default != "" {
				return ErrChanged
			}
			return e
		}
		if err != nil {
			return err
		}
		if in.At.Unix() < started {
			return nil
		}
		result, err := tx.Exec("INSERT OR IGNORE INTO seen VALUES(?,?)", s.Vault.Hash("message", l.Key(), in.ID), now.Add(48*time.Hour).Unix())
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return err
		}
		const span = defaultSchedule * 60
		cycle := started + (now.Unix()-started)/span*span
		bucket := s.Bucket(seed, id, cycle)
		_, err = tx.Exec("INSERT INTO waiting_messages(seq,project,cycle,scope,bucket,sent,payload) VALUES(?,?,?,?,?,?,?)",
			seq, id, cycle, scope, bucket, in.At.UnixNano(), s.Vault.Seal("idea:"+id, encode(Idea{Text: text})))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`DELETE FROM waiting_messages WHERE seq IN
    (SELECT seq FROM waiting_messages WHERE bucket=? ORDER BY sent DESC,seq DESC LIMIT -1 OFFSET ?)`, bucket, defaultLimit); err != nil {
			return err
		}
		return tx.QueryRow("SELECT EXISTS(SELECT 1 FROM waiting_messages WHERE seq=?)", seq).Scan(&inserted)
	})
	return inserted && err == nil, err
}

// Hours contains counts by elapsed hour, with the first hour numbered 1.
// The browser can preview any interval without message text or exact times.
type WaitingStatus struct {
	Error string        `json:"error,omitempty"`
	Since int64         `json:"since"`
	Count int           `json:"count"`
	Hours map[int64]int `json:"hours"`
}

func (s *Store) Waiting(room string, now time.Time) (*WaitingStatus, error) {
	const hour = int64(time.Hour)
	rows, err := s.db.Query(`SELECT w.started,coalesce(max(1,(?-m.sent+?-1)/?),1) AS age,count(m.seq)
  FROM waiting_rooms w LEFT JOIN waiting_messages m ON m.project=w.project
  WHERE w.room=? GROUP BY age`, now.UnixNano(), hour, hour, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var status *WaitingStatus
	for rows.Next() {
		var started, age int64
		var count int
		if err = rows.Scan(&started, &age, &count); err != nil {
			return nil, err
		}
		if status == nil {
			status = &WaitingStatus{Since: started, Hours: map[int64]int{}}
		}
		if count != 0 {
			status.Hours[age] = count
			status.Count += count
		}
	}
	return status, rows.Err()
}

// Amount denotes rolling hours or 24-hour days, measured by original send
// time on the host. "new" explicitly discards the backlog and starts fresh.
type StartWindow struct {
	Unit   string `json:"unit"`
	Amount int64  `json:"amount,omitempty"`
}

func (w StartWindow) cutoff(now time.Time, started int64) (int64, error) {
	var span int64
	switch w.Unit {
	case "new", "all":
		if w.Amount != 0 {
			return 0, ErrInvalid
		}
		return 0, nil
	case "hours":
		span = 3600
	case "days":
		span = 86400
	default:
		return 0, ErrInvalid
	}
	if w.Amount < 1 {
		return 0, ErrInvalid
	}
	// Oversized ranges include the entire backlog. Compare before multiplying.
	if w.Amount > (now.Unix()-started)/span {
		return 0, nil
	}
	return now.Add(-time.Duration(w.Amount*span) * time.Second).UnixNano(), nil
}

func (s *Store) startFromChat(p Project, w StartWindow, now time.Time) error {
	if !p.Valid() || HasSecret(encode(p), s.secrets()) {
		return ErrInvalid
	}
	lock := s.publication(p.Room)
	lock.Lock()
	defer lock.Unlock()
	err := s.tx(func(tx *sql.Tx) error {
		var started int64
		if err := tx.QueryRow("SELECT project,started FROM waiting_rooms WHERE room=?", p.Room).Scan(&p.ID, &started); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrChanged
			}
			return err
		}
		after, err := w.cutoff(now, started)
		if err != nil {
			return err
		}
		if err = s.saveProject(tx, p, now); err != nil {
			return err
		}
		if w.Unit != "new" {
			res, err := tx.Exec(`INSERT INTO messages(seq,project,cycle,scope,bucket,sent,payload,image,explicit)
    SELECT seq,project,cycle,scope,bucket,sent,payload,0,0 FROM waiting_messages WHERE project=? AND sent>=?`, p.ID, after)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				if err != nil {
					return err
				}
				return ErrEmpty
			}
			if _, err = tx.Exec("INSERT INTO jobs(project,cutoff) VALUES(?,?)", p.ID, now.Unix()); err != nil {
				return err
			}
		}
		// ON DELETE CASCADE clears both the transferred rows and excluded messages.
		_, err = tx.Exec("DELETE FROM waiting_rooms WHERE room=?", p.Room)
		return err
	})
	if err == nil {
		s.Signal()
	}
	return err
}
