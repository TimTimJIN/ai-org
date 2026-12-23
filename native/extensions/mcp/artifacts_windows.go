package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"

	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
)

const maxArtifact = 8 << 20
const partSize = 48000
const artifactRow = `SELECT json_object('case_id',a.case_id,'name',a.name,'size',a.size,'sha256',a.sha256)
 FROM artifacts a JOIN cases c ON a.case_id=c.case_id AND a.project=c.project
 WHERE a.project=? AND a.id=?`
const artifactList = `SELECT json_object('id',id,'name',name,'size',size,'sha256',sha256)
 FROM artifacts WHERE project=? AND case_id=? ORDER BY id LIMIT 200`

type published struct {
	Case   string `json:"case_id"`
	Name   string
	Size   int64
	SHA256 string
}

func (s CaseService) listArtifacts(ctx context.Context, db connection, project, id string) (any, error) {
	if _, err := db.one("SELECT 1 FROM cases WHERE project=? AND case_id=?", project, id); err != nil {
		return nil, err
	}
	if _, err := (catalog.Catalog{Cases: s.Cases}).Read(id); err != nil {
		return nil, ErrStorage
	}
	items := []json.RawMessage{}
	err := db.rows(artifactList, func(row []byte) error {
		items = append(items, json.RawMessage(row))
		return ctx.Err()
	}, project, id)
	return map[string]any{"artifacts": items}, err
}

func validOutput(name string) bool {
	return filepath.IsLocal(name) && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\:\x00") && strings.TrimRight(name, " .") == name
}
func (s CaseService) loadOutput(meta published) ([]byte, error) {
	if !validCase.MatchString(meta.Case) || !validOutput(meta.Name) || meta.Size < 0 || meta.Size > maxArtifact {
		return nil, ErrUnavailable
	}
	if _, e := (catalog.Catalog{Cases: s.Cases}).Read(meta.Case); e != nil {
		return nil, ErrStorage
	}
	folder, e := casestore.Open(s.Cases, meta.Case)
	if e != nil {
		return nil, ErrStorage
	}
	defer folder.Close()
	_, f, e := folder.OpenSource("outputs/" + meta.Name)
	if e != nil {
		return nil, ErrStorage
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, meta.Size+1))
	if e != nil || int64(len(b)) != meta.Size {
		return nil, ErrStorage
	}
	digest := sha256.Sum256(b)
	if hex.EncodeToString(digest[:]) != meta.SHA256 {
		return nil, ErrStorage
	}
	return b, nil
}

func (s CaseService) chunk(ctx context.Context, raw []byte, id string, offset int64) (any, error) {
	var meta published
	if json.Unmarshal(raw, &meta) != nil || offset < 0 || offset > meta.Size {
		return nil, ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, e := s.loadOutput(meta)
	if e != nil {
		return nil, e
	}
	end := min(offset+partSize, meta.Size)
	var next *int64
	if end < meta.Size {
		next = &end
	}
	return map[string]any{"artifact_id": id, "name": meta.Name, "sha256": meta.SHA256, "size": meta.Size, "encoding": "base64", "data": base64.StdEncoding.EncodeToString(b[offset:end]), "next_offset": next}, ctx.Err()
}

// Do not hold the DB write lock during file I/O. Confirm the binding and
// publication again in the transaction that records the outcome.
func (s CaseService) fetch(ctx context.Context, p Principal, project, id string, offset int64) (any, error) {
	const action = "get_artifact"
	if !jobID.MatchString(id) {
		id = ""
	}
	if err := s.DB.recordLookup(ctx, p, project, action, id, "attempt"); err != nil {
		return nil, err
	}
	if !s.DB.actionAllowed(p, project, action) {
		return nil, ErrUnavailable
	}
	var snapshot []byte
	var result any
	var err error = ErrUnavailable
	if id != "" {
		snapshot, err = readOne(s.DB.Path, project, id, artifactRow)
		if err == nil {
			result, err = s.chunk(ctx, snapshot, id, offset)
		}
	}
	return finishRead(ctx, s.DB, p, project, id, action, func(db connection) (any, error) {
		if err != nil {
			return nil, err
		}
		current, e := db.one(artifactRow, project, id)
		if e != nil || !bytes.Equal(snapshot, current) {
			return nil, ErrUnavailable
		}
		return result, nil
	})
}
