package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const samples = "CREATE TABLE audit_samples(key TEXT PRIMARY KEY,at REAL);"

func TestSampleWindow(t *testing.T) {
	s := testJournal(t, samples)
	ctx := context.Background()
	for _, test := range []struct {
		sec   int64
		actor string
		want  bool
	}{{1, "one", true}, {60, "one", false}, {60, "other", true}, {61, "one", true}} {
		got, e := s.samplePending(ctx, test.actor, "one", func() time.Time { return time.Unix(test.sec, 0) })
		if got != test.want || e != nil {
			t.Fatal(test, got, e)
		}
	}
	if ok, e := s.samplePending(ctx, "one", "one", func() time.Time { return time.Unix(10, 0) }); ok || e != ErrAudit {
		t.Fatal("clock rollback", ok, e)
	}
	if ok, e := s.SamplePending(ctx, "bad string", "one"); ok || e != ErrUnavailable {
		t.Fatal("invalid identifier")
	}
	a, e := s.VerifyAudit(ctx)
	if e != nil || a.Events != 3 {
		t.Fatal(a, e)
	}
}

func TestConcurrentSamples(t *testing.T) {
	ctx := context.Background()
	s := testJournal(t, samples)
	results := make(chan bool, 8)
	for i := 0; i < cap(results); i++ {
		go func() {
			ok, e := s.SamplePending(ctx, "a", "one")
			if e != nil {
				t.Error(e)
			}
			results <- ok
		}()
	}
	n := 0
	for i := 0; i < cap(results); i++ {
		if <-results {
			n++
		}
	}
	a, e := s.VerifyAudit(ctx)
	if e != nil || n != 1 || a.Events != 1 {
		t.Fatal(n, a, e)
	}
}

func TestSampleRollback(t *testing.T) {
	s := testJournal(t, samples+"CREATE TRIGGER reject BEFORE INSERT ON audit_samples BEGIN SELECT RAISE(IGNORE); END;")
	ctx := context.Background()
	if ok, e := s.SamplePending(ctx, "a", "one"); ok || e == nil {
		t.Fatal(ok, e)
	}
	if a, e := s.VerifyAudit(ctx); e != nil || a.Events != 0 {
		t.Fatal(a, e)
	}
}

// The exporter checks context before each write. End the isolated child
// when its first line is visible but there is still another line to write.
type crashMidFile struct {
	context.Context
	dir string
}

func (c crashMidFile) Err() error {
	files, _ := filepath.Glob(filepath.Join(c.dir, "audit-archive", "*.jsonl"))
	if len(files) == 1 {
		if info, e := os.Stat(files[0]); e == nil && info.Size() > 0 {
			os.Exit(77)
		}
	}
	return c.Context.Err()
}

func TestArchiveExit(t *testing.T) {
	ctx := context.Background()
	if dir := os.Getenv("AI_ORG_ARCHIVE_EXIT"); dir != "" {
		marker, e := os.ReadFile(filepath.Join(dir, "fixture.marker"))
		if e != nil || string(marker) != "archive-exit" {
			t.Fatal("fixture")
		}
		s := Store{Path: filepath.Join(dir, "state.sqlite3")}
		if os.Getenv("AI_ORG_ARCHIVE_POINT") == "mid" {
			ctx = crashMidFile{ctx, dir}
		}
		report, e := s.ArchiveAudit(ctx)
		if e != nil || report.Archived != 2 {
			t.Fatal(report, e)
		}
		os.Exit(78)
	}
	for _, point := range []string{"mid", "committed"} {
		t.Run(point, func(t *testing.T) {
			s := testJournal(t, "")
			dir := filepath.Dir(s.Path)
			if e := os.WriteFile(filepath.Join(dir, "fixture.marker"), []byte("archive-exit"), 0600); e != nil {
				t.Fatal(e)
			}
			for i := 0; i < 2; i++ {
				if e := s.recordLookup(ctx, Principal{}, "", "get_job", "", "attempt"); e != nil {
					t.Fatal(e)
				}
			}
			before, e := s.VerifyAudit(ctx)
			if e != nil {
				t.Fatal(e)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestArchiveExit$")
			cmd.Env = append(os.Environ(), "AI_ORG_ARCHIVE_EXIT="+dir, "AI_ORG_ARCHIVE_POINT="+point)
			want := 78
			if point == "mid" {
				want = 77
			}
			e = cmd.Run()
			if exit, ok := e.(*exec.ExitError); !ok || exit.ExitCode() != want {
				t.Fatal("injection", e)
			}
			names, e := s.UnreferencedSegments(ctx)
			if e != nil {
				t.Fatal(e)
			}
			if point == "mid" {
				if len(names) != 1 {
					t.Fatal(names)
				}
				b, e := os.ReadFile(filepath.Join(dir, "audit-archive", names[0]))
				if e != nil || strings.Count(string(b), "\n") != 1 {
					t.Fatal("not partial", e)
				}
			} else {
				if len(names) != 0 {
					t.Fatal(names)
				}
				before.Segments++
			}
			if a, e := s.VerifyAudit(ctx); e != nil || a != before {
				t.Fatal(a, e)
			}
			report, e := s.ArchiveAudit(ctx)
			if e != nil {
				t.Fatal(e)
			}
			if point == "mid" && (report.Archived != 2 || report.Head != before.Head || report.File == names[0]) {
				t.Fatal(report)
			}
			if point == "committed" && report != (ArchiveResult{}) {
				t.Fatal(report)
			}
			if e = s.recordLookup(ctx, Principal{}, "", "get_job", "", "attempt"); e != nil {
				t.Fatal(e)
			}
			if a, e := s.VerifyAudit(ctx); e != nil || a.Events != 3 || a.Segments != 1 {
				t.Fatal(a, e)
			}
		})
	}
}
