package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"time"
	"unicode/utf8"

	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
)

const boundCaseSQL = "SELECT 1 FROM cases WHERE project=? AND case_id=?"
const byFilename = "SELECT id FROM artifacts WHERE project=? AND case_id=? AND name=?"

// PublishLocal records a local operator's artifact in an isolated migration
// copy. It is deliberately absent from CallRead and never sends data anywhere.
func (s CaseService) PublishLocal(ctx context.Context, project, id, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !s.DB.Projects[project] || !projectID.MatchString(project) || !validCase.MatchString(id) || !utf8.ValidString(name) || !validOutput(name) {
		return "", ErrUnavailable
	}
	if _, err := readOne(s.DB.Path, project, id, boundCaseSQL); err != nil {
		return "", err
	}
	if _, err := (catalog.Catalog{Cases: s.Cases}).Read(id); err != nil {
		return "", ErrStorage
	}
	folder, err := casestore.Open(s.Cases, id)
	if err != nil {
		return "", ErrStorage
	}
	defer folder.Close()
	// Deny writers and replacement until SQLite has committed. Hash before
	// taking the write reservation, then check the project binding again.
	_, f, err := folder.OpenSource("outputs/" + name)
	if err != nil {
		return "", ErrStorage
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, maxArtifact+1))
	if err != nil || n > maxArtifact {
		return "", ErrStorage
	}
	meta := published{id, name, n, hex.EncodeToString(hash.Sum(nil))}
	var key string
	err = s.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		var e error
		key, e = publish(ctx, db, root, project, meta, "local-operator")
		return e
	})
	if err != nil {
		return "", err
	}
	return key, nil
}

func currentPublication(db connection, project string, meta published) (string, error) {
	key, err := db.one(byFilename, project, meta.Case, meta.Name)
	if err != nil {
		return "", err
	}
	if !jobID.Match(key) {
		return "", ErrStorage
	}
	b, err := db.one(artifactRow, project, string(key))
	var got published
	if err != nil || json.Unmarshal(b, &got) != nil {
		return "", ErrStorage
	}
	if got != meta {
		return "", ErrUnavailable
	}
	return string(key), nil
}

func publish(ctx context.Context, db connection, root *os.Root, project string, meta published, actor string) (string, error) {
	if _, e := db.one(boundCaseSQL, project, meta.Case); e != nil {
		return "", e
	}
	if key, e := currentPublication(db, project, meta); e != ErrUnavailable {
		return key, e
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	nonce[6] = nonce[6]&0x0f | 0x40
	nonce[8] = nonce[8]&0x3f | 0x80
	key := hex.EncodeToString(nonce[:])
	if e := db.rows("DELETE FROM artifacts WHERE project=? AND case_id=? AND name=?", nil, project, meta.Case, meta.Name); e != nil {
		return "", e
	}
	const insert = "INSERT INTO artifacts(id,project,case_id,name,size,sha256) VALUES(?,?,?,?,?,?)"
	if e := db.rows(insert, nil, key, project, meta.Case, meta.Name, strconv.FormatInt(meta.Size, 10), meta.SHA256); e != nil {
		return "", e
	}
	now := time.Now()
	event := auditEvent{Actor: actor, Project: project, Action: "artifact.publish", Target: key, Outcome: "ok", At: float64(now.Unix()) + float64(now.Nanosecond())/1e9}
	if e := appendEvent(ctx, db, root, event); e != nil {
		return "", e
	}
	if actual, e := currentPublication(db, project, meta); e != nil || actual != key {
		return "", ErrStorage
	}
	return key, nil
}
