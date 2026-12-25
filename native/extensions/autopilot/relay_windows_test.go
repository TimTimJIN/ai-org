package autopilot

import (
	"os"
	"syscall"
	"testing"
)

func TestReleaseRelay(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	data := []byte("test")
	orig, err := exclusiveRecord(dir, "RUNNING", data)
	if err != nil {
		t.Fatal(err)
	}
	if err = dir.Rename("RUNNING", "previous"); err != nil {
		t.Fatal(err)
	}
	replacement, err := exclusiveRecord(dir, "RUNNING", data)
	if err != nil {
		t.Fatal(err)
	}
	if releaseRelay(dir, orig, data) {
		t.Fatal("removed replacement")
	}
	held, err := dir.Open("RUNNING")
	if err != nil {
		t.Fatal(err)
	}
	if releaseRelay(dir, replacement, data) {
		t.Fatal("removed busy file")
	}
	if err = held.Close(); err != nil {
		t.Fatal(err)
	}
	if releaseRelay(dir, replacement, []byte("fake")) {
		t.Fatal("removed changed content")
	}
	if !releaseRelay(dir, replacement, data) || present(dir, "RUNNING") {
		t.Fatal("did not remove owned record")
	}
}

func TestRelayCheckedHandleBlocksReplacement(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	data := []byte("test")
	orig, err := exclusiveRecord(dir, "RUNNING", data)
	if err != nil {
		t.Fatal(err)
	}
	f := openOwnedRelay(dir, orig, data)
	if f == nil {
		t.Fatal("open")
	}
	defer f.Close()
	if dir.Rename("RUNNING", "other") == nil {
		t.Fatal("rename")
	}
	if dir.Remove("RUNNING") == nil {
		t.Fatal("remove")
	}
	if w, e := dir.OpenFile("RUNNING", os.O_WRONLY, 0); e == nil {
		w.Close()
		t.Fatal("write")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = dir.Rename("RUNNING", "other"); err != nil {
		t.Fatal(err)
	}
	if err = dir.Remove("other"); err != nil {
		t.Fatal(err)
	}
}

func TestPinRejectsStaleRelay(t *testing.T) {
	for _, mode := range []string{"missing", "replaced", "edited", "writer"} {
		t.Run(mode, func(t *testing.T) {
			dir, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			data := []byte("test")
			orig, err := exclusiveRecord(dir, "RUNNING", data)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing":
				err = dir.Remove("RUNNING")
			case "replaced":
				if err = dir.Rename("RUNNING", "old"); err != nil {
					t.Fatal(err)
				}
				_, err = exclusiveRecord(dir, "RUNNING", data)
			case "edited":
				err = dir.WriteFile("RUNNING", []byte("fake"), 0600)
			case "writer":
				w, e := dir.OpenFile("RUNNING", os.O_WRONLY, 0)
				if e != nil {
					t.Fatal(e)
				}
				defer w.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			if f := checkedRelayHandle(dir, orig, data, syscall.GENERIC_READ, syscall.FILE_SHARE_READ); f != nil {
				f.Close()
				t.Fatal("pinned stale or writable ticket")
			}
		})
	}
}
