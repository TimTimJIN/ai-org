package mcp

import (
	"ai-org/native/internal/casestore"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

var errEvidence = errors.New("terminal result not committed and evidence could not be saved")

// A marker never converts a failed DB operation into a successful response.
// Its three lowercase fields are consumed by both restart implementations.
func (s Store) finishFixture(ctx context.Context, j workerJob, status, detail string) error {
	err := s.changeJournal(ctx, func(db connection, root *os.Root) error {
		if e := moveJob(db, j.ID, "running", status, detail, true); e != nil {
			return e
		}
		return workerEvent(ctx, db, root, j, "job.finish", status)
	})
	if err == nil {
		return nil
	}
	raw, e := json.Marshal(map[string]string{"id": j.ID, "status": status, "detail": detail})
	if e != nil || casestore.PublishTerminal(filepath.Dir(s.Path), j.ID, raw) != nil {
		return errEvidence
	}
	return err
}

const statusMarker = "<!-- ai-org:mcp-status -->"
const statusBreak = "\n---\n\n"

func (r *execution) updatedStatus(previous []byte, status, detail string) ([]byte, error) {
	if !utf8.Valid(previous) {
		return nil, ErrStorage
	}
	text := strings.ReplaceAll(string(previous), "\r\n", "\n")
	for _, heading := range []string{"# MCP 調査状況", "# MCP PC作業状況"} {
		if strings.HasPrefix(text, heading+"\n"+statusMarker+"\n") {
			_, tail, ok := strings.Cut(text, statusBreak)
			if !ok {
				return nil, ErrStorage
			}
			text = tail
			break
		}
	}
	heading := "# MCP 調査状況"
	if r.pc != nil {
		heading = "# MCP PC作業状況"
	}
	head := heading + "\n" + statusMarker + "\n更新: " + time.Now().Format("2006-01-02") + "\n状態: " + status + "\n担当: " + r.actor() + "\n\n" + detail
	return []byte(head + statusBreak + text), nil
}
func (r *execution) writeStatus(f *casestore.Store, status, detail string) error {
	return r.edit.WithWrite(r.token, func() error {
		prev, e := f.SourceText("STATUS.md")
		if e != nil {
			return e
		}
		raw, e := r.updatedStatus(prev, status, detail)
		if e != nil {
			return e
		}
		return f.Replace("STATUS.md", raw)
	})
}
