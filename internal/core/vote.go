package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const VoteLimit = 180 * time.Second

// clean filters and shortens model text for a poll. Filtering normalizes some
// characters, so the second pass yields the stable form that Valid requires.
func (q Question) clean() Question {
	plain := func(s string, n int) string { return strings.TrimSpace(Clean(Clean(s, n), n)) }
	q.Prompt = plain(q.Prompt, 200)
	q.Options = slices.Clone(q.Options)
	for i, o := range q.Options {
		q.Options[i] = plain(o, 80)
	}
	return q
}
func (q Question) Valid() bool {
	if q.Prompt == "" || q.Prompt != Clean(q.Prompt, 200) || len(q.Options) < 2 || len(q.Options) > 5 || q.Recommend < 0 || q.Recommend >= len(q.Options) {
		return false
	}
	seen := map[string]bool{}
	for _, o := range q.Options {
		if o == "" || Clean(o, 80) != o || seen[o] {
			return false
		}
		seen[o] = true
	}
	return true
}
func Winner(counts []int, recommend int) int {
	best := 0
	for i, n := range counts {
		if n > counts[best] || n == counts[best] && i == recommend {
			best = i
		}
	}
	return best
}
func (s *Store) StartPoll(j Job, room string, q Question, now time.Time) (Poll, error) {
	p := Poll{Question: q, ID: ID(), Project: j.Project, Room: room, Counts: make([]int, len(q.Options))}
	if !q.Valid() || HasSecret(encode(q), s.secrets()) {
		return p, ErrInvalid
	}
	err := s.tx(func(tx *sql.Tx) error {
		var waited int64
		if err := tx.QueryRow(`SELECT waited FROM jobs JOIN projects ON jobs.project=projects.id WHERE jobs.id=? AND project=? AND room=? AND state='running' AND invalid=0`, j.ID, j.Project, room).Scan(&waited); err != nil {
			return err
		}
		left := VoteLimit.Milliseconds() - waited
		if left <= 0 {
			return ErrExpired
		}
		p.Until = now.UnixMilli() + left
		// Reserve the remaining budget before announcing the poll. A restart
		// cannot turn a three-minute job allowance into a recurring wait.
		if _, err := tx.Exec("UPDATE jobs SET waited=? WHERE id=?", VoteLimit.Milliseconds(), j.ID); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO polls VALUES(?,?,?,?,?,?)", p.ID, j.ID, j.Project, room, string(encode(q)), p.Until)
		return err
	})
	return p, err
}
func (s *Store) Vote(room, poll, platform, account string, choice int, now time.Time) error {
	if !ValidActor(platform, account) {
		return ErrDenied
	}
	return s.tx(func(tx *sql.Tx) error {
		var data string
		var q Question
		if err := tx.QueryRow("SELECT question FROM polls WHERE id=? AND room=? AND until_ms>?", poll, room, now.UnixMilli()).Scan(&data); err != nil {
			return ErrExpired
		}
		if json.Unmarshal([]byte(data), &q) != nil || choice < 0 || choice >= len(q.Options) {
			return ErrInvalid
		}
		_, err := tx.Exec("INSERT OR REPLACE INTO votes VALUES(?,?,?)", poll, s.Vault.Hash("vote", poll, platform, account), choice)
		return err
	})
}
func (s *Store) Poll(pid string) (*Poll, error) {
	var p Poll
	var data string
	err := s.db.QueryRow("SELECT id,project,room,question,until_ms FROM polls WHERE project=?", pid).Scan(&p.ID, &p.Project, &p.Room, &data, &p.Until)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(data), &p.Question); err != nil {
		return nil, err
	}
	p.Counts = make([]int, len(p.Options))
	rows, err := s.db.Query("SELECT choice,count(*) FROM votes WHERE poll=? GROUP BY choice", p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c, n int
		if err = rows.Scan(&c, &n); err != nil {
			return nil, err
		}
		if c >= 0 && c < len(p.Counts) {
			p.Counts[c] = n
		}
	}
	return &p, rows.Err()
}
func (s *Store) ClosePoll(p Poll, failed bool, now time.Time) int {
	winner := p.Recommend
	if !failed {
		if current, err := s.Poll(p.Project); err == nil && current != nil && current.ID == p.ID {
			winner = Winner(current.Counts, p.Recommend)
		}
	}
	err := s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE jobs SET waited=max(0,waited-?) WHERE id=(SELECT job FROM polls WHERE id=?)", max(int64(0), p.Until-now.UnixMilli()), p.ID); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM polls WHERE id=?", p.ID)
		return err
	})
	if err != nil {
		return p.Recommend
	}
	return winner
}

type Broadcast func(context.Context, Room, Notice) error

func (s *Store) Ask(ctx context.Context, j Job, r Room, name string, q Question, send Broadcast) int {
	if send == nil || len(r.Links) == 0 {
		return q.Recommend
	}
	p, err := s.StartPoll(j, r.ID, q, time.Now())
	if err != nil {
		return q.Recommend
	}
	end := time.UnixMilli(p.Until)
	until, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	msg := fmt.Sprintf("[%s] %s\n", name, p.Prompt)
	for i, o := range p.Options {
		msg += fmt.Sprintf("\n%d. %s", i+1, o)
		if i == p.Recommend {
			msg += " ★"
		}
	}
	left := int(time.Until(end).Seconds())
	msg += fmt.Sprintf("\n\n%02d:%02d %s", left/60, left%60, Local(r.Language, "남음", "left"))
	// One disconnected chat must not end the vote for everyone else.
	if err = send(until, r, Notice{Text: msg, Poll: &p}); err != nil && !errors.Is(err, ErrPartial) {
		return s.ClosePoll(p, true, time.Now())
	}
	<-until.Done()
	return s.ClosePoll(p, ctx.Err() != nil, time.Now())
}
