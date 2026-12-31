package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	*Store
	t       *testing.T
	dir     string
	room    Room
	project Project
	now     time.Time
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func setup(t *testing.T) *fixture {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	check(t, err)
	f := &fixture{Store: s, t: t, dir: dir, now: time.Unix(1800000000, 0)}
	t.Cleanup(func() { f.Store.Close() })
	r := Room{ID: ID(), Name: "심연", Language: "ko", Links: []Link{{Platform: Discord, Channel: "31415926535", Guild: "123"}, {Platform: Telegram, Channel: "-4321", TelegramApproved: true}}}
	check(t, s.SaveRoom(r))
	p := NewProject(r.ID, "좀비식당")
	check(t, s.SaveProject(p, f.now))
	f.room, err = s.Room(r.ID)
	check(t, err)
	f.project = p
	if f.room.Default != p.ID {
		t.Fatal("missing default")
	}
	for _, l := range r.Links {
		check(t, s.Consent(r, l, "4251122", true, f.now.Add(-time.Minute)))
	}
	return f
}
func (f *fixture) in(i int, body string) Incoming {
	return Incoming{Link: f.room.Links[i], Author: "4251122", ID: ID(), Text: body, Names: []string{"PrivateAuthor"}, At: f.now}
}
func (f *fixture) add(i int, body string) {
	f.t.Helper()
	ok, e := f.Collect(context.Background(), f.in(i, body), f.now)
	check(f.t, e)
	if !ok {
		f.t.Fatal("unexpected drop")
	}
}
func (f *fixture) advance() Cycle {
	f.now = f.now.Add(20 * time.Minute)
	cs, e := f.Advance(f.now)
	check(f.t, e)
	if len(cs) != 1 {
		f.t.Fatal("missing cycle", cs)
	}
	return cs[0]
}
func (f *fixture) claim() Job {
	j, e := f.Claim(f.now)
	check(f.t, e)
	if j.ID == 0 {
		f.t.Fatal("no job")
	}
	return j
}
func (f *fixture) ideas(j Job) []Idea {
	var got []Idea
	check(f.t, f.Ideas(context.Background(), j, 40, func(batch []Idea) error { got = append(got, batch...); return nil }))
	return got
}
func TestCrossPlatformCollectionAndPrivacy(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	p := f.project
	p.Limit = 2
	p.Images = true
	check(t, f.SaveProject(p, f.now))
	f.add(0, "outdated")
	f.add(0, "앞 [좀비식당] 뒤")
	in := f.in(1, "PrivateAuthor @hidden <@!123> https://discord.com/... mail@private.net password:SUPERSECRET 010-2345-6789")
	in.At = in.At.Add(-time.Second)
	in.Image = func(context.Context) ([]byte, error) {
		var buf bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 3, 2))
		img.Set(0, 0, color.White)
		png.Encode(&buf, img)
		buf.WriteString("GPS:private")
		return buf.Bytes(), nil
	}
	ok, e := f.Collect(ctx, in, f.now)
	check(t, e)
	if !ok {
		t.Fatal()
	}
	ok, e = f.Collect(ctx, in, f.now)
	check(t, e)
	if ok {
		t.Fatal("duplicate accepted")
	}
	f.add(0, "주방에 보스 추가")
	for _, text := range []string{"/vote 3", "!pause", "[없는게임] hi", "[좀비식당] [missing]"} {
		ok, e = f.Collect(ctx, f.in(0, text), f.now)
		if ok || strings.HasPrefix(text, "[") && !errors.Is(e, ErrUnknown) {
			t.Fatal(text, e)
		}
	}
	if c := f.advance(); c.Count != 3 || c.Images != 1 {
		t.Fatal(c)
	}
	j := f.claim()
	got := f.ideas(j)
	if len(got) != 3 || got[0].Visual == "" || got[1].Text != "앞  뒤" || got[2].Text != "주방에 보스 추가" {
		t.Fatal(got)
	}
	snap, e := f.Snapshot(true)
	check(t, e)
	for _, where := range [][]byte{encode(got), encode(snap)} {
		for _, bad := range []string{"hidden", "PrivateAuthor", "GPS", "private.net", "SUPERSECRET", "discord.com", "010-", "4251122", in.Link.Channel, f.room.Links[0].Channel} {
			if bytes.Contains(where, []byte(bad)) {
				t.Fatalf("leaked %q", bad)
			}
		}
	}
	for _, name := range []string{"state.db", "state.db-wal"} {
		data, e := os.ReadFile(filepath.Join(f.dir, name))
		check(t, e)
		for _, bad := range []string{"주방에 보스", "PrivateAuthor", "SUPERSECRET", "4251122", "31415926535"} {
			if bytes.Contains(data, []byte(bad)) {
				t.Fatalf("%s leaked %s", name, bad)
			}
		}
	}
	check(t, f.Finish(j, Result{}, "v1", "", nil, f.now))
	var n int
	check(t, f.db.QueryRow("SELECT count(*) FROM messages").Scan(&n))
	if n != 0 {
		t.Fatal("retained")
	}
}
func TestOptInTagAndWithdrawal(t *testing.T) {
	f := setup(t)
	r := f.room
	p := f.project
	p.Daily = false
	p.Length = 3
	check(t, f.SaveProject(p, f.now))
	for _, body := range []string{"daily", "[좀비식당] 가나 다"} {
		in := f.in(0, body)
		in.Image = func(context.Context) ([]byte, error) { t.Fatal("fetched disabled image"); return nil, nil }
		ok, e := f.Collect(t.Context(), in, f.now)
		check(t, e)
		if ok != (body != "daily") {
			t.Fatal(body)
		}
	}
	f.add(1, "[좀비식당] 두번째")
	f.advance()
	j := f.claim()
	if len(f.ideas(j)) != 2 {
		t.Fatal()
	}
	check(t, f.Consent(r, r.Links[0], "4251122", false, f.now))
	if f.Active(j.ID) {
		t.Fatal("withdrawn batch still active")
	}
	check(t, f.Finish(j, Result{}, "", "", ErrChanged, f.now))
	j = f.claim()
	if got := f.ideas(j); len(got) != 1 || got[0].Text != "두번째" {
		t.Fatal(got)
	}
	r.Links[1].TelegramApproved = false
	check(t, f.SaveRoom(r))
	if f.Active(j.ID) || f.Joined(r, r.Links[1], "4251122") {
		t.Fatal("revocation failed")
	}
	if ok, e := f.Collect(t.Context(), f.in(1, "[좀비식당] test"), f.now); ok || e != ErrDenied {
		t.Fatal(e)
	}
	if ok, e := f.Collect(t.Context(), f.in(0, "[좀비식당] test"), f.now); ok || e != nil {
		t.Fatal(e)
	}
}
func TestDisabledCollectionForgetsGatheredMaterial(t *testing.T) {
	picture := func(context.Context) ([]byte, error) {
		var buf bytes.Buffer
		err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 3, 2)))
		return buf.Bytes(), err
	}
	const pictures = 70 // more than one page of the cleanup
	for _, running := range []bool{false, true} {
		for name, disable := range map[string]func(*Project){
			"daily chat": func(p *Project) { p.Daily = false },
			"images":     func(p *Project) { p.Images = false },
		} {
			t.Run(fmt.Sprintf("%s, job running %v", name, running), func(t *testing.T) {
				f := setup(t)
				p := f.project
				p.Images, p.Limit = true, 200
				check(t, f.SaveProject(p, f.now))
				f.add(0, "lunch")
				f.add(0, "[좀비식당] boss")
				want := []string{"boss"}
				if name == "images" {
					want = []string{"lunch", "boss"}
					for i := range pictures {
						in := f.in(0, "")
						if i%2 == 1 {
							in.Text = fmt.Sprintf("sketch %d", i)
							want = append(want, in.Text)
						}
						in.Image = picture
						ok, err := f.Collect(t.Context(), in, f.now)
						check(t, err)
						if !ok {
							t.Fatal("picture dropped")
						}
					}
					if c := f.advance(); c.Images != pictures {
						t.Fatal("missing pictures", c)
					}
				} else {
					f.advance()
				}
				var j Job
				if running {
					j = f.claim()
				}
				disable(&p)
				check(t, f.Apply(Owner, Action{Room: f.room.ID, Project: p.ID, Kind: "settings", Settings: &p}, f.now))
				if running {
					if f.Active(j.ID) {
						t.Fatal("job continues with material that is no longer allowed")
					}
					check(t, f.Finish(j, Result{}, "", "", ErrChanged, f.now))
				}
				var got []string
				for _, idea := range f.ideas(f.claim()) {
					if idea.Visual != "" {
						t.Fatal("picture details kept")
					}
					got = append(got, idea.Text)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		}
	}
}
func TestQueueCoalescesAfterRestart(t *testing.T) {
	f := setup(t)
	f.add(1, "one")
	f.advance()
	first := f.claim()
	for i := 0; i < 4; i++ {
		f.add(i%2, fmt.Sprint(i))
		if c := f.advance(); c.Count != 1 {
			t.Fatal(c)
		}
		if j, e := f.Claim(f.now); j.ID != 0 || e != nil {
			t.Fatal("parallel build", j, e)
		}
	}
	check(t, f.Finish(first, Result{}, "v1", "url", nil, f.now))
	j := f.claim()
	if got := f.ideas(j); len(got) != 4 {
		t.Fatal(got)
	}
	check(t, f.Close())
	var e error
	f.Store, e = OpenStore(f.dir)
	check(t, e)
	check(t, f.Recovery(f.now))
	recovered := f.claim()
	if j.ID != recovered.ID || len(f.ideas(recovered)) != 4 {
		t.Fatal("lost work")
	}
	check(t, f.Finish(recovered, Result{}, "bad", "bad", ErrBuild, f.now))
	live, u, e := f.Live(j.Project)
	check(t, e)
	if live != "v1" || u != "url" {
		t.Fatal(live, u)
	}
	if j, e := f.Claim(f.now); e != nil || j.ID != 0 {
		t.Fatal("duplicate", j, e)
	}
	if c := f.advance(); c.Count != 0 {
		t.Fatal(c)
	}
}
func TestVoteBudgetAndTies(t *testing.T) {
	f := setup(t)
	f.add(0, "poll")
	f.advance()
	j := f.claim()
	q := Question{Prompt: "Boss?", Options: []string{"A", "B", "C"}, Recommend: 2}
	p, e := f.StartPoll(j, f.room.ID, q, f.now)
	check(t, e)
	if p.Until != f.now.Add(180*time.Second).UnixMilli() {
		t.Fatal("deadline")
	}
	vote := func(platform string, c int) { check(t, f.Vote(f.room.ID, p.ID, platform, "4251122", c, f.now)) }
	vote(Discord, 1)
	vote(Discord, 0)
	vote(Telegram, 2)
	if f.Vote("other", p.ID, Telegram, "44", 1, f.now) != ErrExpired {
		t.Fatal("wrong room")
	}
	if f.Vote(f.room.ID, p.ID, Telegram, "44", 1, f.now.Add(VoteLimit)) != ErrExpired {
		t.Fatal("late vote")
	}
	if got := f.ClosePoll(p, false, f.now.Add(10*time.Second)); got != 2 {
		t.Fatal("tie", got)
	}
	p, e = f.StartPoll(j, f.room.ID, q, f.now.Add(10*time.Second))
	check(t, e)
	if p.Until != f.now.Add(VoteLimit).UnixMilli() {
		t.Fatal("renewed")
	}
	if f.ClosePoll(p, false, f.now.Add(VoteLimit)) != 2 {
		t.Fatal("silence")
	}
	if _, e = f.StartPoll(j, f.room.ID, q, f.now.Add(VoteLimit)); e != ErrExpired {
		t.Fatal(e)
	}
	if Winner([]int{2, 2, 1}, 2) != 0 {
		t.Fatal("option order")
	}
}

func TestLastVotePerAccountCounts(t *testing.T) {
	f := setup(t)
	f.add(0, "poll")
	f.advance()
	p, err := f.StartPoll(f.claim(), f.room.ID, Question{Prompt: "Boss?", Options: []string{"A", "B", "C"}}, f.now)
	check(t, err)
	// The same number belongs to different people on the two platforms.
	for _, v := range []struct {
		platform string
		choice   int
	}{{Discord, 2}, {Discord, 0}, {Telegram, 1}} {
		check(t, f.Vote(f.room.ID, p.ID, v.platform, "4251122", v.choice, f.now))
	}
	open, err := f.Poll(f.project.ID)
	check(t, err)
	if !slices.Equal(open.Counts, []int{1, 1, 0}) {
		t.Fatal("wrong count", open.Counts)
	}
}

func TestLinksShareDiscordLimitsButIsolateTelegramConsent(t *testing.T) {
	f := setup(t)
	r := f.room
	r.Links = append(r.Links, Link{Platform: Discord, Channel: "51", Guild: "123"}, Link{Platform: Telegram, Channel: "-898", TelegramApproved: true})
	check(t, f.SaveRoom(r))
	f.room = r
	if !f.Joined(r, r.Links[2], "4251122") || f.Joined(r, r.Links[3], "4251122") {
		t.Fatal("wrong consent scopes")
	}
	p := f.project
	p.Limit = 2
	p.Images = true
	check(t, f.SaveProject(p, f.now))
	f.add(0, "too old")
	downloaded := make(chan struct{})
	resume := make(chan struct{})
	first := f.in(0, "first")
	first.Image = func(context.Context) ([]byte, error) { close(downloaded); <-resume; return nil, ErrInvalid }
	done := make(chan error, 1)
	go func() { _, e := f.Collect(t.Context(), first, f.now); done <- e }()
	<-downloaded
	f.add(2, "second")
	close(resume)
	check(t, <-done)
	if c := f.advance(); c.Count != 2 {
		t.Fatal(c)
	}
	got := f.ideas(f.claim())
	if got[0].Text != "first" || got[1].Text != "second" {
		t.Fatal("media changed receipt order", got)
	}
}

func TestConfiguredSecretsStayOutOfIntakeCommandsAndPolls(t *testing.T) {
	f := setup(t)
	secret := "syntheticValue"
	f.Protect([]string{secret})
	f.add(0, "make a moon "+secret)
	f.advance()
	j := f.claim()
	got := f.ideas(j)
	if len(got) != 1 || !strings.HasPrefix(got[0].Text, "make a moon ") || strings.Contains(got[0].Text, secret) {
		t.Fatal("configured secret in idea")
	}
	for _, a := range []Action{
		{Kind: "room-rules", Room: f.room.ID, Value: secret},
		{Kind: "create", Room: f.room.ID, Value: "Sky", Settings: &Project{Rules: secret}},
		{Kind: "rules", Room: f.room.ID, Project: f.project.ID, Value: secret},
	} {
		if f.Apply(Owner, a, f.now) != ErrInvalid {
			t.Fatal("sensitive command accepted")
		}
	}
	p := f.project
	p.Agent.Model = secret
	if f.SaveProject(p, f.now) != ErrInvalid {
		t.Fatal("sensitive setting accepted")
	}
	if _, err := f.StartPoll(j, f.room.ID, Question{Prompt: "Which?", Options: []string{"green", secret}}, f.now); err != ErrInvalid {
		t.Fatal("sensitive poll accepted")
	}
}

func TestReleaseReasonsSurviveMessageLimits(t *testing.T) {
	result := Result{}
	for range 16 {
		result.Decisions = append(result.Decisions, Decision{Kind: "discarded", Change: strings.Repeat("🌊", 160), Reason: strings.Repeat("이", 180)})
	}
	pages := notices("Farm https://example.invalid", "Farm", result)
	if len(pages) < 2 || !strings.Contains(pages[0].Text, "https://example.invalid") {
		t.Fatal("missing link or pagination")
	}
	total := 0
	for _, page := range pages {
		total += strings.Count(page.Text, "× ")
	}
	if total != 16 {
		t.Fatal("missing reasons")
	}
}
