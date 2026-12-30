package core

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

const bridgePrefix = "acogb_bridge_"
const BridgeTimeout = 90 * time.Second

func newBridgeToken() string {
	var buf [32]byte
	rand.Read(buf[:])
	return bridgePrefix + hex.EncodeToString(buf[:])
}

// Create the first room, host settings and scoped key in one transaction.
func (s *Store) InitializeBridge(r Room, p *Project, config any, now time.Time) (string, error) {
	if len(r.Links) != 1 || r.Links[0].Platform != Bridge {
		return "", ErrInvalid
	}
	token := newBridgeToken()
	if err := s.initialize(r, p, config, now, token); err != nil {
		return "", err
	}
	return token, nil
}

// The client gets a random bearer token once. The database stores only its
// keyed digest. Rotating a token leaves the same chat and its consents intact.
func (s *Store) IssueBridgeKey(room, channel string, rotate bool) (string, error) {
	if !ValidID.MatchString(room) || !ValidID.MatchString(channel) {
		return "", ErrInvalid
	}
	guard := &s.guards(room).bridge
	guard.Lock()
	defer guard.Unlock()
	r, l, err := s.Lookup(Link{Platform: Bridge, Channel: channel})
	if err != nil || r.ID != room {
		return "", ErrDenied
	}
	token := newBridgeToken()
	if err = s.tx(func(tx *sql.Tx) error { return s.saveBridgeKey(tx, room, l, token, rotate) }); err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) saveBridgeKey(tx *sql.Tx, room string, l Link, token string, rotate bool) error {
	route, digest := s.Vault.Hash("route", l.Key()), s.Vault.Hash("bridge-key", token)
	var result sql.Result
	var err error
	if rotate {
		result, err = tx.Exec("UPDATE bridge_channels SET credential=?,last_poll=0 WHERE route=? AND room=?", digest, route, room)
	} else {
		result, err = tx.Exec("INSERT OR IGNORE INTO bridge_channels(route,room,credential) VALUES(?,?,?)", route, room, digest)
	}
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrChanged
	}
	return nil
}

func (s *Store) HasBridgeKeys() bool {
	var ok bool
	return s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM bridge_channels)").Scan(&ok) == nil && ok
}

type BridgeStatus struct {
	Configured bool `json:"configured"`
	Connected  bool `json:"connected"`
}

func (s *Store) BridgeStatus(l Link, now time.Time) BridgeStatus {
	var last int64
	if l.Platform != Bridge || s.db.QueryRow("SELECT last_poll FROM bridge_channels WHERE route=?", s.Vault.Hash("route", l.Key())).Scan(&last) != nil {
		return BridgeStatus{}
	}
	return BridgeStatus{Configured: true, Connected: last > now.Add(-BridgeTimeout).Unix()}
}

// WithBridge holds the binding through intake. A removed key cannot be used
// to inject a delayed event into a new room that reused the same alias.
func (s *Store) WithBridge(token string, f func(Link, string) error) error {
	if len(token) != len(bridgePrefix)+64 || !strings.HasPrefix(token, bridgePrefix) {
		return ErrAuth
	}
	digest := s.Vault.Hash("bridge-key", token)
	var room, route string
	if err := s.db.QueryRow("SELECT room FROM bridge_channels WHERE credential=?", digest).Scan(&room); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAuth
		}
		return err
	}
	guard := &s.guards(room).bridge
	guard.RLock()
	defer guard.RUnlock()
	// Recheck the credential under this room's lock, including after a wait.
	var data []byte
	err := s.db.QueryRow("SELECT route,config FROM bridge_channels JOIN rooms ON rooms.id=bridge_channels.room WHERE room=? AND credential=?", room, digest).Scan(&route, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAuth
	}
	if err != nil {
		return err
	}
	var r Room
	if err = s.decodeRoom(room, data, &r); err != nil {
		return err
	}
	for _, l := range r.Links {
		if l.Platform == Bridge && s.Vault.Hash("route", l.Key()) == route {
			return f(l, r.Language)
		}
	}
	return ErrAuth
}

// Record actions as well as messages. Retrying an old join after a withdrawal
// must not restore consent. Failed requests may be retried with the same ID.
func (s *Store) BridgeEvent(l Link, id string, now time.Time, receive func() error) (bool, error) {
	key := s.Vault.Hash("bridge-event", l.bridgeRoom, l.Key(), id)
	res, err := s.db.Exec("INSERT OR IGNORE INTO seen VALUES(?,?)", key, now.Add(48*time.Hour).Unix())
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return true, nil
	}
	if err = receive(); err != nil {
		_, _ = s.db.Exec("DELETE FROM seen WHERE id=?", key)
	}
	return false, err
}

type BridgeDelivery struct {
	ID     string
	Notice Notice
}

// Retain only a bounded, encrypted outbox of messages meant for this chat.
// No raw chat input or access credentials belong in a notice.
func (s *Store) EnqueueBridge(l Link, n Notice, now time.Time) error {
	if l.Platform != Bridge || l.bridgeRoom == "" {
		return ErrDenied
	}
	if HasSecret([]byte(n.Text), s.secrets()) {
		return ErrDenied
	}
	expires, poll := now.Add(24*time.Hour).UnixMilli(), ""
	if n.Poll != nil {
		expires, poll = n.Poll.Until, n.Poll.ID
		if expires <= now.UnixMilli() {
			return ErrExpired
		}
	}
	route, id := s.Vault.Hash("route", l.Key()), ID()
	payload := s.Vault.Seal("bridge:"+route+":"+id, encode(n))
	return s.tx(func(tx *sql.Tx) error {
		var last int64
		if err := tx.QueryRow("SELECT last_poll FROM bridge_channels WHERE route=? AND room=?", route, l.bridgeRoom).Scan(&last); err != nil {
			return ErrUnavailable
		}
		if poll != "" && last <= now.Add(-BridgeTimeout).Unix() {
			return ErrUnavailable
		}
		if _, err := tx.Exec("INSERT INTO bridge_outbox(route,id,payload,expires,poll) VALUES(?,?,?,?,?)", route, id, payload, expires, poll); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM bridge_outbox WHERE seq IN (SELECT seq FROM bridge_outbox WHERE route=? ORDER BY seq DESC LIMIT -1 OFFSET 200)", route)
		return err
	})
}

func (s *Store) PollBridge(l Link, ack []string, now time.Time) ([]BridgeDelivery, bool, error) {
	if l.Platform != Bridge || l.bridgeRoom == "" || len(ack) > 20 {
		return nil, false, ErrInvalid
	}
	route := s.Vault.Hash("route", l.Key())
	var items []BridgeDelivery
	var connected bool
	err := s.tx(func(tx *sql.Tx) error {
		var last int64
		if err := tx.QueryRow("SELECT last_poll FROM bridge_channels WHERE route=? AND room=?", route, l.bridgeRoom).Scan(&last); err != nil {
			return ErrAuth
		}
		connected = last <= now.Add(-BridgeTimeout).Unix()
		if now.Unix()-last >= 10 {
			if _, err := tx.Exec("UPDATE bridge_channels SET last_poll=? WHERE route=?", now.Unix(), route); err != nil {
				return err
			}
		}
		for _, id := range ack {
			if !ValidID.MatchString(id) {
				return ErrInvalid
			}
			if _, err := tx.Exec("DELETE FROM bridge_outbox WHERE route=? AND id=?", route, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM bridge_outbox WHERE route=? AND (expires<=? OR
			(poll<>'' AND NOT EXISTS(SELECT 1 FROM polls WHERE id=bridge_outbox.poll)))`, route, now.UnixMilli()); err != nil {
			return err
		}
		rows, err := tx.Query("SELECT id,payload FROM bridge_outbox WHERE route=? ORDER BY seq LIMIT 20", route)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item BridgeDelivery
			var data []byte
			if err = rows.Scan(&item.ID, &data); err != nil {
				return err
			}
			if err = s.decode("bridge:"+route+":"+item.ID, data, &item.Notice); err != nil {
				return err
			}
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, connected, err
}
