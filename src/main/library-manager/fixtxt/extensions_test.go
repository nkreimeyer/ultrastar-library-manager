package fixtxt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nkreimeyer/library-manager/cleanup"
	"github.com/nkreimeyer/library-manager/fsops"
	"github.com/nkreimeyer/library-manager/internal/testutil"
)

const (
	pngData = "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x00\x10\x00\x00\x00\x10\x08\x02\x00\x00\x00"
	mkvData = "\x1A\x45\xDF\xA3\x01\x00\x00\x00\x00\x00\x00\x1F\x42\x86\x81\x01\x42\x82\x88matroska"
)

// extensionSong writes a song whose cover is a PNG named .jpg and whose video is a
// Matroska file named .mp4, and returns its folder.
func extensionSong(t *testing.T, lib string, header ...string) string {
	t.Helper()
	dir := filepath.Join(lib, "Artist - Song")
	files := map[string]string{
		"song.txt":   songTxt(append([]string{"#MP3:song.mp3", "#COVER:cover.jpg", "#VIDEO:video.mp4"}, header...)...),
		"song.mp3":   "\xFF\xFB\x90\x64 audio",
		"cover.jpg":  pngData,
		"video.mp4":  mkvData,
		"extra.jpeg": pngData, // not referenced: cleanup's business, not renamed
	}
	testutil.WriteFiles(t, dir, files)
	return dir
}

func readTxt(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "song.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Referenced files whose extension does not fit their content are renamed, and the txt
// follows; an unreferenced one is left for cleanup.
func TestRunFixesWrongExtensions(t *testing.T) {
	cfg := newLibrary(t, false)
	dir := extensionSong(t, cfg.SongDir)

	ops := run(t, cfg)

	for _, name := range []string{"cover.png", "video.mkv", "extra.jpeg", "song.mp3"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"cover.jpg", "video.mp4"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s still there: %v", name, err)
		}
	}
	txt := readTxt(t, dir)
	if !strings.Contains(txt, "#COVER:cover.png\n") || !strings.Contains(txt, "#VIDEO:video.mkv\n") {
		t.Errorf("txt does not follow the renames:\n%s", txt)
	}
	if st := ops.Stats(); st.Moved != 2 || st.Failed != 0 {
		t.Errorf("stats = %+v, want 2 renames", st)
	}

	// A second run changes nothing.
	again := run(t, cfg)
	if st := again.Stats(); st.Moved != 0 || st.Written != 0 {
		t.Errorf("second run: stats = %+v, want nothing", st)
	}
}

// With Extensions off nothing is renamed.
func TestRunExtensionsOff(t *testing.T) {
	cfg := newLibrary(t, false)
	dir := extensionSong(t, cfg.SongDir)
	before := testutil.Snapshot(t, dir)
	opts := DefaultOptions()
	opts.Extensions = false
	ops := fsops.New(false)
	if err := RunWith(cfg, ops, opts); err != nil {
		t.Fatal(err)
	}
	if after := testutil.Snapshot(t, dir); after != before {
		t.Errorf("folder changed:\n%s\n%s", before, after)
	}
}

// A dry run plans the renames (fixtxt and cleanup together plan what a real run does)
// and leaves the library as it is.
func TestExtensionsDryRunMatchesRealRun(t *testing.T) {
	plan := func(dry bool) (fsops.Stats, []string) {
		cfg := newLibrary(t, dry)
		dir := extensionSong(t, cfg.SongDir)
		// An older second song txt naming the same files: moved to extra-files/ first, so
		// it must not keep the files from being renamed (also not in the dry run).
		old := filepath.Join(dir, "old.txt")
		testutil.WriteFile(t, old, songTxt("#MP3:song.mp3", "#COVER:cover.jpg"))
		past := time.Now().Add(-time.Hour)
		if err := os.Chtimes(old, past, past); err != nil {
			t.Fatal(err)
		}
		before := testutil.Snapshot(t, cfg.SongDir)
		ops := fsops.New(dry)
		if err := Run(cfg, ops); err != nil {
			t.Fatal(err)
		}
		if err := cleanup.Run(cfg, ops); err != nil {
			t.Fatal(err)
		}
		if dry && testutil.Snapshot(t, cfg.SongDir) != before {
			t.Error("dry run changed the library")
		}
		var moves []string
		for _, m := range ops.PlannedMoves() {
			rel := func(p string) string {
				r, _ := filepath.Rel(cfg.SongDir, p)
				if strings.HasPrefix(r, "..") {
					r, _ = filepath.Rel(cfg.OutDir, p)
					r = "<out>/" + r
				}
				return r
			}
			moves = append(moves, rel(m.Src)+" -> "+rel(m.Dst))
		}
		return ops.Stats(), moves
	}
	dryStats, dryMoves := plan(true)
	realStats, _ := plan(false)
	if dryStats != realStats {
		t.Errorf("dry run %+v, real run %+v", dryStats, realStats)
	}
	if len(dryMoves) != 4 { // old.txt, two renames, and cleanup's move of extra.jpeg
		t.Errorf("planned moves = %q", dryMoves)
	}
}

// A rename is skipped when the new name is taken (in any case), when another txt of the
// folder names the file, or when the file is a symbolic link.
func TestExtensionRenameSkipped(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{"name taken", func(t *testing.T, dir string) {
			testutil.WriteFile(t, filepath.Join(dir, "cover.PNG"), pngData)
		}},
		{"another txt names it", func(t *testing.T, dir string) {
			testutil.WriteFile(t, filepath.Join(dir, "notes.txt"), "the cover is cover.jpg\n")
		}},
		{"symlink", func(t *testing.T, dir string) {
			real := filepath.Join(t.TempDir(), "real.jpg")
			testutil.WriteFile(t, real, pngData)
			os.Remove(filepath.Join(dir, "cover.jpg"))
			if err := os.Symlink(real, filepath.Join(dir, "cover.jpg")); err != nil {
				t.Skip(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newLibrary(t, false)
			dir := filepath.Join(cfg.SongDir, "Artist - Song")
			testutil.WriteFiles(t, dir, map[string]string{
				"song.txt": songTxt("#MP3:song.mp3", "#COVER:cover.jpg"), "song.mp3": "x", "cover.jpg": pngData,
			})
			tt.setup(t, dir)
			opts := DefaultOptions()
			opts.DuplicateTxts = false // keep notes.txt
			if err := RunWith(cfg, fsops.New(false), opts); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(dir, "cover.jpg")); err != nil {
				t.Errorf("cover.jpg was renamed: %v", err)
			}
			if txt := readTxt(t, dir); !strings.Contains(txt, "#COVER:cover.jpg\n") {
				t.Errorf("txt changed its #COVER:\n%s", txt)
			}
		})
	}
}

// A txt that cannot be rewritten (an encoding problem) keeps its files as they are.
func TestExtensionNotFixedWithEncodingProblem(t *testing.T) {
	cfg := newLibrary(t, false)
	dir := filepath.Join(cfg.SongDir, "Artist - Song")
	testutil.WriteFiles(t, dir, map[string]string{
		"song.txt": "#TITLE:A\x00B\n#ARTIST:A\n#MP3:song.mp3\n#COVER:cover.jpg\n#BPM:300\n: 0 4 0 La\nE\n", "song.mp3": "x", "cover.jpg": pngData,
	})
	run(t, cfg)
	if _, err := os.Stat(filepath.Join(dir, "cover.jpg")); err != nil {
		t.Errorf("cover.jpg was renamed: %v", err)
	}
}
