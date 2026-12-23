package mcp

import (
	"context"
	"os"
	"path/filepath"
	"sort"
)

// UnreferencedSegments reports candidates for inspection on an offline copy.
// BEGIN IMMEDIATE excludes cooperating writers during the scan. No file is
// deleted or adopted. A missing or corrupt referenced file invalidates the scan.
func (s Store) UnreferencedSegments(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(s.Path))
	if err != nil {
		return nil, ErrStorage
	}
	defer root.Close()
	var names []string
	err = withDB(s.Path, readWrite, func(db connection) error {
		return db.transaction(true, func() error {
			if _, _, e := history(ctx, db, root); e != nil {
				return e
			}
			used := map[string]bool{}
			if e := db.rows("SELECT name FROM audit_segments", func(b []byte) error {
				used[string(b)] = true
				return ctx.Err()
			}); e != nil {
				return e
			}
			var e error
			names, e = scanUnused(ctx, root, used)
			return e
		})
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

func scanUnused(ctx context.Context, root *os.Root, used map[string]bool) ([]string, error) {
	const dir = "audit-archive"
	info, err := root.Lstat(dir)
	if os.IsNotExist(err) && len(used) == 0 {
		return nil, ctx.Err()
	}
	if err != nil || !info.IsDir() {
		return nil, ErrAudit
	}
	folder, err := root.OpenRoot(dir)
	if err != nil {
		return nil, ErrAudit
	}
	defer folder.Close()
	f, err := folder.Open(".")
	if err != nil {
		return nil, ErrAudit
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, ErrAudit
	}
	var names []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if !segmentName.MatchString(name) || used[name] {
			continue
		}
		stat, e := folder.Lstat(name)
		if e != nil || !stat.Mode().IsRegular() {
			return nil, ErrAudit
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, ctx.Err()
}
