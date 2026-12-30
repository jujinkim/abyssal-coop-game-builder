package core

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// Real WAL transactions with a simulated clock. Set ACOGB_SOAK_CYCLES to
// exercise longer histories without waiting 20 minutes between windows.
func TestCollectionSoak(t *testing.T) {
	cycles, err := strconv.Atoi(os.Getenv("ACOGB_SOAK_CYCLES"))
	if err != nil || cycles < 1 {
		t.Skip("set ACOGB_SOAK_CYCLES for stress checks")
	}
	f := setup(t)
	var baseline, last runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&baseline)
	before := runtime.NumGoroutine()
	for i := 0; i < cycles; i++ {
		for j := 0; j < 3; j++ {
			f.add(j%2, fmt.Sprintf("tree %d-%d", i, j))
		}
		c := f.advance()
		if c.Number != i+1 || c.Count != 3 {
			t.Fatal(c)
		}
		job := f.claim()
		if len(f.ideas(job)) != 3 {
			t.Fatal("lost material")
		}
		check(t, f.Finish(job, Result{Summary: "New leaves"}, "version", "", nil, f.now))
		if i%100 == 0 {
			snap, err := f.Snapshot(true)
			check(t, err)
			if len(snap[0].Projects[0].Jobs) > 30 {
				t.Fatal("unbounded snapshot")
			}
		}
	}
	var pending, seen int
	check(t, f.db.QueryRow("SELECT count(*) FROM messages").Scan(&pending))
	check(t, f.db.QueryRow("SELECT count(*) FROM seen").Scan(&seen))
	if pending != 0 || seen > 3*144 {
		t.Fatal("retained records", pending, seen)
	}
	runtime.GC()
	runtime.ReadMemStats(&last)
	t.Logf("%d collection windows, heap after GC %d -> %d bytes, goroutines %d -> %d, pending %d, TTL dedupe records %d", cycles, baseline.HeapAlloc, last.HeapAlloc, before, runtime.NumGoroutine(), pending, seen)
	if last.HeapAlloc > baseline.HeapAlloc+20<<20 || runtime.NumGoroutine() > before+5 {
		t.Fatal("unexpected process growth")
	}
}

func TestRealTimePollDeadline(t *testing.T) {
	if os.Getenv("ACOGB_REALTIME_POLL") != "1" {
		t.Skip("set ACOGB_REALTIME_POLL=1 for a wall-clock vote")
	}
	f := setup(t)
	f.add(0, "boss")
	f.advance()
	job := f.claim()
	q := Question{Prompt: "Which door?", Options: []string{"Amber", "Green"}, Recommend: 1}
	deliveries := 0
	post := func(ctx context.Context, room Room, n Notice) error {
		if n.Poll == nil || len(room.Links) != 2 {
			t.Fatal("missing poll audience")
		}
		deliveries++
		return nil
	}
	start := time.Now()
	answer := f.Ask(t.Context(), job, f.room, f.project.Name, q, post)
	elapsed := time.Since(start)
	if answer != q.Recommend || elapsed < VoteLimit-20*time.Millisecond || elapsed > VoteLimit+2*time.Second {
		t.Fatal("unexpected expiry", answer, elapsed)
	}
	if f.Ask(t.Context(), job, f.room, f.project.Name, q, post) != q.Recommend || deliveries != 1 {
		t.Fatal("renewed exhausted budget")
	}
	t.Logf("Unanswered vote resolved in %s, subsequent recommendation automatic", elapsed)
}
