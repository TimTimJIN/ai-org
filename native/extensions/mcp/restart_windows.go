package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"unicode/utf8"
)

// RestartResearch reconciles only synthetic research jobs, never PC tasks,
// case ownership, queued work, terminal evidence or a running server.
func (s Store) RestartResearch(ctx context.Context) (int, error) {
	return s.reconcile(ctx, "yes")
}

// reconcile ends the jobs that a stopped server left running, desktop work
// included unless only research is asked for.
func (s Store) reconcile(ctx context.Context, researchOnly string) (int, error) {
	count := 0
	e := s.whileStopped(func() error {
		return s.changeJournal(ctx, func(db connection, root *os.Root) error {
			if _, _, err := history(ctx, db, root); err != nil {
				return err
			}
			var ids []string
			err := db.rows("SELECT id FROM jobs WHERE status='running' AND (?<>'yes' OR substr(profile,1,3)<>'pc:') ORDER BY id LIMIT 10001", func(b []byte) error {
				if len(ids) >= 10000 || !jobID.Match(b) {
					return ErrStorage
				}
				ids = append(ids, string(b))
				return ctx.Err()
			}, researchOnly)
			if err != nil {
				return err
			}
			for _, id := range ids {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				record, e := terminalRecord(root, id)
				if e != nil {
					return e
				}
				if e = moveJob(db, id, "running", record.Status, record.Detail, false); e != nil {
					return e
				}
				count++
			}
			return nil
		})
	})
	if e != nil {
		return 0, e
	}
	return count, nil
}

type terminal struct{ ID, Status, Detail string }

func terminalRecord(root *os.Root, id string) (terminal, error) {
	name := "terminal-" + id + ".json"
	info, e := root.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		return terminal{id, "interrupted", "Server restarted; local operator must inspect claim before retry"}, nil
	}
	if e != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return terminal{}, ErrStorage
	}
	f, e := root.Open(name)
	if e != nil {
		return terminal{}, ErrStorage
	}
	defer f.Close()
	actual, e := f.Stat()
	var attrs syscall.ByHandleFileInformation
	if e != nil || !os.SameFile(actual, info) || syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &attrs) != nil || attrs.NumberOfLinks != 1 {
		return terminal{}, ErrStorage
	}
	b, e := io.ReadAll(io.LimitReader(f, 16385))
	if e != nil || len(b) > 16384 || !utf8.Valid(b) {
		return terminal{}, ErrStorage
	}
	return decodeTerminal(b, id)
}
func decodeTerminal(b []byte, id string) (terminal, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return terminal{}, ErrStorage
	}
	fields := map[string]string{}
	for d.More() {
		if err := terminalField(d, fields); err != nil {
			return terminal{}, err
		}
	}
	if t, e := d.Token(); e != nil || t != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return terminal{}, ErrStorage
	}
	r := terminal{fields["id"], fields["status"], fields["detail"]}
	if r.ID != id || r.Detail == "" || len(r.Detail) > 4096 {
		return terminal{}, ErrStorage
	}
	switch r.Status {
	case "completed", "completed_cleanup_required", "cancelled", "stopped", "failed", "interrupted":
		return r, nil
	default:
		return terminal{}, ErrStorage
	}
}

func terminalField(d *json.Decoder, fields map[string]string) error {
	t, e := d.Token()
	k, ok := t.(string)
	if e != nil || !ok || k != "id" && k != "status" && k != "detail" {
		return ErrStorage
	}
	if _, dup := fields[k]; dup {
		return ErrStorage
	}
	var v string
	if d.Decode(&v) != nil || v == "" || strings.ContainsRune(v, 0) {
		return ErrStorage
	}
	fields[k] = v
	return nil
}
