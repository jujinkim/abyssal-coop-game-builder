package core

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBridgeKeyPersistenceRotationAndUnlink(t *testing.T) {
	root := t.TempDir()
	s, err := OpenStore(root)
	check(t, err)
	t.Cleanup(func() { s.Close() })
	const alias = "lobby-private"
	r := Room{ID: ID(), Name: "Lounge", Language: "en", Links: []Link{{Platform: Bridge, Channel: alias}}}
	check(t, s.SaveRoom(r))
	now := time.Now().Truncate(time.Second).Add(250 * time.Millisecond)
	check(t, s.BeginWaiting(r.ID, struct{}{}, now))
	if s.HasBridgeKeys() {
		t.Fatal("unconfigured room has key")
	}
	first, err := s.IssueBridgeKey(r.ID, alias, false)
	check(t, err)
	if _, err = s.IssueBridgeKey(r.ID, alias, false); !errors.Is(err, ErrChanged) {
		t.Fatal("key overwritten")
	}
	if _, err = s.IssueBridgeKey(ID(), alias, true); !errors.Is(err, ErrDenied) {
		t.Fatal("rotated from another room")
	}
	if !s.HasBridgeKeys() || !HasSecret([]byte(first), nil) || strings.Contains(Clean(first, 500), first) {
		t.Fatal("credential handling")
	}
	var old Link
	actor := s.Vault.Hash("bridge-actor", alias, "user")
	check(t, s.WithBridge(first, func(l Link, lang string) error {
		old = l
		if lang != "en" || l.Channel != alias {
			t.Fatal("wrong channel binding")
		}
		return s.Consent(r, l, actor, true, now)
	}))
	body := Incoming{Link: old, ID: ID(), Author: actor, Text: "idea to forget", At: now.Add(-time.Millisecond)}
	ok, err := s.Collect(t.Context(), body, now)
	check(t, err)
	if ok {
		t.Fatal("same-second input before consent")
	}
	body.At = now
	ok, err = s.Collect(t.Context(), body, now)
	check(t, err)
	if !ok {
		t.Fatal("opted-in input not collected")
	}
	n := Notice{Text: "private delivery"}
	check(t, s.EnqueueBridge(old, n, now))
	if s.EnqueueBridge(old, Notice{Text: first}, now) != ErrDenied {
		t.Fatal("enqueued a key")
	}
	paths, err := filepath.Glob(filepath.Join(root, "state.db*"))
	check(t, err)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		check(t, err)
		for _, secret := range []string{first, n.Text, alias, body.Text} {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatal("plaintext key, message or delivery in storage")
			}
		}
	}

	check(t, s.Close())
	s, err = OpenStore(root)
	check(t, err)
	check(t, s.WithBridge(first, func(l Link, _ string) error {
		v, online, err := s.PollBridge(l, nil, now)
		if len(v) != 1 || v[0].Notice.Text != n.Text || !online {
			t.Fatal("notice lost on restart")
		}
		return err
	}))
	second, err := s.IssueBridgeKey(r.ID, alias, true)
	check(t, err)
	valid := func(Link, string) error { return nil }
	if first == second || s.WithBridge(first, valid) != ErrAuth || !s.Joined(r, old, actor) || s.BridgeStatus(old, now).Connected {
		t.Fatal("rotation did not preserve channel boundary")
	}
	check(t, s.WithBridge(second, valid))
	r.Links = nil
	check(t, s.SaveRoom(r))
	if s.WithBridge(second, valid) != ErrAuth || s.Joined(r, old, actor) || s.HasBridgeKeys() {
		t.Fatal("access survived unlink")
	}
	waiting, err := s.Waiting(r.ID, now)
	check(t, err)
	if waiting.Count != 0 {
		t.Fatal("pending text survived unlink")
	}
	r.ID = ID()
	r.Links = []Link{{Platform: Bridge, Channel: alias}}
	check(t, s.SaveRoom(r))
	next, err := s.IssueBridgeKey(r.ID, alias, false)
	check(t, err)
	if s.EnqueueBridge(old, n, now) == nil {
		t.Fatal("stale room sent into reassigned channel")
	}
	check(t, s.WithBridge(next, func(l Link, _ string) error {
		v, _, err := s.PollBridge(l, nil, now)
		if len(v) != 0 {
			t.Fatal("outbox survived reassignment")
		}
		return err
	}))
}

func TestBoundedBridgeOutbox(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	check(t, err)
	defer s.Close()
	r := Room{ID: ID(), Name: "Reef", Language: "ko", Links: []Link{{Platform: Bridge, Channel: "chat"}}}
	check(t, s.SaveRoom(r))
	key, err := s.IssueBridgeKey(r.ID, "chat", false)
	check(t, err)
	now := time.Now()
	check(t, s.WithBridge(key, func(l Link, _ string) error {
		for i := range 205 {
			check(t, s.EnqueueBridge(l, Notice{Text: fmt.Sprint(i)}, now))
		}
		items, connected, err := s.PollBridge(l, nil, now)
		check(t, err)
		if !connected || len(items) != 20 || items[0].Notice.Text != "5" || items[19].Notice.Text != "24" {
			t.Fatal("outbox order or limits")
		}
		if !s.BridgeStatus(l, now).Connected || s.BridgeStatus(l, now.Add(BridgeTimeout)).Connected {
			t.Fatal("heartbeat expiry")
		}
		if _, _, err = s.PollBridge(l, []string{items[0].ID, "invalid!"}, now); err != ErrInvalid {
			t.Fatal("accepted malformed batch")
		}
		items, connected, err = s.PollBridge(l, nil, now.Add(time.Second))
		check(t, err)
		if connected || items[0].Notice.Text != "5" {
			t.Fatal("non-atomic acknowledgement")
		}
		items, _, err = s.PollBridge(l, nil, now.Add(24*time.Hour))
		check(t, err)
		if len(items) != 0 {
			t.Fatal("expired notices still available")
		}
		return nil
	}))
}

func TestBridgeLinkValidation(t *testing.T) {
	r := Room{ID: ID(), Name: "Ocean", Language: "ko"}
	for _, l := range []Link{
		{Platform: Bridge, Channel: "name@site"},
		{Platform: Bridge, Channel: "alias", Guild: "2"},
		{Platform: Bridge, Channel: "alias", TelegramApproved: true},
		{Platform: Discord, Channel: "alias", Guild: "2"},
		{Platform: Telegram, Channel: "alias"},
		{Platform: "other", Channel: "2"},
	} {
		r.Links = []Link{l}
		if r.Valid() {
			t.Fatal("invalid channel accepted")
		}
	}
	if ValidActor(Bridge, "1234") || ValidActor(Discord, strings.Repeat("a", 64)) || ValidActor(Telegram, "user") {
		t.Fatal("platform identity mismatch")
	}
}
