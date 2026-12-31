package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/app"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

// The test binary doubles as the daemon that ensureDaemon starts.
func TestMain(m *testing.M) {
	if os.Getenv("ACOGB_TEST_DAEMON") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestStartReportsWhyTheDaemonStopped(t *testing.T) {
	t.Setenv("ACOGB_TEST_DAEMON", "1")
	root := t.TempDir()
	a, err := app.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Store.Close(); err != nil {
		t.Fatal(err)
	}
	start := func(want error) {
		t.Helper()
		begin := time.Now()
		_, err := ensureDaemon(t.Context(), root)
		if !errors.Is(err, want) || time.Since(begin) > 15*time.Second {
			t.Fatal("wrong start result", err, time.Since(begin))
		}
	}
	start(nil)
	s, err := load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.call(t.Context(), "shutdown"); err != nil {
		t.Fatal(err)
	}
	// The lock is the last thing a daemon gives up.
	lock := flock.New(filepath.Join(root, "daemon.lock"))
	wait, end := context.WithTimeout(t.Context(), 15*time.Second)
	defer end()
	if ok, err := lock.TryLockContext(wait, 20*time.Millisecond); !ok {
		t.Fatal("daemon kept running", err)
	}
	if err = lock.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("PRAGMA busy_timeout=5000; UPDATE schema_version SET version=999"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	start(core.ErrNewer)
	if log, err := os.ReadFile(filepath.Join(root, "daemon.log")); err != nil || !strings.Contains(string(log), "start failed: newer-data") {
		t.Fatal("no reason in the log", err)
	}
	if err = os.Remove(filepath.Join(root, "master.key")); err != nil {
		t.Fatal(err)
	}
	start(core.ErrUnavailable)
}
