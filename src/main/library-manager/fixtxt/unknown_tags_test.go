package fixtxt

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nkreimeyer/library-manager/internal/testutil"
	"github.com/nkreimeyer/library-manager/songmeta"
)

func fixedMetaTime(t *testing.T) {
	t.Helper()
	old := songmeta.Now
	songmeta.Now = func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { songmeta.Now = old })
}

const unknownTxt = "#ARTIST:A\n#TITLE:Song\n#MyNote : hello\n#MP3:song.mp3\n#CREATOR:me\n#UPDATED:2020\n" +
	notesBody + "#AFTER:notes\n"

func TestRemoveUnknownTags(t *testing.T) {
	fixedMetaTime(t)
	cfg := newLibrary(t, false)
	dir := filepath.Join(cfg.SongDir, "A - Song")
	testutil.WriteFiles(t, dir, map[string]string{"song.txt": unknownTxt, "song.mp3": "audio"})
	ops := runWith(t, cfg, DefaultOptions())
	if ops.Stats().Failed != 0 {
		t.Errorf("failed: %d", ops.Stats().Failed)
	}
	// Only the header loses its unknown tags; a "#" line after the notes stays.
	want := "#ARTIST:A\n#TITLE:Song\n#MP3:song.mp3\n#CREATOR:me\n" + notesBody + "#AFTER:notes\n"
	if got := testutil.ReadFile(t, filepath.Join(dir, "song.txt")); got != want {
		t.Errorf("txt = %q, want %q", got, want)
	}
	m, err := songmeta.Read(nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	wantTags := []songmeta.RemovedTag{
		{Txt: "song.txt", Line: "#MyNote : hello", Removed: "2026-12-09T10:00:00Z"},
		{Txt: "song.txt", Line: "#UPDATED:2020", Removed: "2026-12-09T10:00:00Z"},
	}
	if len(m.RemovedTags) != len(wantTags) || m.RemovedTags[0] != wantTags[0] || m.RemovedTags[1] != wantTags[1] {
		t.Errorf("removed tags = %+v, want %+v", m.RemovedTags, wantTags)
	}

	// The same line again (put back by hand) is removed but not recorded twice.
	testutil.WriteFile(t, filepath.Join(dir, "song.txt"), unknownTxt)
	runWith(t, cfg, DefaultOptions())
	if m, _ := songmeta.Read(nil, dir); len(m.RemovedTags) != 2 {
		t.Errorf("after a second run: %+v", m.RemovedTags)
	}
	// cleanup's job: the metadata file is no leftover; fixtxt itself never moves it.
	if !testutil.Exists(songmeta.Path(dir)) {
		t.Error("the metadata file is gone")
	}
}

func TestRemoveUnknownTagsDryRun(t *testing.T) {
	cfg := newLibrary(t, true)
	dir := filepath.Join(cfg.SongDir, "A - Song")
	testutil.WriteFiles(t, dir, map[string]string{"song.txt": unknownTxt, "song.mp3": "audio"})
	before := testutil.Snapshot(t, cfg.SongDir)
	ops := runWith(t, cfg, DefaultOptions())
	if testutil.Snapshot(t, cfg.SongDir) != before {
		t.Error("a dry run changed the library")
	}
	if m, err := songmeta.Read(ops, dir); err != nil || len(m.RemovedTags) != 2 {
		t.Errorf("planned metadata = %+v, %v", m, err)
	}
}

func TestRemoveUnknownTagsOff(t *testing.T) {
	cfg := newLibrary(t, false)
	dir := filepath.Join(cfg.SongDir, "A - Song")
	testutil.WriteFiles(t, dir, map[string]string{"song.txt": unknownTxt, "song.mp3": "audio"})
	runWith(t, cfg, without(func(o *Options) { o.UnknownTags = false }))
	if got := testutil.ReadFile(t, filepath.Join(dir, "song.txt")); got != unknownTxt {
		t.Errorf("txt = %q, want it unchanged", got)
	}
	if testutil.Exists(songmeta.Path(dir)) {
		t.Error("a metadata file was written")
	}
}

// A metadata file that cannot be parsed keeps the txt as it is: the tags are never lost.
func TestRemoveUnknownTagsDamagedMeta(t *testing.T) {
	cfg := newLibrary(t, false)
	dir := filepath.Join(cfg.SongDir, "A - Song")
	testutil.WriteFiles(t, dir, map[string]string{"song.txt": unknownTxt, "song.mp3": "audio", songmeta.FileName: "{"})
	o := runWith(t, cfg, DefaultOptions())
	if got := testutil.ReadFile(t, filepath.Join(dir, "song.txt")); got != unknownTxt {
		t.Errorf("txt = %q, want it unchanged", got)
	}
	if got := testutil.ReadFile(t, songmeta.Path(dir)); got != "{" {
		t.Errorf("the damaged metadata file was changed: %q", got)
	}
	if o.Stats().Failed != 1 {
		t.Errorf("failed = %d, want 1", o.Stats().Failed)
	}
}

// A symlinked txt is never rewritten, so nothing is recorded either.
func TestRemoveUnknownTagsSymlink(t *testing.T) {
	cfg := newLibrary(t, false)
	dir := filepath.Join(cfg.SongDir, "A - Song")
	target := filepath.Join(t.TempDir(), "real.txt")
	testutil.WriteFile(t, target, unknownTxt)
	testutil.WriteFiles(t, dir, map[string]string{"song.mp3": "audio"})
	if err := os.Symlink(target, filepath.Join(dir, "song.txt")); err != nil {
		t.Skip(err)
	}
	runWith(t, cfg, DefaultOptions())
	if got := testutil.ReadFile(t, target); got != unknownTxt {
		t.Errorf("txt = %q", got)
	}
	if testutil.Exists(songmeta.Path(dir)) {
		t.Error("removed tags of an unchanged txt were recorded")
	}
}

func TestDropUnknownTagsShortTxt(t *testing.T) {
	lines := []string{"#FOO:1\n", "#BAR:2\n"}
	if kept, removed := dropUnknownTags(lines); len(kept) != 2 || removed != nil {
		t.Errorf("dropUnknownTags(2 lines) = %q, %q", kept, removed)
	}
	kept, removed := dropUnknownTags([]string{"#FOO:1\n", "#TITLE:x\n", ": 0 1 0 a\n"})
	if len(kept) != 2 || len(removed) != 1 || removed[0] != "#FOO:1\n" {
		t.Errorf("dropUnknownTags = %q, %q", kept, removed)
	}
}
