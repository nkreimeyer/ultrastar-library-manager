package tempo

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/nkreimeyer/library-manager/internal/testutil"
	"github.com/nkreimeyer/library-manager/mediacache"
)

// clickTrack writes a WAV of sec seconds with a click on every beat of bpm.
func clickTrack(t *testing.T, path string, bpm float64, sec int) {
	t.Helper()
	period := 60 / bpm
	expr := "if(lt(mod(t," + ftoa(period) + "),0.02),0.8*sin(2*PI*1000*t)*exp(-200*mod(t," + ftoa(period) + ")),0)"
	testutil.FFmpeg(t, "-f", "lavfi", "-i", "aevalsrc=exprs='"+expr+"':s=44100:d="+itoa(sec), "-c:a", "pcm_s16le", path)
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
func itoa(i int) string     { return strconv.Itoa(i) }

// age sets the mtime of path to an hour ago: the cache stores nothing for a file changed
// within mediacache.RacyWindow.
func age(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestMeasureClickTrack(t *testing.T) {
	testutil.RequireFFmpeg(t)
	dir := t.TempDir()
	wav := filepath.Join(dir, "song.wav")
	clickTrack(t, wav, 112, 30)
	r, err := Measure(context.Background(), nil, wav)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(r.BPM/112-1) > 0.01 {
		t.Errorf("got %+v, want 112 BPM", r)
	}
}

// A result and a failure about the file are cached; a later Measure of the unchanged file
// does not decode again (ffmpeg then fails on everything).
func TestMeasureCache(t *testing.T) {
	testutil.RequireFFmpeg(t)
	dir := t.TempDir()
	wav := filepath.Join(dir, "song.wav")
	clickTrack(t, wav, 140, 20)
	bad := filepath.Join(dir, "bad.mp3")
	testutil.WriteFile(t, bad, "this is not audio")
	age(t, wav)
	age(t, bad)

	cache := mediacache.Open(context.Background(), dir)
	if cache == nil {
		t.Fatal("no cache")
	}
	first, err := Measure(context.Background(), cache, wav)
	if err != nil || math.Abs(first.BPM/140-1) > 0.01 {
		t.Fatalf("first: %+v, %v", first, err)
	}
	var fe *FileError
	if _, err := Measure(context.Background(), cache, bad); !errors.As(err, &fe) {
		t.Fatalf("bad file: %v, want a *FileError", err)
	}
	if st := cache.Stats(); st.Stored != 2 {
		t.Fatalf("stored %d results, want 2", st.Stored)
	}

	testutil.FakeTools(t, map[string]string{"ffmpeg": "#!/bin/sh\nexit 1\n"})
	again, err := Measure(context.Background(), cache, wav)
	if err != nil || again != first {
		t.Errorf("cached: %+v, %v; want %+v", again, err, first)
	}
	if _, err := Measure(context.Background(), cache, bad); !errors.As(err, &fe) || fe.Msg == "" {
		t.Errorf("cached failure: %v", err)
	}
	if st := cache.Stats(); st.Hits != 2 {
		t.Errorf("%d hits, want 2", st.Hits)
	}
}

// A failure that says nothing about the file (ffmpeg killed by a signal) is no *FileError
// and is not cached; a stopped context returns its error.
func TestMeasureNotAboutTheFile(t *testing.T) {
	testutil.RequireFFmpeg(t)
	dir := t.TempDir()
	wav := filepath.Join(dir, "song.wav")
	clickTrack(t, wav, 100, 12)
	age(t, wav)
	cache := mediacache.Open(context.Background(), dir)

	testutil.FakeTools(t, map[string]string{"ffmpeg": "#!/bin/sh\nkill -9 $$\n"})
	_, err := Measure(context.Background(), cache, wav)
	var fe *FileError
	if err == nil || errors.As(err, &fe) {
		t.Errorf("killed ffmpeg: %v, want a plain error", err)
	}
	if st := cache.Stats(); st.Stored != 0 {
		t.Errorf("stored %d", st.Stored)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Measure(ctx, cache, wav); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// ffmpeg exits 0 after a read error with what it read: that is an error, never a tempo.
func TestDecodeReadError(t *testing.T) {
	testutil.FakeTools(t, map[string]string{"ffmpeg": "#!/bin/sh\necho 'Error reading file: Input/output error' >&2\nexit 0\n"})
	if _, _, err := Decode(context.Background(), "/nowhere/song.mp3"); err == nil {
		t.Error("a read error gave no error")
	}
}

func TestSamplesOf(t *testing.T) {
	b := []byte{0, 0, 0x80, 0x3f, 0, 0, 0xc0, 0x7f, 0, 0, 0x80, 0x7f, 1}
	got := samplesOf(b) // 1.0, NaN, +Inf, a cut-off byte
	if len(got) != 3 || got[0] != 1 || got[1] != 0 || got[2] != 0 {
		t.Errorf("got %v", got)
	}
}
