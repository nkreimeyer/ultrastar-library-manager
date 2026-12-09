package songmeta

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nkreimeyer/library-manager/fsops"
	"github.com/nkreimeyer/library-manager/internal/testutil"
)

func fixedNow(t *testing.T) {
	t.Helper()
	old := Now
	Now = func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { Now = old })
}

func TestReadMissingFile(t *testing.T) {
	m, err := Read(nil, t.TempDir())
	if err != nil || m.Version != 0 || m.RemovedTags != nil || m.extra != nil {
		t.Errorf("Read = %+v, %v; want an empty Meta", m, err)
	}
}

func TestUpdateWritesAndKeepsUnknownFields(t *testing.T) {
	fixedNow(t)
	dir := t.TempDir()
	testutil.WriteFile(t, Path(dir), `{"version": 1, "future": {"a": 1}, "check": {"broken": true, "checked": "x"}}`)
	ops := fsops.New(false)
	written, err := Update(ops, dir, func(m *Meta) bool {
		m.RemovedTags = append(m.RemovedTags, RemovedTag{Txt: "song.txt", Line: "#MYTAG:<a&b>", Removed: Stamp()})
		return true
	})
	if err != nil || !written {
		t.Fatalf("Update = %v, %v", written, err)
	}
	want := `{
  "check": {
    "broken": true,
    "media": false,
    "deep": false,
    "checked": "x"
  },
  "future": {
    "a": 1
  },
  "removedTags": [
    {
      "txt": "song.txt",
      "line": "#MYTAG:<a&b>",
      "removed": "2026-12-09T10:00:00Z"
    }
  ],
  "version": 1
}
`
	if got := testutil.ReadFile(t, Path(dir)); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
	// The same content again is no write; a change func reporting nothing is none either.
	if written, err := Update(ops, dir, func(*Meta) bool { return true }); written || err != nil {
		t.Errorf("unchanged Update = %v, %v", written, err)
	}
	if written, err := Update(ops, dir, func(m *Meta) bool { m.History = []Event{{Action: "x"}}; return false }); written || err != nil {
		t.Errorf("Update reporting no change = %v, %v", written, err)
	}
	if strings.Contains(testutil.ReadFile(t, Path(dir)), "history") {
		t.Error("a change reported as none was written")
	}
	if ops.Stats().Failed != 0 {
		t.Errorf("failed: %d", ops.Stats().Failed)
	}
}

// A file that cannot be parsed is left as it is, the error is returned and counted.
func TestUpdateRefusesDamagedFile(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, Path(dir), "{broken")
	ops := fsops.New(false)
	called := false
	written, err := Update(ops, dir, func(*Meta) bool { called = true; return true })
	if err == nil || written || called {
		t.Errorf("Update = %v, %v (change called %v), want an error", written, err, called)
	}
	if !strings.Contains(err.Error(), FileName) {
		t.Errorf("error %q does not name the file", err)
	}
	if got := testutil.ReadFile(t, Path(dir)); got != "{broken" {
		t.Errorf("the damaged file was changed: %q", got)
	}
	if ops.Stats().Failed != 1 {
		t.Errorf("failed = %d, want 1", ops.Stats().Failed)
	}
}

// A dry run only plans the write; a second Update of the run reads the planned content.
func TestUpdateDryRun(t *testing.T) {
	dir := t.TempDir()
	ops := fsops.New(true)
	for _, tag := range []string{"#A:1", "#B:2"} {
		if written, err := Update(ops, dir, func(m *Meta) bool {
			m.RemovedTags = append(m.RemovedTags, RemovedTag{Txt: "s.txt", Line: tag})
			return true
		}); !written || err != nil {
			t.Fatalf("Update = %v, %v", written, err)
		}
	}
	if _, err := os.Stat(Path(dir)); !os.IsNotExist(err) {
		t.Errorf("a dry run wrote the file: %v", err)
	}
	m, err := Read(ops, dir)
	if err != nil || len(m.RemovedTags) != 2 || m.Version != Version {
		t.Errorf("planned content = %+v, %v", m, err)
	}
}

func TestIsMetaFile(t *testing.T) {
	if !IsMetaFile(FileName) || IsMetaFile("library-manager.json") || IsMetaFile(filepath.Join("x", FileName)) {
		t.Error("IsMetaFile")
	}
}
