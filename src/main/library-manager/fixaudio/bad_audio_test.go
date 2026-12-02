package fixaudio

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	log "github.com/sirupsen/logrus"

	"github.com/nkreimeyer/library-manager/config"
	"github.com/nkreimeyer/library-manager/fsops"
	"github.com/nkreimeyer/library-manager/internal/testutil"
)

func runBadAudio(t *testing.T, cfg config.Config, ops *fsops.Ops, on bool) {
	t.Helper()
	if err := RunWith(cfg, ops, Options{MoveBadAudio: on}); err != nil {
		t.Fatalf("RunWith: %v", err)
	}
}

// With MoveBadAudio, a song whose main audio ffprobe cannot read is moved to invalid/
// (mirroring the library) and is no failure; its other audio is not processed. Without
// it the song stays and the file is a failure.
func TestUnreadableMainAudioIsSetAside(t *testing.T) {
	testutil.RequireFFmpeg(t)
	for _, on := range []bool{true, false} {
		t.Run(map[bool]string{true: "on", false: "off"}[on], func(t *testing.T) {
			cfg, ops := newLibrary(t, false)
			dir := addSong(t, cfg, "A/Artist - Broken", "z.mp3")
			testutil.WriteFile(t, filepath.Join(dir, "z.mp3"), "this is not audio")
			other := filepath.Join(dir, "a.mp3") // sorts first, but the main audio goes first
			quietMP3(t, other, "1")
			before := readFile(t, other)

			hook := testutil.CaptureLogsAt(t, log.InfoLevel)
			runBadAudio(t, cfg, ops, on)

			summary := false
			for _, e := range hook.AllEntries() {
				if strings.Contains(e.Message, "song(s) with unusable audio set aside in ") {
					summary = true
					if !strings.HasPrefix(e.Message, "1 ") {
						t.Errorf("summary = %q, want one song", e.Message)
					}
				}
			}
			if summary != on {
				t.Errorf("summary logged = %v, want %v", summary, on)
			}
			st := ops.Stats()
			moved := filepath.Join(cfg.InvalidDir(), "A", "Artist - Broken")
			if on {
				if st.Failed != 0 || st.Moved != 1 || st.Replaced != 0 {
					t.Errorf("stats = %+v, want one move, nothing else", st)
				}
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Errorf("song folder still in the library: %v", err)
				}
				if !bytes.Equal(readFile(t, filepath.Join(moved, "a.mp3")), before) {
					t.Error("the other audio of a set-aside song was processed")
				}
				return
			}
			if st.Failed != 1 || st.Moved != 0 {
				t.Errorf("stats = %+v, want one failure and no move", st)
			}
			if _, err := os.Stat(moved); !os.IsNotExist(err) {
				t.Errorf("song moved with the option off: %v", err)
			}
		})
	}
}

// Damaged frames in the main audio set the song aside; in another audio file of the song
// they are only logged.
func TestDamagedAudioIsSetAside(t *testing.T) {
	const damaged = "Header missing\nPeak level dB: 40.0"
	for _, tt := range []struct {
		name, mp3 string
		moved     bool
	}{
		{"main audio", "song.mp3", true},
		{"other audio", "main.mp3", false}, // #MP3 names a file that is not there
	} {
		t.Run(tt.name, func(t *testing.T) {
			fakeAudioTools(t, stereoMP3JSON, damaged, 0)
			cfg, ops := newLibrary(t, false)
			dir := addSong(t, cfg, "Artist - Clicks", tt.mp3)
			testutil.WriteFile(t, filepath.Join(dir, "song.mp3"), "x")

			runBadAudio(t, cfg, ops, true)

			if st := ops.Stats(); st.Moved != map[bool]int64{true: 1}[tt.moved] || st.Failed != 0 || st.Replaced != 0 {
				t.Errorf("stats = %+v, want moved %v and nothing else", st, tt.moved)
			}
			_, err := os.Stat(filepath.Join(cfg.InvalidDir(), "Artist - Clicks", "song.mp3"))
			if (err == nil) != tt.moved {
				t.Errorf("in invalid/: %v, want %v", err == nil, tt.moved)
			}
		})
	}
}

// A probe that says nothing about the file (a read error of the file system) never sets a
// song aside: it is a failure, and the song stays.
func TestReadErrorDoesNotSetAside(t *testing.T) {
	testutil.FakeTools(t, map[string]string{
		"ffprobe": "#!/bin/sh\nif [ \"$1\" = -version ]; then echo 'ffprobe version 7.1'; exit 0; fi\necho 'song.mp3: Input/output error' >&2\nexit 1\n",
		"ffmpeg":  "#!/bin/sh\nif [ \"$1\" = -version ]; then echo 'ffmpeg version 7.1'; exit 0; fi\nexit 1\n",
	})
	cfg, ops := newLibrary(t, false)
	dir := addSong(t, cfg, "Artist - NAS", "song.mp3")
	testutil.WriteFile(t, filepath.Join(dir, "song.mp3"), "x")

	runBadAudio(t, cfg, ops, true)

	if st := ops.Stats(); st.Failed != 1 || st.Moved != 0 {
		t.Errorf("stats = %+v, want one failure and no move", st)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("song folder: %v, want it in place", err)
	}
}

// A dry run plans the move and leaves the library as it is.
func TestSetAsideDryRun(t *testing.T) {
	testutil.RequireFFmpeg(t)
	cfg, ops := newLibrary(t, true)
	dir := addSong(t, cfg, "Artist - Broken", "song.mp3")
	testutil.WriteFile(t, filepath.Join(dir, "song.mp3"), "this is not audio")
	before := testutil.Snapshot(t, cfg.SongDir)

	runBadAudio(t, cfg, ops, true)

	if st := ops.Stats(); st.Moved != 1 || st.Failed != 0 {
		t.Errorf("dry run stats = %+v, want one planned move", st)
	}
	if after := testutil.Snapshot(t, cfg.SongDir); after != before {
		t.Errorf("dry run changed the library:\n%s\n%s", before, after)
	}

}

// A file whose probe finds no usable audio stream (an mp3 without a tag that starts
// mid-frame is read as MPEG-PS with a 0-channel stream) sets its song aside, with the reason.
func TestNoUsableAudioStreamIsSetAside(t *testing.T) {
	fakeAudioTools(t, `{"streams":[{"codec_type":"video","codec_name":"h264"},{"codec_type":"audio","codec_name":"mp2","channels":0}],"format":{}}`, "", 0)
	hook := testutil.CaptureLogsAt(t, log.InfoLevel)
	cfg, ops := newLibrary(t, false)
	dir := addSong(t, cfg, "Artist - Silna", "song.mp3")
	testutil.WriteFile(t, filepath.Join(dir, "song.mp3"), "x")

	runBadAudio(t, cfg, ops, true)

	if st := ops.Stats(); st.Moved != 1 || st.Failed != 0 {
		t.Errorf("stats = %+v, want one move and no failure", st)
	}
	want := "Setting aside " + dir + ": its audio song.mp3 has no usable audio stream (unknown channel count)"
	found := false
	for _, e := range hook.AllEntries() {
		found = found || e.Message == want
	}
	if !found {
		t.Errorf("no log %q", want)
	}
}
