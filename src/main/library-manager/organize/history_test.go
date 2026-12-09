package organize

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nkreimeyer/library-manager/fsops"
	"github.com/nkreimeyer/library-manager/internal/testutil"
	"github.com/nkreimeyer/library-manager/songmeta"
)

func fixedHistoryTime(t *testing.T) {
	t.Helper()
	old := songmeta.Now
	songmeta.Now = func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { songmeta.Now = old })
}

func history(t *testing.T, folder string) []songmeta.Event {
	t.Helper()
	m, err := songmeta.Read(nil, folder)
	if err != nil {
		t.Fatal(err)
	}
	return m.History
}

func wantHistory(t *testing.T, folder string, want ...songmeta.Event) {
	t.Helper()
	got := history(t, folder)
	if len(got) != len(want) {
		t.Fatalf("history of %s = %+v, want %+v", folder, got, want)
	}
	for i := range want {
		want[i].Time = "2026-12-09T10:00:00Z"
		if got[i] != want[i] {
			t.Errorf("history[%d] of %s = %+v, want %+v", i, folder, got[i], want[i])
		}
	}
}

// Every move of a song folder (to the library, to duplicates/, back by undo) is added to
// the song's history; a dry run only plans it.
func TestRunRecordsHistory(t *testing.T) {
	noFFprobe(t)
	fixedHistoryTime(t)
	base := t.TempDir()
	lib, src, out := filepath.Join(base, "library"), filepath.Join(base, "usb"), filepath.Join(base, "out")
	testutil.WriteFiles(t, src, merge(
		songFiles("ABBA - SOS", "ABBA", "SOS", "cover"),
		songFiles("old/ABBA - SOS", "ABBA", "SOS"), // the duplicate: no cover
	))
	tiers := [][]string{{src}}
	before := testutil.Snapshot(t, src)
	runOrganize(t, organizeCfg(t, tiers, lib, filepath.Join(base, "dry"), true), Options{})
	if testutil.Snapshot(t, src) != before {
		t.Error("a dry run changed the source")
	}

	if st, _ := runOrganize(t, organizeCfg(t, tiers, lib, out, false), Options{}); st.Failed != 0 {
		t.Fatalf("stats = %+v", st)
	}
	kept, dup := filepath.Join(lib, "A", "ABBA - SOS"), filepath.Join(out, "duplicates", "usb", "old", "ABBA - SOS")
	wantHistory(t, kept, songmeta.Event{Action: "organize", From: filepath.Join(src, "ABBA - SOS"), To: kept, Source: "usb"})
	wantHistory(t, dup, songmeta.Event{Action: "organize", From: filepath.Join(src, "old", "ABBA - SOS"), To: dup, Source: "usb"})

	if st := runUndo(t, organizeCfg(t, nil, lib, out, false)); st.Failed != 0 {
		t.Fatalf("undo: %+v", st)
	}
	back := filepath.Join(src, "ABBA - SOS")
	wantHistory(t, back,
		songmeta.Event{Action: "organize", From: back, To: kept, Source: "usb"},
		songmeta.Event{Action: "undo", From: kept, To: back})
}

// A swap through a temporary name records only the song's way from its old place to its
// target, never the temporary name.
func TestRunHistorySwap(t *testing.T) {
	noFFprobe(t)
	fixedHistoryTime(t)
	lib := filepath.Join(t.TempDir(), "library")
	testutil.WriteFiles(t, lib, merge(
		songFiles("A/ABBA - SOS", "Zed", "Song"),
		songFiles("Z/Zed - Song", "ABBA", "SOS"),
	))
	out := filepath.Join(filepath.Dir(lib), "out")
	if st, _ := runOrganize(t, organizeCfg(t, [][]string{{lib}}, lib, out, false), Options{}); st.Failed != 0 {
		t.Fatalf("stats = %+v", st)
	}
	a, z := filepath.Join(lib, "A", "ABBA - SOS"), filepath.Join(lib, "Z", "Zed - Song")
	wantHistory(t, a, songmeta.Event{Action: "organize", From: z, To: a, Source: "library"})
	wantHistory(t, z, songmeta.Event{Action: "organize", From: a, To: z, Source: "library"})
	if st := runUndo(t, organizeCfg(t, nil, lib, out, false)); st.Failed != 0 {
		t.Fatalf("undo: %+v", st)
	}
	// Each folder is back with its own history; the parking moves are not in it.
	wantHistory(t, a,
		songmeta.Event{Action: "organize", From: a, To: z, Source: "library"},
		songmeta.Event{Action: "undo", From: z, To: a})
	wantHistory(t, z,
		songmeta.Event{Action: "organize", From: z, To: a, Source: "library"},
		songmeta.Event{Action: "undo", From: a, To: z})
}

// remove and a restore of what it set aside are in the history too; a restored file
// (extra-files/) is not.
func TestRemoveAndRestoreRecordHistory(t *testing.T) {
	fixedHistoryTime(t)
	cfg, lib, out := restoreSetup(t)
	if err := Remove(cfg, fsops.New(false), removePatterns(t, "Queen")); err != nil {
		t.Fatal(err)
	}
	orig, removed := filepath.Join(lib, "Q", "Queen - Rock"), filepath.Join(out, SectionRemoved, "Q", "Queen - Rock")
	wantHistory(t, removed, songmeta.Event{Action: "remove", From: orig, To: removed, Source: "library"})

	testutil.WriteFile(t, filepath.Join(out, SectionExtraFiles, "A", "ABBA - SOS", "notes.txt"), "x")
	ops := fsops.New(false)
	refs := []RestoreRef{{SectionRemoved, "Q/Queen - Rock"}, {SectionExtraFiles, "A/ABBA - SOS/notes.txt"}}
	if err := Restore(cfg, ops, refs, RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if st := ops.Stats(); st.Moved != 2 || st.Failed != 0 {
		t.Fatalf("stats = %+v", st)
	}
	wantHistory(t, orig,
		songmeta.Event{Action: "remove", From: orig, To: removed, Source: "library"},
		songmeta.Event{Action: "restore", From: removed, To: orig})
	if testutil.Exists(songmeta.Path(filepath.Join(lib, "A", "ABBA - SOS"))) {
		t.Error("restoring a file wrote a history into its folder")
	}
}
