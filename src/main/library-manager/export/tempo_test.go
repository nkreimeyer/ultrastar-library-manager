package export

import (
	"bytes"
	"context"
	"encoding/csv"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nkreimeyer/library-manager/fsops"
	"github.com/nkreimeyer/library-manager/internal/testutil"
	"github.com/nkreimeyer/library-manager/mediacache"
	"github.com/nkreimeyer/library-manager/songmeta"
)

func TestMainAudio(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"song.mp3", "Song.ogg", "vocals.mp3"} {
		testutil.WriteFile(t, filepath.Join(dir, f), "x")
	}
	for _, c := range []struct{ tags, want string }{
		{"#MP3:song.mp3\n", "song.mp3"},
		{"#MP3:SONG.MP3\n", "song.mp3"},                  // case ignored
		{"#MP3:song.mp3\n#AUDIO:song.ogg\n", "Song.ogg"}, // #AUDIO first
		{"#AUDIO: \n#MP3:song.mp3\n", "song.mp3"},        // an empty #AUDIO is none
		{"#MP3:vocals.mp3\n#VOCALS:vocals.mp3\n", ""},    // a stem is no main audio
		{"#MP3:gone.mp3\n", ""},
		{"#TITLE:x\n", ""},
	} {
		got := mainAudio(dir, parse(t, c.tags))
		want := ""
		if c.want != "" {
			want = filepath.Join(dir, c.want)
		}
		if got != want {
			t.Errorf("%q: %q, want %q", c.tags, got, want)
		}
	}
}

func TestFormatTempo(t *testing.T) {
	for _, c := range []struct {
		bpm     float64
		snapped bool
		want    string
	}{
		{134.01, true, "134.01"}, {96.02, true, "96.02"}, {86.9625, true, "86.96"}, {141, true, "141"},
		{152.04, false, "152"}, {149.82, false, "150"},
	} {
		if got := formatTempo(c.bpm, c.snapped); got != c.want {
			t.Errorf("formatTempo(%g, %v) = %q, want %q", c.bpm, c.snapped, got, c.want)
		}
	}
}

// clickSong writes a song whose audio is a click track at bpm (or the given junk) and whose
// chart has #BPM chartBPM.
func clickSong(t *testing.T, lib, name string, bpm float64, chartBPM string) string {
	t.Helper()
	dir := filepath.Join(lib, name)
	wav := filepath.Join(dir, "song.wav")
	period := strconv.FormatFloat(60/bpm, 'f', -1, 64)
	expr := "if(lt(mod(t," + period + "),0.02),0.8*sin(2*PI*1000*t)*exp(-200*mod(t," + period + ")),0)"
	testutil.GenerateMediaAt(t, wav, "-f", "lavfi", "-i", "aevalsrc=exprs='"+expr+"':s=44100:d=20", "-c:a", "pcm_s16le")
	testutil.WriteFile(t, filepath.Join(dir, "song.txt"), "#ARTIST:"+name+"\n#TITLE:T\n#MP3:song.wav\n"+
		strings.Replace(testutil.NotesTxt(name), "#BPM:300", "#BPM:"+chartBPM, 1))
	return wav
}

func readCSV(t *testing.T, path string) map[string][]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	byArtist := map[string][]string{}
	for _, r := range rows[1:] {
		byArtist[r[0]] = r
	}
	return byArtist
}

// With Tempo, each song gets the tempo of its audio: #BPM / k where that fits, else the
// measured value; a song without audio or with audio ffmpeg cannot read gets none, which
// is no failed operation. The measurements go into the cache.
func TestRunTempo(t *testing.T) {
	testutil.RequireFFmpeg(t)
	lib := t.TempDir()
	snapped := clickSong(t, lib, "Snapped", 120.5, "241,8") // 241.8/2 = 120.9: within 3 %
	uneven := clickSong(t, lib, "Uneven", 100, "333")
	writeSong(t, lib, "Silent", "NoAudio", "T")
	broken := filepath.Join(lib, "Broken")
	testutil.WriteFile(t, filepath.Join(broken, "song.mp3"), "this is not audio")
	testutil.WriteFile(t, filepath.Join(broken, "song.txt"), "#ARTIST:Broken\n#TITLE:T\n#MP3:song.mp3\n"+testutil.NotesTxt("broken"))
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{snapped, uneven, filepath.Join(broken, "song.mp3")} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	cache := mediacache.Open(context.Background(), lib)
	ops := fsops.New(true)
	out := filepath.Join(t.TempDir(), FileName)
	if n, err := Run(ops, lib, out, false, Options{Tempo: true, Cache: cache}); err != nil || n != 4 {
		t.Fatalf("Run = %d, %v", n, err)
	}
	if f := ops.Stats().Failed; f != 0 {
		t.Errorf("%d failed operations", f)
	}
	rows := readCSV(t, out)
	for artist, want := range map[string]string{"Snapped": "120.9", "Uneven": "100", "NoAudio": "", "Broken": ""} {
		if got := rows[artist][5]; got != want {
			t.Errorf("%s: tempo %q, want %q", artist, got, want)
		}
	}
	if st := cache.Stats(); st.Stored != 3 {
		t.Errorf("stored %d measurements, want 3", st.Stored)
	}
	// The dry-run ops only planned the songs' tempo records.
	if w := ops.Stats().Written; w != 2 || testutil.Exists(songmeta.Path(filepath.Dir(snapped))) {
		t.Errorf("dry run: %d planned writes, want 2, and no file", w)
	}

	// A real ops keeps the tempo of the songs that have one, and only once.
	for i, want := range []int64{2, 0} {
		ops = fsops.New(false)
		if _, err := Run(ops, lib, out, false, Options{Tempo: true, Cache: cache}); err != nil {
			t.Fatal(err)
		}
		if w := ops.Stats().Written; w != want {
			t.Errorf("run %d: wrote %d metadata files, want %d", i+1, w, want)
		}
	}
	m, err := songmeta.Read(nil, filepath.Dir(snapped))
	if err != nil || m.Tempo == nil || !m.Tempo.Snapped || math.Abs(m.Tempo.BPM-120.9) > 1e-9 || m.Tempo.Audio != "song.wav" ||
		math.Abs(m.Tempo.Estimate-120.5) > 1.5 || m.Tempo.Confidence <= 0 || m.Tempo.Measured == "" {
		t.Errorf("Snapped: %+v, %v", m.Tempo, err)
	}
	if m, _ := songmeta.Read(nil, filepath.Dir(uneven)); m.Tempo == nil || m.Tempo.Snapped || math.Abs(m.Tempo.BPM-100) > 1.5 {
		t.Errorf("Uneven: %+v", m.Tempo)
	}
	if testutil.Exists(songmeta.Path(broken)) {
		t.Error("a song without a tempo got a record")
	}
}

// Without ffmpeg an export with Tempo fails before reading anything; without Tempo it
// needs no ffmpeg.
func TestRunTempoNeedsFFmpeg(t *testing.T) {
	lib := t.TempDir()
	writeSong(t, lib, "A", "A", "One")
	testutil.FakeTools(t, map[string]string{})
	out := filepath.Join(t.TempDir(), FileName)
	if _, err := Run(fsops.New(true), lib, out, false, Options{Tempo: true}); err == nil {
		t.Error("no error without ffmpeg")
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the file was written")
	}
	if _, err := Run(fsops.New(true), lib, out, false, Options{}); err != nil {
		t.Errorf("without Tempo: %v", err)
	}
}

// ffmpeg killed while measuring says nothing about the file: a failed operation.
func TestRunTempoToolFailure(t *testing.T) {
	testutil.RequireFFmpeg(t)
	lib := t.TempDir()
	clickSong(t, lib, "A", 120, "240")
	real := testutil.RequireTool(t, "ffmpeg")
	testutil.FakeTools(t, map[string]string{"ffmpeg": "#!/bin/sh\nif [ \"$1\" = -version ]; then exec " + real + " -version; fi\nkill -9 $$\n"})
	ops := fsops.New(true)
	out := filepath.Join(t.TempDir(), FileName)
	if _, err := Run(ops, lib, out, false, Options{Tempo: true}); err != nil {
		t.Fatal(err)
	}
	if ops.Stats().Failed != 1 {
		t.Errorf("%d failed operations, want 1", ops.Stats().Failed)
	}
	if got := readCSV(t, out)["A"][5]; got != "" {
		t.Errorf("tempo %q", got)
	}
}
