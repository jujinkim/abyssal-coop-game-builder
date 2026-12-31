package core

import (
	"database/sql"
	"errors"
)

// An upgrade moves stored data one version on. It can use the vault to rewrite
// encrypted values.
type upgrade func(*Store, *sql.Tx) error

// Append only. New and existing data take the same steps, so both end up alike.
var upgrades []upgrade

// The baseline is the last layout from before upgrades existed. Until then
// builds only added tables, so it also completes the data of any earlier build.
// Never edit it: existing tables would not change.
const baselineVersion = 3

const baseline = `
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
`

// upgrade applies every missing step or none. Earlier builds overwrite SQLite's
// user_version on each start, even on newer data, so the version has a table.
// No copy of the old data is kept: it would hold chat after a withdrawal.
func (s *Store) upgrade(steps []upgrade) error {
	var known bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='schema_version')").Scan(&known); err != nil {
		return err
	}
	version, latest := 0, baselineVersion+len(steps)
	if known {
		if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&version); err != nil {
			return err
		}
	}
	if version > latest {
		return ErrNewer
	}
	if version == latest {
		return nil
	}
	// Changing a table can mean replacing it. Enforced foreign keys would then
	// delete the rows that refer to it. SQLite ignores this inside a transaction.
	if _, err := s.db.Exec("PRAGMA foreign_keys=0"); err != nil {
		return err
	}
	err := s.tx(func(tx *sql.Tx) error {
		if !known {
			if _, err := tx.Exec(baseline+"CREATE TABLE schema_version(version INTEGER NOT NULL); INSERT INTO schema_version VALUES(?);", baselineVersion); err != nil {
				return err
			}
			version = baselineVersion
		}
		for _, step := range steps[version-baselineVersion:] {
			if err := step(s, tx); err != nil {
				return err
			}
		}
		var broken bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&broken); err != nil {
			return err
		}
		if broken {
			return errors.New("upgrade broke references")
		}
		_, err := tx.Exec("UPDATE schema_version SET version=?", latest)
		return err
	})
	if _, e := s.db.Exec("PRAGMA foreign_keys=1"); err == nil {
		err = e
	}
	return err
}
