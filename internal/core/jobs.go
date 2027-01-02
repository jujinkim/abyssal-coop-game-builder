package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type Cycle struct {
	Project               Project
	Number, Count, Images int
	Next                  int64
}
type Job struct {
	ID      int64  `json:"id"`
	Project string `json:"project"`
	Target  string `json:"target,omitempty"`
	State   string `json:"state"`
	Stage   string `json:"stage"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
	Code    string `json:"code,omitempty"`
	Result  Result `json:"result"`
	Commit  string `json:"commit,omitempty"`
	URL     string `json:"url,omitempty"`
}
type Status struct {
	Project
	Next       int64  `json:"next"`
	Cycles     int    `json:"cycles"`
	Count      int    `json:"count"`
	ImageCount int    `json:"imageCount"`
	Live       string `json:"live"`
	URL        string `json:"url"`
	Jobs       []Job  `json:"jobs"`
	Poll       *Poll  `json:"poll,omitempty"`
}
type RoomStatus struct {
	Room
	Projects []Status       `json:"projects"`
	Role     Role           `json:"role"`
	Waiting  *WaitingStatus `json:"waiting,omitempty"`
}

func (s *Store) Deadline() time.Time {
	var n sql.NullInt64
	if s.db.QueryRow("SELECT MIN(next) FROM projects WHERE paused=0").Scan(&n) != nil || !n.Valid {
		return time.Now().Add(time.Minute)
	}
	return time.Unix(n.Int64, 0)
}
func (s *Store) Advance(now time.Time) ([]Cycle, error) {
	var due []Cycle
	err := s.tx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id,config,next,cycles FROM projects WHERE paused=0 AND next<=? ORDER BY next,rowid`, now.Unix())
		if err != nil {
			return err
		}
		for rows.Next() {
			var c Cycle
			var data []byte
			var id string
			if err = rows.Scan(&id, &data, &c.Next, &c.Number); err == nil {
				err = s.decode("project:"+id, data, &c.Project)
			}
			if err != nil {
				rows.Close()
				return err
			}
			due = append(due, c)
		}
		if err = rows.Close(); err != nil {
			return err
		}
		for i := range due {
			c := &due[i]
			span := int64(c.Project.Schedule * 60)
			delta := (now.Unix() - c.Next) / span
			cutoff := c.Next + span*delta
			c.Next = cutoff + span
			c.Number += int(delta) + 1
			if err = tx.QueryRow("SELECT count(*),coalesce(sum(image),0) FROM messages WHERE project=? AND job=0 AND cycle<=? AND cycle>=?", c.Project.ID, cutoff, cutoff-delta*span).Scan(&c.Count, &c.Images); err != nil {
				return err
			}
			if _, err = tx.Exec("UPDATE projects SET next=?,cycles=? WHERE id=?", c.Next, c.Number, c.Project.ID); err != nil {
				return err
			}
			if c.Count == 0 {
				continue
			}
			// A busy project gets one follow-up build spanning every elapsed window.
			res, err := tx.Exec("UPDATE jobs SET cutoff=? WHERE project=? AND state='queued' AND target=''", cutoff, c.Project.ID)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				if _, err = tx.Exec("INSERT INTO jobs(project,cutoff) VALUES(?,?)", c.Project.ID, cutoff); err != nil {
					return err
				}
			}
		}
		// A collecting room can stay without a project for days.
		if _, err = tx.Exec("DELETE FROM seen WHERE expires<=?", now.Unix()); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM bridge_outbox WHERE expires<=?", now.UnixMilli()); err != nil {
			return err
		}
		if len(due) > 0 {
			if _, err = tx.Exec("DELETE FROM actions WHERE applied<?", now.Add(-72*time.Hour).Unix()); err != nil {
				return err
			}
		}
		return nil
	})
	return due, err
}
func (s *Store) Restore(pid, commit string, now time.Time) error {
	err := s.tx(func(tx *sql.Tx) error { return restore(tx, pid, commit, now) })
	if err == nil {
		s.Signal()
	}
	return err
}
func restore(tx *sql.Tx, pid, commit string, now time.Time) error {
	if commit == "" {
		return ErrInvalid
	}
	res, err := tx.Exec(`INSERT INTO jobs(project,cutoff,target) SELECT ?,?,? WHERE EXISTS (SELECT 1 FROM jobs WHERE project=? AND commit_id=? AND state='success')`, pid, now.Unix(), commit, pid, commit)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrUnknown
	}
	return nil
}

// ResumeRunner releases interrupted jobs only after a successful host check.
// The wait survives a restart and keeps later restores in project order.
func (s *Store) ResumeRunner() error { return s.resume("stage='runner-wait'") }

// CutOff lists games whose release the server left unfinished when it stopped.
// The public version may differ from the recorded one, so their jobs wait.
func (s *Store) CutOff() ([]string, error) {
	rows, err := s.db.Query("SELECT DISTINCT project FROM jobs WHERE state='queued' AND stage='recover'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Recovered lets a game's jobs start again after Engine.Recover.
func (s *Store) Recovered(pid string) error { return s.resume("stage='recover' AND project=?", pid) }
func (s *Store) resume(where string, args ...any) error {
	res, err := s.db.Exec("UPDATE jobs SET stage='' WHERE state='queued' AND "+where, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.Signal()
	}
	return nil
}

func (s *Store) Claim(now time.Time) (Job, error) {
	var j Job
	err := s.tx(func(tx *sql.Tx) error {
		for {
			var cutoff int64
			err := tx.QueryRow(`SELECT j.id,project,target,cutoff FROM jobs j JOIN projects p ON j.project=p.id
				WHERE j.state='queued' AND p.paused=0
				AND NOT EXISTS(SELECT 1 FROM jobs b WHERE b.project=j.project AND
					(b.state='running' OR (b.state='queued' AND b.stage IN ('runner-wait','recover'))))
				ORDER BY j.id LIMIT 1`).Scan(&j.ID, &j.Project, &j.Target, &cutoff)
			if errors.Is(err, sql.ErrNoRows) {
				j = Job{}
				return nil
			}
			if err != nil {
				return err
			}
			if j.Target == "" {
				res, err := tx.Exec("UPDATE messages SET job=? WHERE project=? AND job=0 AND cycle<=?", j.ID, j.Project, cutoff)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					if _, err = tx.Exec("DELETE FROM jobs WHERE id=?", j.ID); err != nil {
						return err
					}
					continue
				}
			}
			j.State = "running"
			j.Stage = "planning"
			j.Started = now.Unix()
			_, err = tx.Exec("UPDATE jobs SET state='running',stage=?,started=?,invalid=0 WHERE id=?", j.Stage, j.Started, j.ID)
			return err
		}
	})
	return j, err
}
func (s *Store) Stage(id int64, stage string) error {
	_, err := s.db.Exec("UPDATE jobs SET stage=? WHERE id=? AND state='running'", stage, id)
	return err
}

// Seal is the point of no return for a release. In one transaction it confirms
// that the reviewed rules, settings and material still hold, then moves the job
// past the reach of invalidate. Later edits and withdrawals commit immediately
// and apply to the next version. False means the candidate needs a new review.
func (s *Store) Seal(j Job, r Room, p Project) (bool, error) {
	sealed := false
	err := s.tx(func(tx *sql.Tx) error {
		live, err := s.getProject(tx, p.ID)
		if err != nil {
			return err
		}
		room, err := s.getRoom(tx, live.Room)
		if err != nil {
			return err
		}
		var active bool
		if err = tx.QueryRow("SELECT state='running' AND invalid=0 FROM jobs WHERE id=?", j.ID).Scan(&active); err != nil {
			return err
		}
		if live.Paused || !active {
			return ErrChanged
		}
		if live != p || instructions(room, live) != instructions(r, p) {
			return nil
		}
		_, err = tx.Exec("UPDATE jobs SET stage='save' WHERE id=?", j.ID)
		sealed = err == nil
		return err
	})
	return sealed && err == nil, err
}

// Active reports whether the job may continue: its material and permission
// still hold and the game is not paused.
func (s *Store) Active(id int64) bool {
	ok, err := s.active(id)
	return ok && err == nil
}
func (s *Store) active(id int64) (ok bool, err error) {
	err = s.db.QueryRow("SELECT state='running' AND invalid=0 AND paused=0 FROM jobs JOIN projects ON jobs.project=projects.id WHERE jobs.id=?", id).Scan(&ok)
	return ok, err
}

// Watch cancels the returned context with ErrChanged as soon as the job stops
// being active. A model call or vote that can no longer count ends at once
// instead of running up costs until its next check.
func (s *Store) Watch(ctx context.Context, id int64) (context.Context, context.CancelFunc) {
	watched, cancel := context.WithCancelCause(ctx)
	go func() {
		for {
			changed := s.nextCommit()
			if ok, err := s.active(id); err == nil && !ok {
				cancel(ErrChanged)
				return
			}
			select {
			case <-changed:
			case <-watched.Done():
				return
			}
		}
	}()
	return watched, func() { cancel(context.Canceled) }
}

// Read bounded pages and release the database connection before calling the
// agent. Each page starts after the last (original timestamp, receive sequence).
func (s *Store) Ideas(ctx context.Context, j Job, budget int, consume func([]Idea) error) error {
	var sent, seq int64
	var chunk []Idea
	size := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !s.Active(j.ID) {
			return ErrChanged
		}
		rows, err := s.db.Query(`SELECT seq,sent,payload FROM messages WHERE job=? AND (sent,seq)>(?,?) ORDER BY sent,seq LIMIT 64`, j.ID, sent, seq)
		if err != nil {
			return err
		}
		var page []Idea
		for rows.Next() {
			var data []byte
			var item Idea
			if err = rows.Scan(&seq, &sent, &data); err == nil {
				err = s.decode("idea:"+j.Project, data, &item)
			}
			if err != nil {
				rows.Close()
				return err
			}
			page = append(page, item)
		}
		if err = rows.Close(); err != nil {
			return err
		}
		for _, item := range page {
			n := len(encode(item)) + 1
			if size+n > budget && len(chunk) > 0 {
				if err = consume(chunk); err != nil {
					return err
				}
				chunk = nil
				size = 0
			}
			chunk = append(chunk, item)
			size += n
		}
		if len(page) < 64 {
			break
		}
	}
	if len(chunk) > 0 {
		return consume(chunk)
	}
	return nil
}

// Finish records an outcome. When the job was invalidated meanwhile it queues
// the remaining material again and returns ErrChanged: the caller must drop the
// result, which may still describe withdrawn messages.
func (s *Store) Finish(j Job, res Result, commit, url string, cause error, now time.Time) error {
	discarded := false
	err := s.tx(func(tx *sql.Tx) error {
		var invalid bool
		if err := tx.QueryRow("SELECT invalid FROM jobs WHERE id=? AND state='running'", j.ID).Scan(&invalid); err != nil {
			return err
		}
		interrupted := errors.Is(cause, ErrChanged) || errors.Is(cause, context.Canceled) || errors.Is(cause, ErrRunnerUnavailable)
		if invalid || interrupted {
			discarded = !interrupted
			stage := ""
			if errors.Is(cause, ErrRunnerUnavailable) {
				stage = "runner-wait"
			}
			if _, err := tx.Exec("UPDATE messages SET job=0 WHERE job=?", j.ID); err != nil {
				return err
			}
			_, err := tx.Exec("UPDATE jobs SET state='queued',stage=CASE stage WHEN 'deploy' THEN 'recover' ELSE ? END,started=0,invalid=0 WHERE id=?", stage, j.ID)
			return err
		}
		state, code := "success", ""
		if cause != nil {
			state = "failed"
			code = Code(cause)
			commit = ""
			url = ""
		}
		if cause == nil && commit != "" {
			if _, err := tx.Exec("UPDATE projects SET live=?,url=? WHERE id=?", commit, url, j.Project); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM messages WHERE job=?", j.ID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM polls WHERE job=?", j.ID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE jobs SET state=?,stage='',code=?,result=?,commit_id=?,url=?,ended=? WHERE id=?", state, code, string(encode(res)), commit, url, now.Unix(), j.ID)
		return err
	})
	if err == nil && discarded {
		return ErrChanged
	}
	return err
}
func (s *Store) History(pid string, before int64, limit int) ([]Job, error) {
	out := []Job{}
	rows, err := s.db.Query(`SELECT id,project,target,state,stage,started,ended,code,result,commit_id,url FROM jobs WHERE project=? AND (?=0 OR id<?) ORDER BY id DESC LIMIT ?`, pid, before, before, min(100, max(1, limit)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var j Job
		var res string
		if err = rows.Scan(&j.ID, &j.Project, &j.Target, &j.State, &j.Stage, &j.Started, &j.Ended, &j.Code, &res, &j.Commit, &j.URL); err != nil {
			return nil, err
		}
		if res != "" {
			if err = json.Unmarshal([]byte(res), &j.Result); err != nil {
				return nil, err
			}
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
func (s *Store) Snapshot(public bool) ([]RoomStatus, error) {
	rooms, err := s.Rooms()
	if err != nil {
		return nil, err
	}
	out := []RoomStatus{}
	for _, r := range rooms {
		rs := RoomStatus{Room: r, Projects: []Status{}, Role: Admin}
		if public {
			rs.Room = r.Public()
			rs.Role = Viewer
		} else {
			rs.Owners = nil
		}
		projects, err := s.Projects(r.ID)
		if err != nil {
			return nil, err
		}
		if len(projects) == 0 {
			rs.Waiting, err = s.Waiting(r.ID, time.Now())
			if err != nil {
				return nil, err
			}
		}
		for _, p := range projects {
			st := Status{Project: p}
			if public {
				st.Project = p.Public()
			}
			if err = s.db.QueryRow(`SELECT next,cycles,live,url,(SELECT count(*) FROM messages WHERE project=? AND job=0),(SELECT count(*) FROM messages WHERE project=? AND job=0 AND image=1) FROM projects WHERE id=?`, p.ID, p.ID, p.ID).Scan(&st.Next, &st.Cycles, &st.Live, &st.URL, &st.Count, &st.ImageCount); err != nil {
				return nil, err
			}
			if st.Jobs, err = s.History(p.ID, 0, 30); err != nil {
				return nil, err
			}
			if st.Poll, err = s.Poll(p.ID); err != nil {
				return nil, err
			}
			rs.Projects = append(rs.Projects, st)
		}
		out = append(out, rs)
	}
	return out, nil
}
