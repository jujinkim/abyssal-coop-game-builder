package core

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"
)

// Native providers can report timestamps rounded to the second. The bridge
// requires milliseconds so a delayed pre-consent event in the same second
// cannot enter the backlog.
func consentTime(platform string, at time.Time) int64 {
	if platform == Bridge {
		return at.UnixMilli()
	}
	return at.Unix()
}

func (s *Store) Consent(r Room, l Link, author string, join bool, now time.Time) error {
	if !ValidActor(l.Platform, author) {
		return ErrDenied
	}
	actor := s.Vault.Account(l.Platform, author)
	return s.tx(func(tx *sql.Tx) error {
		if !join {
			return s.forget(tx, r.ID, l, actor)
		}
		live, err := s.getRoom(tx, r.ID)
		if err != nil {
			return err
		}
		for _, x := range live.Links {
			if x.Key() == l.Key() && (x.Platform != Telegram || x.TelegramApproved) {
				_, err = tx.Exec("INSERT OR IGNORE INTO consent VALUES(?,?,?,?)", s.linkID(r.ID, l), actor, ID(), consentTime(l.Platform, now))
				return err
			}
		}
		return ErrDenied
	})
}
func (s *Store) Joined(r Room, l Link, author string) bool {
	var x int
	return s.db.QueryRow("SELECT 1 FROM consent WHERE link=? AND actor=?", s.linkID(r.ID, l), s.Vault.Account(l.Platform, author)).Scan(&x) == nil
}

// invalidate discards running work whose material or permission was taken away.
// A sealed release already passed its last check and completes unchanged.
func invalidate(tx *sql.Tx, where string, args ...any) error {
	_, err := tx.Exec("UPDATE jobs SET invalid=1 WHERE state='running' AND stage NOT IN ('save','deploy') AND "+where, args...)
	return err
}
func (s *Store) forget(tx *sql.Tx, room string, l Link, actor string) error {
	link := s.linkID(room, l)
	if actor == "" {
		if err := invalidate(tx, "id IN (SELECT job FROM messages WHERE scope=?)", link); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM messages WHERE scope=?", link); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM waiting_messages WHERE scope=?", link); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM consent WHERE link=?", link)
		return err
	}
	var seed string
	err := tx.QueryRow("SELECT seed FROM consent WHERE link=? AND actor=?", link, actor).Scan(&seed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var pid string
	var cycle int64
	for {
		err = tx.QueryRow(`SELECT project,cycle FROM messages WHERE scope=?1 AND (project,cycle)>(?2,?3)
			UNION ALL SELECT project,cycle FROM waiting_messages WHERE scope=?1 AND (project,cycle)>(?2,?3)
			ORDER BY project,cycle LIMIT 1`, link, pid, cycle).Scan(&pid, &cycle)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return err
		}
		bucket := s.Bucket(seed, pid, cycle)
		if err = invalidate(tx, "id IN (SELECT job FROM messages WHERE bucket=?)", bucket); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM messages WHERE bucket=?", bucket); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM waiting_messages WHERE bucket=?", bucket); err != nil {
			return err
		}
	}
	_, err = tx.Exec("DELETE FROM consent WHERE link=? AND actor=?", link, actor)
	return err
}
func (s *Store) restrict(tx *sql.Tx, p Project) error {
	if err := invalidate(tx, "project=?", p.ID); err != nil {
		return err
	}
	if !p.Daily {
		if _, err := tx.Exec("DELETE FROM messages WHERE project=? AND explicit=0", p.ID); err != nil {
			return err
		}
	}
	if p.Images {
		return nil
	}
	for {
		rows, err := tx.Query("SELECT seq,payload FROM messages WHERE project=? AND image=1 LIMIT 64", p.ID)
		if err != nil {
			return err
		}
		var ids []int64
		var items []Idea
		for rows.Next() {
			var id int64
			var data []byte
			var idea Idea
			if err = rows.Scan(&id, &data); err == nil {
				err = s.decode("idea:"+p.ID, data, &idea)
			}
			if err != nil {
				rows.Close()
				return err
			}
			idea.Visual = ""
			ids = append(ids, id)
			items = append(items, idea)
		}
		if err = rows.Close(); err != nil {
			return err
		}
		for i, id := range ids {
			if items[i].Text == "" {
				_, err = tx.Exec("DELETE FROM messages WHERE seq=?", id)
			} else {
				_, err = tx.Exec("UPDATE messages SET payload=?,image=0 WHERE seq=?", s.Vault.Seal("idea:"+p.ID, encode(items[i])), id)
			}
			if err != nil {
				return err
			}
		}
		if len(ids) < 64 {
			return nil
		}
	}
}

var tag = regexp.MustCompile(`\[([^\[\]\n]*)\]`)

func (s *Store) Route(r Room, text string) (Project, string, bool, error) {
	id := r.Default
	match := tag.FindAllStringSubmatch(text, -1)
	if len(match) > 0 {
		name := strings.ToLower(strings.TrimSpace(match[0][1]))
		for _, m := range match {
			if strings.ToLower(strings.TrimSpace(m[1])) != name {
				return Project{}, "", true, ErrUnknown
			}
		}
		if err := s.db.QueryRow("SELECT id FROM projects WHERE room=? AND name=?", r.ID, name).Scan(&id); err != nil {
			return Project{}, "", true, ErrUnknown
		}
		text = tag.ReplaceAllString(text, "")
	} else if strings.ContainsAny(text, "[]") {
		return Project{}, "", true, ErrUnknown
	}
	p, err := s.Project(id)
	if err != nil || p.Room != r.ID {
		return Project{}, "", false, ErrUnknown
	}
	if p.Paused {
		return p, "", len(match) > 0, ErrPaused
	}
	return p, text, len(match) > 0, nil
}
func (s *Store) Collect(ctx context.Context, in Incoming, now time.Time) (bool, error) {
	seq := s.receiveSeq.Add(1)
	text := strings.TrimSpace(in.Text)
	if in.Bot || in.Action != "" || strings.HasPrefix(text, "/") || strings.HasPrefix(text, "!") || !ValidActor(in.Link.Platform, in.Author) || in.ID == "" {
		return false, nil
	}
	r, l, err := s.Lookup(in.Link)
	if err != nil {
		return false, nil
	}
	if l.Platform == Telegram && !l.TelegramApproved {
		return false, ErrDenied
	}
	actor := s.Vault.Account(l.Platform, in.Author)
	link := s.linkID(r.ID, l)
	var seed string
	var joined int64
	if s.db.QueryRow("SELECT seed,joined FROM consent WHERE link=? AND actor=?", link, actor).Scan(&seed, &joined) != nil {
		return false, nil
	}
	if in.At.IsZero() {
		in.At = now
	}
	if consentTime(l.Platform, in.At) < joined || in.At.After(now.Add(5*time.Minute)) {
		return false, nil
	}
	if r.Default == "" && !strings.ContainsAny(text, "[]") {
		inserted, err := s.collectWaiting(r, l, in, now, seq, actor, seed)
		if !errors.Is(err, ErrChanged) {
			return inserted, err
		}
		r, err = s.Room(r.ID)
		if err != nil {
			return false, err
		}
	}
	p, body, explicit, err := s.Route(r, text)
	if err != nil {
		// Ordinary conversation is not a request. Only a tag deserves a reply.
		if !explicit {
			return false, nil
		}
		return false, err
	}
	if !explicit && !p.Daily {
		return false, nil
	}
	idea := Idea{Text: s.cleanText(in, body, p.Length)}
	if in.Image != nil && p.Images {
		if data, e := in.Image(ctx); e == nil {
			idea.Visual, _ = Visual(data)
		}
	}
	if idea.Text == "" && idea.Visual == "" {
		return false, nil
	}
	inserted := false
	err = s.tx(func(tx *sql.Tx) error {
		// Re-check after any download. A re-join must not revive an old request.
		var next int64
		err := tx.QueryRow(`SELECT next FROM projects, consent WHERE projects.id=? AND paused=0 AND link=? AND actor=? AND seed=?`, p.ID, link, actor, seed).Scan(&next)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		current, err := s.getProject(tx, p.ID)
		if err != nil {
			return err
		}
		if !current.Daily && !explicit || !current.Images && idea.Text == "" {
			return nil
		}
		if !current.Images {
			idea.Visual = ""
		}
		idea.Text = Truncate(idea.Text, current.Length)
		if next <= now.Unix() {
			span := int64(current.Schedule * 60)
			next += ((now.Unix()-next)/span + 1) * span
		}
		result, err := tx.Exec("INSERT OR IGNORE INTO seen VALUES(?,?)", s.Vault.Hash("message", l.Key(), in.ID), now.Add(48*time.Hour).Unix())
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		bucket := s.Bucket(seed, p.ID, next)
		_, err = tx.Exec("INSERT INTO messages(seq,project,cycle,scope,bucket,sent,payload,image,explicit) VALUES(?,?,?,?,?,?,?,?,?)", seq, p.ID, next, link, bucket, in.At.UnixNano(), s.Vault.Seal("idea:"+p.ID, encode(idea)), idea.Visual != "", explicit)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM messages WHERE seq IN (SELECT seq FROM messages WHERE project=? AND cycle=? AND bucket=? AND job=0 ORDER BY sent DESC,seq DESC LIMIT -1 OFFSET ?)`, p.ID, next, bucket, current.Limit)
		if err != nil {
			return err
		}
		return tx.QueryRow("SELECT EXISTS(SELECT 1 FROM messages WHERE seq=?)", seq).Scan(&inserted)
	})
	return inserted && err == nil, err
}

func (s *Store) cleanText(in Incoming, body string, length int) string {
	for _, secret := range s.secrets() {
		if len(secret) >= 6 {
			body = strings.ReplaceAll(body, secret, "…")
		}
	}
	return Clean(body, length, append(in.Names, in.Author)...)
}
