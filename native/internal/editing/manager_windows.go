//go:build windows

// Package editing implements local case ownership and work control.
// All mutations use the same case gate as the original Windows client.
package editing

import (
	"ai-org/native/internal/policy"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"unicode/utf8"

	"ai-org/native/internal/casestore"
)

const ownerFile = "owner.json"
const controlFile = "work-control.json"

type Manager struct{ store *casestore.Store }

// New borrows the opened case. The caller closes it after all operations.
func New(s *casestore.Store) *Manager { return &Manager{store: s} }

func newID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&15 | 64
	id[8] = id[8]&63 | 128
	return hex.EncodeToString(id[:])
}

func (m *Manager) snapshot() (*caseFiles, error) {
	read := func(name string) ([]byte, error) {
		data, err := m.store.Read(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, &failure{"json", "空の記録です。"}
		}
		return data, nil
	}
	b, err := read(controlFile)
	large := errors.Is(err, casestore.ErrTooLarge)
	if err != nil && !large {
		return nil, err
	}
	o, err := read(ownerFile)
	oversized := errors.Is(err, casestore.ErrTooLarge)
	if err != nil && !oversized {
		return nil, err
	}
	return &caseFiles{control: b, owner: o, controlTooLarge: large, ownerTooLarge: oversized}, nil
}

// Acquire returns a secret only to the caller. The disk record contains its digest.
func (m *Manager) Acquire(agent string) (string, error) {
	return m.AcquireSaved(agent, nil)
}

// AcquireSaved runs save under the gate before publishing the owner.
// The callback must not re-enter this gate or replace another session's file.
func (m *Manager) AcquireSaved(agent string, save func(string) error) (string, error) {
	if !utf8.ValidString(agent) {
		return "", &failure{"unicode", "担当名の文字コードが不正です。"}
	}
	agent = strip(protectText(agent))
	if agent == "" || textLength(agent) > 100 {
		return "", valueErr("担当とセッションを100文字以内で指定してください。")
	}
	var token string
	err := m.store.WithLock(func() error {
		c, e := m.snapshot()
		if e != nil {
			return e
		}
		if _, f := c.run("acquire", map[string]string{"agent": agent}); f != nil {
			return f
		}
		var b [32]byte
		rand.Read(b[:])
		token = hex.EncodeToString(b[:])
		digest := sha256.Sum256([]byte(token))
		record := object{"agent": c.newAgent, "proof": hex.EncodeToString(digest[:]), "since": stamp(), "claim_id": newID()}
		raw, f := savedJSON(record)
		if f != nil {
			return f
		}
		raw, lone := restore(raw)
		if lone {
			return &failure{"unicode", "担当名が不正です。"}
		}
		if save != nil {
			if err := save(token); err != nil {
				return err
			}
		}
		return m.store.Create(ownerFile, raw)
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// Verify checks ownership only. Use WithWrite for an edit decision.
func (m *Manager) Verify(token string) error {
	return m.store.WithLock(func() error {
		c, err := m.snapshot()
		if err != nil {
			return err
		}
		if _, e := c.requireOwner(token); e != nil {
			return e
		}
		return nil
	})
}

// WithWrite keeps the lock from authorization through the short operation.
// The callback must not re-enter this case's gate.
func (m *Manager) WithWrite(token string, fn func() error) error {
	return m.store.WithLock(func() error {
		c, err := m.snapshot()
		if err != nil {
			return err
		}
		if _, e := c.requireOwner(token); e != nil {
			return e
		}
		view, e := c.controlView()
		if e != nil {
			return e
		}
		if view["state"] != "active" {
			return valueErr("案件は停止中です。")
		}
		if !policy.CanWrite(view["state"] == "active", view["needs_direction_confirmation"] == true) {
			return valueErr("再開時の方針を確認してください。")
		}
		return fn()
	})
}

func (m *Manager) Release(token string) error {
	return m.store.WithLock(func() error {
		c, err := m.snapshot()
		if err != nil {
			return err
		}
		if _, e := c.run("release", map[string]string{"token": token}); e != nil {
			return e
		}
		return m.store.Remove(ownerFile)
	})
}

func protectText(s string) string { return strings.ReplaceAll(s, "\x00", "\x00z") }

// View returns a detached legacy JSON snapshot. Its extra fields may
// contain the extended numeric literals accepted by the previous client.
func (m *Manager) View() ([]byte, error)         { return m.transition("view", nil) }
func (m *Manager) RequestPause() ([]byte, error) { return m.transition("request_pause", nil) }
func (m *Manager) AcknowledgePause(token, id string) ([]byte, error) {
	return m.transition("acknowledge_pause", map[string]string{"token": token, "request_id": id})
}
func (m *Manager) Resume(id, direction string) ([]byte, error) {
	if !utf8.ValidString(direction) {
		return nil, &failure{"unicode", "方針の文字コードが不正です。"}
	}
	direction = strip(protectText(direction))
	if textLength(direction) > 12000 {
		return nil, valueErr("再開時の方針は12,000文字以内で入力してください。")
	}
	return m.transition("resume", map[string]string{"request_id": id, "direction": direction})
}
func (m *Manager) ConfirmDirection(token, id string) ([]byte, error) {
	return m.transition("confirm_direction", map[string]string{"token": token, "request_id": id})
}

func (m *Manager) transition(op string, args map[string]string) ([]byte, error) {
	var view []byte
	err := m.store.WithLock(func() error {
		c, err := m.snapshot()
		if err != nil {
			return err
		}
		if op == "request_pause" {
			c.fresh = newID()
		}
		result, f := c.run(op, args)
		// Legacy request_pause publishes control before building the owner view.
		if c.saved != nil {
			if c.control == nil {
				err = m.store.Create(controlFile, c.encoded)
			} else {
				err = m.store.Replace(controlFile, c.encoded)
			}
			if err != nil {
				return err
			}
		}
		if f != nil {
			return f
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			return err
		}
		view, _ = restore(encoded)
		if view == nil {
			return valueErr("記録を復元できません。")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return view, nil
}
