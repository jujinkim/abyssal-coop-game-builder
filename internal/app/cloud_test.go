package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func TestEndedJobsAreSentOnlyWhenTheyChange(t *testing.T) {
	a, pair := pairedSetup(t, core.Discord)
	must(t, a.beginHandoff(SetupRequest{Code: pair.Code, Start: "game", RoomName: "Ocean", GameName: "Reef"}))
	room, _, err := a.Store.Lookup(*pair.Link)
	must(t, err)
	now := time.Now()
	must(t, a.Store.Consent(room, *pair.Link, "88877", true, now))
	claim := func() core.Job {
		t.Helper()
		now = now.Add(3 * time.Hour)
		ok, err := a.Store.Collect(t.Context(), core.Incoming{Link: *pair.Link, ID: core.ID(), Author: "88877", Text: "Blue reef", At: now}, now)
		must(t, err)
		now = now.Add(3 * time.Hour)
		_, err = a.Store.Advance(now)
		must(t, err)
		j, err := a.Store.Claim(now)
		must(t, err)
		if !ok || j.ID == 0 {
			t.Fatal("no job to report")
		}
		return j
	}
	finish := func(j core.Job, summary string) {
		t.Helper()
		must(t, a.Store.Finish(j, core.Result{Summary: summary, Approved: true}, "", "", nil, now))
	}

	type message struct {
		Partial  bool
		History  string
		Ack      []string
		Snapshot struct{ Rooms []core.RoomStatus }
	}
	var sent []message
	stored, legacy := "", false
	mockSync(t, a, func(data string) string {
		var m message
		must(t, json.Unmarshal([]byte(data), &m))
		sent = append(sent, m)
		if legacy {
			return `{"actions":[]}`
		}
		if !m.Partial {
			stored = m.History
		} else if m.History != stored {
			return `{"actions":[],"history":""}`
		}
		return stringJSON(map[string]any{"actions": []any{}, "history": stored})
	})
	// Each message is written as "all" or "part" followed by its job summaries.
	expect := func(why string, want ...string) {
		t.Helper()
		sent = nil
		_, err := a.syncCloud(t.Context(), a.Config(), []string{"receipt"})
		must(t, err)
		var got []string
		for _, m := range sent {
			text := "all"
			if m.Partial {
				text = "part"
			}
			for _, j := range m.Snapshot.Rooms[0].Projects[0].Jobs {
				text += " " + j.State + j.Result.Summary
			}
			if len(m.Ack) != 1 {
				t.Fatal(why, "lost a receipt")
			}
			got = append(got, text)
		}
		if strings.Join(got, ", ") != strings.Join(want, ", ") {
			t.Fatalf("%s: sent %q, want %q", why, got, want)
		}
	}

	finish(claim(), "One")
	expect("first contact", "all successOne")
	expect("nothing changed", "part")
	second := claim()
	expect("a job runs", "part running")
	finish(second, "Two")
	expect("a job ended", "all successTwo successOne")
	expect("after it", "part")
	stored = "replaced"
	expect("dashboard lost its jobs", "part", "all successTwo successOne")
	expect("dashboard recovered", "part")
	legacy = true
	expect("dashboard rolled back", "part", "all successTwo successOne")
	expect("older dashboard", "all successTwo successOne")
	legacy = false
	expect("dashboard updated", "all successTwo successOne")
	expect("updated dashboard", "part")
}
