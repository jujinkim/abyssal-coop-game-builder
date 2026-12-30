package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func collecting(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	s, err := OpenStore(dir)
	check(t, err)
	f := &fixture{Store: s, t: t, dir: dir, now: time.Unix(1800000000, 0)}
	t.Cleanup(func() { f.Store.Close() })
	f.room = Room{ID: ID(), Name: "Ocean", Language: "ko", Links: []Link{{Platform: Discord, Guild: "144", Channel: "155"}, {Platform: Telegram, Channel: "-199", TelegramApproved: true}}}
	check(t, f.SaveRoom(f.room))
	check(t, f.BeginWaiting(f.room.ID, map[string]bool{"enabled": true}, f.now))
	for _, l := range f.room.Links {
		check(t, f.Consent(f.room, l, "4251122", true, f.now))
	}
	return f
}

func (f *fixture) waitingCount(n int) *WaitingStatus {
	f.t.Helper()
	status, err := f.Waiting(f.room.ID, f.now)
	check(f.t, err)
	if status == nil || status.Count != n {
		f.t.Fatalf("want %d waiting, got %+v", n, status)
	}
	return status
}

func (f *fixture) startAction(unit string, n int64) Action {
	return Action{ID: ID(), Kind: "start-game", Room: f.room.ID, Value: "Reef", Settings: &Project{Rules: "Keep it blue"}, Window: &StartWindow{Unit: unit, Amount: n}}
}

func TestWaitingRoomRangeAndImmediateQueue(t *testing.T) {
	for _, tc := range []struct {
		unit     string
		amount   int64
		expected []string
	}{
		{"all", 0, []string{"three days", "yesterday", "hour", "minute", "now"}},
		{"hours", 1, []string{"hour", "minute", "now"}},
		{"days", 1, []string{"yesterday", "hour", "minute", "now"}},
		{"days", 2, []string{"yesterday", "hour", "minute", "now"}},
		{"hours", 9999999999, []string{"three days", "yesterday", "hour", "minute", "now"}},
		{"new", 0, nil},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.unit, tc.amount), func(t *testing.T) {
			f := collecting(t)
			f.waitingCount(0)
			end := f.now.Add(72 * time.Hour)
			f.add(0, "three days")
			f.now = end.Add(-24 * time.Hour)
			f.add(1, "yesterday")
			f.now = end.Add(-time.Hour)
			f.add(0, "hour")
			f.now = end.Add(-time.Minute)
			f.add(1, "minute")
			f.now = end
			f.add(0, "now")
			st := f.waitingCount(5)
			if st.Hours[1] != 3 || st.Hours[24] != 1 || st.Hours[72] != 1 {
				t.Fatalf("incorrect preview: %v", st.Hours)
			}
			cycles, err := f.Advance(f.now)
			check(t, err)
			if len(cycles) != 0 {
				t.Fatal("an empty room has no cycles")
			}
			job, err := f.Claim(f.now)
			check(t, err)
			if job.ID != 0 {
				t.Fatal("job before selection")
			}
			if err = f.SaveProject(NewProject(f.room.ID, "Attempt"), f.now); !errors.Is(err, ErrChanged) {
				t.Fatal("unscoped create")
			}
			action := f.startAction(tc.unit, tc.amount)
			if err = f.Apply(Participant, action, f.now); err != ErrDenied {
				t.Fatal("unsupported role")
			}
			check(t, f.Apply(Owner, action, f.now))
			check(t, f.Apply(Owner, action, f.now))
			if err = f.Apply(Admin, f.startAction("all", 0), f.now); err != ErrChanged {
				t.Fatal("duplicate first project")
			}
			projects, err := f.Projects(f.room.ID)
			check(t, err)
			room, err := f.Room(f.room.ID)
			check(t, err)
			if len(projects) != 1 || projects[0].ID != room.Default || projects[0].Rules != "Keep it blue" || projects[0].Hosting != Workers {
				t.Fatal("missing default")
			}
			for _, table := range []string{"waiting_rooms", "waiting_messages"} {
				var count int
				check(t, f.db.QueryRow("SELECT count(*) FROM "+table).Scan(&count))
				if count != 0 {
					t.Fatal("lingering pre-game data")
				}
			}
			if tc.unit == "new" {
				job, err = f.Claim(f.now)
				check(t, err)
				if job.ID != 0 {
					t.Fatal("unexpected immediate job")
				}
			} else {
				job = f.claim()
				var got []string
				for _, idea := range f.ideas(job) {
					got = append(got, idea.Text)
				}
				if !slices.Equal(got, tc.expected) {
					t.Fatalf("first job: got %q, want %q", got, tc.expected)
				}
				check(t, f.Finish(job, Result{}, "", "", nil, f.now))
			}
			f.add(0, "after launch")
			if cycle := f.advance(); cycle.Count != 1 {
				t.Fatal("first normal cycle duplicated earlier messages")
			}
			if ideas := f.ideas(f.claim()); len(ideas) != 1 || ideas[0].Text != "after launch" {
				t.Fatal("normal collection failed")
			}
		})
	}
}

func TestWaitingRoomNoMatchPreservesMessages(t *testing.T) {
	f := collecting(t)
	f.add(0, "older")
	f.now = f.now.Add(time.Hour + time.Nanosecond)
	if f.waitingCount(1).Hours[2] != 1 {
		t.Fatal("message outside exact hour")
	}
	if err := f.Apply(Admin, f.startAction("hours", 1), f.now); err != ErrEmpty {
		t.Fatal(err)
	}
	for _, w := range []StartWindow{{Unit: "hours"}, {Unit: "days", Amount: -2}, {Unit: "years", Amount: 1}, {Unit: "all", Amount: 1}} {
		if err := f.Apply(Admin, f.startAction(w.Unit, w.Amount), f.now); err != ErrInvalid {
			t.Fatal(err)
		}
	}
	rooms, err := f.Snapshot(true)
	check(t, err)
	if len(rooms) != 1 || rooms[0].Default != "" || len(rooms[0].Projects) != 0 || rooms[0].Waiting == nil || rooms[0].Waiting.Count != 1 || bytes.Contains(encode(rooms), []byte("older")) {
		t.Fatal("bad pending snapshot")
	}
	check(t, f.Apply(Admin, f.startAction("all", 0), f.now))
	if f.ideas(f.claim())[0].Text != "older" {
		t.Fatal("rollback lost chat")
	}
}

func TestWaitingRoomConsentPrivacyAndRestart(t *testing.T) {
	f := collecting(t)
	f.Protect([]string{"synthetic-api-token"})
	in := f.in(0, "message")
	in.Author = "1234"
	for _, msg := range []Incoming{in, f.in(0, "!help"), f.in(1, "/join")} {
		if ok, err := f.Collect(t.Context(), msg, f.now); err != nil || ok {
			t.Fatal("unexpected command or nonmember input")
		}
	}
	in = f.in(0, "early")
	in.At = in.At.Add(-time.Second)
	if ok, err := f.Collect(t.Context(), in, f.now); err != nil || ok {
		t.Fatal("pre-join chat")
	}
	if _, err := f.Collect(t.Context(), f.in(0, "[unknown] another game"), f.now); err != ErrUnknown {
		t.Fatal("wrong tag")
	}
	for i := range 14 {
		f.add(0, fmt.Sprintf("idea-%d", i))
	}
	f.waitingCount(10)
	in = f.in(1, "Sample waiting text PrivateAuthor synthetic-api-token "+strings.Repeat("별", 560))
	in.Image = func(context.Context) ([]byte, error) { t.Fatal("image accessed before project"); return nil, nil }
	if ok, err := f.Collect(t.Context(), in, f.now); err != nil || !ok {
		t.Fatal("missing input")
	}
	if ok, err := f.Collect(t.Context(), in, f.now); err != nil || ok {
		t.Fatal("duplicate accepted")
	}
	f.now = f.now.Add(20 * time.Minute)
	f.add(0, "next window")
	f.waitingCount(12)
	for _, file := range []string{"state.db", "state.db-wal"} {
		b, err := os.ReadFile(filepath.Join(f.dir, file))
		check(t, err)
		if bytes.Contains(b, []byte("Sample waiting text")) {
			t.Fatal("unencrypted chat")
		}
	}
	check(t, f.Store.Close())
	var err error
	f.Store, err = OpenStore(f.dir)
	check(t, err)
	f.add(0, "after restart")
	f.waitingCount(13)
	check(t, f.Consent(f.room, f.room.Links[0], "4251122", false, f.now))
	f.waitingCount(1)
	check(t, f.Apply(Admin, f.startAction("all", 0), f.now))
	j := f.claim()
	ideas := f.ideas(j)
	if len(ideas) != 1 || strings.Contains(ideas[0].Text, "PrivateAuthor") || strings.Contains(ideas[0].Text, "synthetic-api-token") || utf8.RuneCountInString(ideas[0].Text) != 500 {
		t.Fatal("text restrictions")
	}
	check(t, f.Consent(f.room, f.room.Links[1], "4251122", false, f.now))
	if f.Active(j.ID) {
		t.Fatal("withdrawal after transfer did not invalidate job")
	}
	check(t, f.Finish(j, Result{}, "", "", ErrChanged, f.now))
	job, err := f.Claim(f.now)
	check(t, err)
	if job.ID != 0 {
		t.Fatal("withdrawn input requeued")
	}
}

func TestWaitingRoomUnlink(t *testing.T) {
	f := collecting(t)
	f.add(0, "keep")
	f.add(1, "forget")
	r := f.room
	r.Links = r.Links[:1]
	check(t, f.SaveRoom(r))
	f.waitingCount(1)
	check(t, f.Apply(Admin, f.startAction("all", 0), f.now))
	if f.ideas(f.claim())[0].Text != "keep" {
		t.Fatal("unlinked channel input kept")
	}
}
