package core

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

// A single writer serializes short transactions. No network or agent call
// runs inside a transaction. Rule edits, pauses and withdrawals commit at once.
// Seal orders them against a release, so a slow rollout never blocks a chat.
type Store struct {
	db         *sql.DB
	Vault      *Vault
	bridges    sync.Map // room ID -> *sync.RWMutex
	protected  atomic.Pointer[[]string]
	receiveSeq atomic.Int64
	Wake       chan struct{}

	commitMu sync.Mutex
	commit   chan struct{} // closed by the next commit, nil while nobody waits
}

// Channel credentials are invalidated between requests, one room at a time.
func (s *Store) bridgeGuard(room string) *sync.RWMutex {
	lock, _ := s.bridges.LoadOrStore(room, new(sync.RWMutex))
	return lock.(*sync.RWMutex)
}

// Protect also covers mutations coming in via chat and the remote mailbox.
func (s *Store) Protect(values []string) {
	copy := append([]string(nil), values...)
	s.protected.Store(&copy)
}
func (s *Store) secrets() []string {
	if list := s.protected.Load(); list != nil {
		return *list
	}
	return nil
}

func (s *Store) Signal() {
	select {
	case s.Wake <- struct{}{}:
	default:
	}
}
func (s *Store) Close() error { return s.db.Close() }
func OpenStore(dir string) (*Store, error) {
	v, err := OpenVault(dir)
	if err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(dir, "state.db"))
	if err != nil {
		return nil, err
	}
	if filepath.Separator == '\\' {
		path = "/" + filepath.ToSlash(path)
	}
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=secure_delete(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if err = os.Chmod(filepath.Join(dir, "state.db"), 0600); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, Vault: v, Wake: make(chan struct{}, 1)}
	var last int64
	if err = db.QueryRow("SELECT max(coalesce((SELECT max(seq) FROM messages),0),coalesce((SELECT max(seq) FROM waiting_messages),0))").Scan(&last); err != nil {
		db.Close()
		return nil, err
	}
	s.receiveSeq.Store(last)
	return s, nil
}

const schema = `
CREATE TABLE IF NOT EXISTS private(k TEXT PRIMARY KEY,v BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS rooms(id TEXT PRIMARY KEY, config BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS links(id TEXT PRIMARY KEY,room TEXT NOT NULL REFERENCES rooms);
CREATE TABLE IF NOT EXISTS bridge_channels(
 route TEXT PRIMARY KEY,room TEXT NOT NULL REFERENCES rooms,credential TEXT UNIQUE NOT NULL,
 last_poll INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS bridge_outbox(
 seq INTEGER PRIMARY KEY AUTOINCREMENT,route TEXT NOT NULL REFERENCES bridge_channels(route) ON DELETE CASCADE,
 id TEXT UNIQUE NOT NULL,payload BLOB NOT NULL,expires INTEGER NOT NULL,poll TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS bridge_pending ON bridge_outbox(route,seq);
CREATE INDEX IF NOT EXISTS bridge_expiry ON bridge_outbox(expires);
CREATE TABLE IF NOT EXISTS projects(
 id TEXT PRIMARY KEY,room TEXT NOT NULL REFERENCES rooms, name TEXT NOT NULL,
 config BLOB NOT NULL, next INTEGER NOT NULL, cycles INTEGER NOT NULL DEFAULT 0,
 paused INTEGER NOT NULL,live TEXT NOT NULL DEFAULT '',url TEXT NOT NULL DEFAULT '',
 UNIQUE(room,name));
CREATE TABLE IF NOT EXISTS consent(link TEXT, actor TEXT,seed TEXT NOT NULL, joined INTEGER NOT NULL,PRIMARY KEY(link,actor));
CREATE TABLE IF NOT EXISTS seen(id TEXT PRIMARY KEY,expires INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS seen_until ON seen(expires);
CREATE TABLE IF NOT EXISTS jobs(
 id INTEGER PRIMARY KEY AUTOINCREMENT, project TEXT NOT NULL REFERENCES projects,cutoff INTEGER NOT NULL,
 target TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'queued',stage TEXT NOT NULL DEFAULT '',
 started INTEGER NOT NULL DEFAULT 0,ended INTEGER NOT NULL DEFAULT 0, invalid INTEGER NOT NULL DEFAULT 0,
 waited INTEGER NOT NULL DEFAULT 0, code TEXT NOT NULL DEFAULT '',result TEXT NOT NULL DEFAULT '',
 commit_id TEXT NOT NULL DEFAULT '',url TEXT NOT NULL DEFAULT '');
CREATE UNIQUE INDEX IF NOT EXISTS one_running ON jobs(project) WHERE state='running';
CREATE INDEX IF NOT EXISTS waiting ON jobs(state,id);
CREATE INDEX IF NOT EXISTS timeline ON jobs(project,id);
CREATE INDEX IF NOT EXISTS pending_batches ON jobs(project) WHERE state='queued' AND target='';
CREATE TABLE IF NOT EXISTS messages(
 seq INTEGER PRIMARY KEY AUTOINCREMENT, project TEXT NOT NULL REFERENCES projects,cycle INTEGER NOT NULL,
 scope TEXT NOT NULL,bucket TEXT NOT NULL, sent INTEGER NOT NULL, payload BLOB NOT NULL, image INTEGER NOT NULL,
 explicit INTEGER NOT NULL, job INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS by_author_window ON messages(bucket);
CREATE INDEX IF NOT EXISTS by_consent_scope ON messages(scope,project,cycle);
CREATE INDEX IF NOT EXISTS by_window ON messages(project,cycle,bucket);
CREATE INDEX IF NOT EXISTS by_job ON messages(job,project,sent,seq);
CREATE TABLE IF NOT EXISTS waiting_rooms(
 room TEXT PRIMARY KEY REFERENCES rooms, project TEXT NOT NULL UNIQUE, started INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS waiting_messages(
 seq INTEGER PRIMARY KEY,project TEXT NOT NULL REFERENCES waiting_rooms(project) ON DELETE CASCADE,
 cycle INTEGER NOT NULL,scope TEXT NOT NULL,bucket TEXT NOT NULL,sent INTEGER NOT NULL,payload BLOB NOT NULL);
CREATE INDEX IF NOT EXISTS waiting_author ON waiting_messages(bucket,sent,seq);
CREATE INDEX IF NOT EXISTS waiting_scope ON waiting_messages(scope,project,cycle);
CREATE INDEX IF NOT EXISTS waiting_range ON waiting_messages(project,sent);
CREATE TABLE IF NOT EXISTS polls(id TEXT PRIMARY KEY,job INTEGER NOT NULL REFERENCES jobs,project TEXT NOT NULL,room TEXT NOT NULL,question TEXT NOT NULL,until_ms INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS votes(poll TEXT NOT NULL REFERENCES polls ON DELETE CASCADE,voter TEXT NOT NULL,choice INTEGER NOT NULL,PRIMARY KEY(poll,voter));
CREATE TABLE IF NOT EXISTS actions(id TEXT PRIMARY KEY,applied INTEGER NOT NULL);
PRAGMA user_version=3;
`

func encode(x any) []byte {
	b, err := json.Marshal(x)
	if err != nil {
		panic(err)
	}
	return b
}
func (s *Store) Put(k string, x any) error {
	_, err := s.db.Exec("INSERT OR REPLACE INTO private VALUES(?,?)", k, s.Vault.Seal(k, encode(x)))
	return err
}
func (s *Store) Get(k string, out any) error {
	var v []byte
	if err := s.db.QueryRow("SELECT v FROM private WHERE k=?", k).Scan(&v); err != nil {
		return err
	}
	return s.decode(k, v, out)
}
func (s *Store) decode(k string, v []byte, out any) error {
	data, err := s.Vault.Open(k, v)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

type queryer interface {
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}

func (s *Store) tx(f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = f(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.commitMu.Lock()
	defer s.commitMu.Unlock()
	if s.commit != nil {
		close(s.commit)
		s.commit = nil
	}
	return nil
}
func (s *Store) nextCommit() <-chan struct{} {
	s.commitMu.Lock()
	defer s.commitMu.Unlock()
	if s.commit == nil {
		s.commit = make(chan struct{})
	}
	return s.commit
}
func (s *Store) linkID(room string, l Link) string {
	// Discord participants join the logical room. Telegram consent is never
	// transferable, including between groups linked to that same room.
	if l.Platform == Discord {
		return s.Vault.Hash("link", room, Discord)
	}
	return s.Vault.Hash("link", room, l.Key())
}
func (s *Store) getRoom(q queryer, id string) (Room, error) {
	var r Room
	var data []byte
	if err := q.QueryRow("SELECT config FROM rooms WHERE id=?", id).Scan(&data); err != nil {
		return r, err
	}
	err := s.decodeRoom(id, data, &r)
	return r, err
}
func (s *Store) decodeRoom(id string, data []byte, r *Room) error {
	if err := s.decode("room:"+id, data, r); err != nil {
		return err
	}
	for i, l := range r.Links {
		if l.Platform == Bridge {
			r.Links[i].bridgeRoom = id
		}
	}
	return nil
}
func (s *Store) Room(id string) (Room, error) { return s.getRoom(s.db, id) }
func (s *Store) Rooms() ([]Room, error) {
	rows, err := s.db.Query("SELECT id,config FROM rooms ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Room{}
	for rows.Next() {
		var r Room
		var id string
		var data []byte
		if err = rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		if err = s.decodeRoom(id, data, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) Lookup(link Link) (Room, Link, error) {
	var id string
	if err := s.db.QueryRow("SELECT room FROM links WHERE id=?", s.Vault.Hash("route", link.Key())).Scan(&id); err != nil {
		return Room{}, Link{}, err
	}
	r, err := s.Room(id)
	if err != nil {
		return Room{}, Link{}, err
	}
	for _, l := range r.Links {
		if l.Key() == link.Key() && (l.Platform != Discord || l.Guild == link.Guild) {
			return r, l, nil
		}
	}
	return Room{}, Link{}, ErrDenied
}
func (s *Store) SaveRoom(r Room) error {
	guard := s.bridgeGuard(r.ID)
	guard.Lock()
	defer guard.Unlock()
	return s.tx(func(tx *sql.Tx) error { return s.saveRoom(tx, r) })
}

func (s *Store) saveRoom(tx *sql.Tx, r Room) error {
	r.Rules = plain(r.Rules)
	if !r.Valid() || HasSecret(encode(r.Public()), s.secrets()) {
		return ErrInvalid
	}
	old, err := s.getRoom(tx, r.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if r.Default != "" {
		var x int
		if tx.QueryRow("SELECT 1 FROM projects WHERE id=? AND room=?", r.Default, r.ID).Scan(&x) != nil {
			return ErrUnknown
		}
	}
	// Unlinking or withdrawing platform permission forgets unprocessed material.
	for _, l := range old.Links {
		kept := false
		for _, n := range r.Links {
			if l.Key() == n.Key() && l.Guild == n.Guild && (n.Platform != Telegram || n.TelegramApproved) {
				kept = true
			}
		}
		if !kept {
			if l.Platform == Bridge {
				if _, err = tx.Exec("DELETE FROM bridge_channels WHERE route=? AND room=?", s.Vault.Hash("route", l.Key()), r.ID); err != nil {
					return err
				}
			}
			if err = s.forget(tx, r.ID, l, ""); err != nil {
				return err
			}
		}
	}
	if _, err = tx.Exec("INSERT INTO rooms VALUES(?,?) ON CONFLICT(id) DO UPDATE SET config=excluded.config", r.ID, s.Vault.Seal("room:"+r.ID, encode(r))); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM links WHERE room=?", r.ID); err != nil {
		return err
	}
	for _, l := range r.Links {
		if _, err = tx.Exec("INSERT INTO links VALUES(?,?)", s.Vault.Hash("route", l.Key()), r.ID); err != nil {
			return ErrInvalid
		}
	}
	return nil
}
func (s *Store) getProject(q queryer, id string) (Project, error) {
	var p Project
	var data []byte
	if err := q.QueryRow("SELECT config FROM projects WHERE id=?", id).Scan(&data); err != nil {
		return p, err
	}
	err := s.decode("project:"+id, data, &p)
	return p, err
}
func (s *Store) Project(id string) (Project, error) { return s.getProject(s.db, id) }
func (s *Store) Projects(room string) ([]Project, error) {
	rows, err := s.db.Query("SELECT id,config FROM projects WHERE room=? ORDER BY rowid", room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		var id string
		var data []byte
		if err = rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		if err = s.decode("project:"+id, data, &p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *Store) SaveProject(p Project, now time.Time) error {
	err := s.tx(func(tx *sql.Tx) error { return s.putProject(tx, p, now) })
	if err == nil {
		s.Signal()
	}
	return err
}

// Configure saves an edited settings form. Pausing has its own command, so a form
// opened earlier must not undo a pause made since.
func (s *Store) Configure(p Project, now time.Time) error {
	err := s.tx(func(tx *sql.Tx) error {
		live, err := s.getProject(tx, p.ID)
		if err == nil {
			p.Paused = live.Paused
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return s.putProject(tx, p, now)
	})
	if err == nil {
		s.Signal()
	}
	return err
}

// A range selection is required to consume or discard pending chat. Only
// startFromChat may add a project to a room that is still collecting.
func (s *Store) putProject(tx *sql.Tx, p Project, now time.Time) error {
	var waiting bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM waiting_rooms WHERE room=?)", p.Room).Scan(&waiting); err != nil {
		return err
	}
	if waiting {
		return ErrChanged
	}
	return s.saveProject(tx, p, now)
}

func (s *Store) saveProject(tx *sql.Tx, p Project, now time.Time) error {
	p.Rules = plain(p.Rules)
	if !p.Valid() || HasSecret(encode(p), s.secrets()) {
		return ErrInvalid
	}
	r, err := s.getRoom(tx, p.Room)
	if err != nil {
		return err
	}
	old, err := s.getProject(tx, p.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if old.ID != "" && old.Room != p.Room {
		return ErrDenied
	}
	if old.ID != "" && (old.Images && !p.Images || old.Daily && !p.Daily) {
		if err = s.restrict(tx, p); err != nil {
			return err
		}
	}
	next := now.Add(time.Duration(p.Schedule) * time.Minute).Unix()
	// Keep the current collection boundary stable across edits.
	if _, err = tx.Exec(`INSERT INTO projects(id,room,name,config,next,paused) VALUES(?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET name=excluded.name,config=excluded.config,paused=excluded.paused`,
		p.ID, p.Room, strings.ToLower(p.Name), s.Vault.Seal("project:"+p.ID, encode(p)), next, p.Paused); err != nil {
		return ErrInvalid
	}
	if r.Default == "" {
		r.Default = p.ID
		_, err = tx.Exec("UPDATE rooms SET config=? WHERE id=?", s.Vault.Seal("room:"+r.ID, encode(r)), r.ID)
	}
	return err
}

// Initialize writes the first linked room, its requested start mode and the
// encrypted host settings together. A replay cannot replace them.
func (s *Store) Initialize(r Room, p *Project, config any, now time.Time) error {
	return s.initialize(r, p, config, now, "")
}

func (s *Store) initialize(r Room, p *Project, config any, now time.Time, bridgeToken string) error {
	if r.Default != "" || len(r.Links) != 1 || p != nil && p.Room != r.ID {
		return ErrInvalid
	}
	return s.tx(func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM rooms)").Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrChanged
		}
		if err := s.saveRoom(tx, r); err != nil {
			return err
		}
		if bridgeToken != "" {
			if err := s.saveBridgeKey(tx, r.ID, r.Links[0], bridgeToken, false); err != nil {
				return err
			}
		}
		if p == nil {
			return s.beginWaiting(tx, r.ID, config, now)
		}
		if err := s.saveProject(tx, *p, now); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT OR REPLACE INTO private VALUES(?,?)", "config", s.Vault.Seal("config", encode(config)))
		return err
	})
}
func (s *Store) Live(id string) (commit, url string, err error) {
	err = s.db.QueryRow("SELECT live,url FROM projects WHERE id=?", id).Scan(&commit, &url)
	return
}
func (s *Store) Recovery(now time.Time) error {
	// Count the full outstanding vote reservation after an unclean shutdown.
	return s.tx(func(tx *sql.Tx) error {
		for _, q := range []string{"DELETE FROM polls", "UPDATE messages SET job=0 WHERE job<>0", "UPDATE jobs SET state='queued',invalid=0,stage='' WHERE state='running'"} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		_, err := tx.Exec("DELETE FROM seen WHERE expires<?", now.Unix())
		return err
	})
}
func (s *Store) Bucket(seed, pid string, cycle int64) string {
	return s.Vault.Hash("window", seed, pid, fmt.Sprint(cycle))
}
