package core

import (
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

//go:embed testdata/alpha1.sql
var alpha1 string

// layout lists every stored table and index definition.
func layout(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.Query("SELECT type||' '||name||' '||coalesce(sql,'') FROM sqlite_master ORDER BY type,name")
	check(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line string
		check(t, rows.Scan(&line))
		out = append(out, line)
	}
	check(t, rows.Err())
	return out
}
func value[T any](t *testing.T, s *Store, query string) (v T) {
	t.Helper()
	check(t, s.db.QueryRow(query).Scan(&v))
	return v
}

func TestEarlierDataMatchesANewInstall(t *testing.T) {
	if sum := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline))); sum != "5acc7d6f862cb82c48b61039b07f858a58246832066676b3977ca05391b0196f" {
		t.Fatal("the baseline is frozen, append to upgrades instead")
	}
	fresh := setup(t)
	want := layout(t, fresh.Store)
	// Git on Windows can check the file out with other line endings.
	for name, old := range map[string]string{"alpha.1": strings.ReplaceAll(alpha1, "\r\n", "\n"), "before versions": baseline + "PRAGMA user_version=3;"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			_, err := OpenVault(dir)
			check(t, err)
			db, err := sql.Open("sqlite", filepath.Join(dir, "state.db"))
			check(t, err)
			_, err = db.Exec(old + "INSERT INTO rooms VALUES('r','x'); INSERT INTO projects(id,room,name,config,next,paused) VALUES('p','r','Reef','y',7,1); INSERT INTO jobs(project,cutoff) VALUES('p',5);")
			check(t, err)
			check(t, db.Close())
			s, err := OpenStore(dir)
			check(t, err)
			defer s.Close()
			if got := layout(t, s); !slices.Equal(got, want) {
				t.Fatalf("upgraded data differs from a new install:\n%s\n\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if value[int](t, s, "SELECT count(*) FROM jobs JOIN projects ON project=projects.id WHERE next=7 AND cutoff=5") != 1 {
				t.Fatal("lost earlier rows")
			}
		})
	}
}

func TestUpgradesApplyOnceAndTogether(t *testing.T) {
	f := setup(t)
	f.add(0, "moon")
	f.advance()
	job := f.claim()
	runs := 0
	steps := []upgrade{
		func(_ *Store, tx *sql.Tx) error {
			runs++
			_, err := tx.Exec("ALTER TABLE jobs ADD COLUMN extra INTEGER NOT NULL DEFAULT 4")
			return err
		},
		// Replace a table that others refer to, with a rewritten encrypted value.
		func(s *Store, tx *sql.Tx) error {
			var room Room
			var data []byte
			if err := tx.QueryRow("SELECT config FROM rooms").Scan(&data); err != nil {
				return err
			}
			if err := s.decodeRoom(f.room.ID, data, &room); err != nil {
				return err
			}
			room.Name = "Renamed"
			_, err := tx.Exec("CREATE TABLE rooms2(id TEXT PRIMARY KEY, config BLOB NOT NULL, extra TEXT); INSERT INTO rooms2 SELECT id,config,'' FROM rooms; DROP TABLE rooms; ALTER TABLE rooms2 RENAME TO rooms;")
			if err != nil {
				return err
			}
			_, err = tx.Exec("UPDATE rooms SET config=?", s.Vault.Seal("room:"+room.ID, encode(room)))
			return err
		},
	}
	before := layout(t, f.Store)
	for name, bad := range map[string]upgrade{
		"error": func(*Store, *sql.Tx) error { return ErrInvalid },
		"lost rows": func(_ *Store, tx *sql.Tx) error {
			_, err := tx.Exec("DELETE FROM rooms")
			return err
		},
	} {
		if f.upgrade(append(slices.Clone(steps), bad)) == nil {
			t.Fatal("bad upgrade accepted", name)
		}
		room, err := f.Room(f.room.ID)
		check(t, err)
		if !slices.Equal(layout(t, f.Store), before) || room.Name != f.room.Name || value[int](t, f.Store, "SELECT version FROM schema_version") != baselineVersion {
			t.Fatal("failed upgrade left changes", name)
		}
	}
	runs = 0
	check(t, f.upgrade(steps[:1]))
	// An older build resets SQLite's own marker whenever it starts.
	_, err := f.db.Exec("PRAGMA user_version=1")
	check(t, err)
	check(t, f.upgrade(steps))
	check(t, f.upgrade(steps))
	room, err := f.Room(f.room.ID)
	check(t, err)
	if runs != 1 || room.Name != "Renamed" || value[int](t, f.Store, "SELECT extra FROM jobs") != 4 {
		t.Fatal("wrong upgraded data", runs, room.Name)
	}
	if len(f.ideas(job)) != 1 || value[int](t, f.Store, "SELECT count(*) FROM links") != 2 {
		t.Fatal("replacing a table lost the rows that refer to it")
	}
	if _, err := f.db.Exec("INSERT INTO links VALUES('x','missing')"); err == nil {
		t.Fatal("foreign keys stayed off")
	}
}

func TestNewerDataIsLeftAlone(t *testing.T) {
	f := setup(t)
	check(t, f.upgrade([]upgrade{func(_ *Store, tx *sql.Tx) error {
		_, err := tx.Exec("DROP TABLE actions")
		return err
	}}))
	check(t, f.Close())
	path := filepath.Join(f.dir, "state.db")
	before, err := os.ReadFile(path)
	check(t, err)
	if _, err = OpenStore(f.dir); !errors.Is(err, ErrNewer) {
		t.Fatal("newer data opened", err)
	}
	after, err := os.ReadFile(path)
	check(t, err)
	if string(before) != string(after) {
		t.Fatal("newer data changed")
	}
}
