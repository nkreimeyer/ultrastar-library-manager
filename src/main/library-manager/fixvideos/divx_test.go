package fixvideos

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nkreimeyer/library-manager/fsops"
	"github.com/nkreimeyer/library-manager/internal/testutil"
)

// ffmpeg cannot pick a muxer for ".divx" (an AVI): the output gets "-f avi", right before
// the output path; other extensions get none.
func TestBuildFFmpegArgsOutputFormat(t *testing.T) {
	args := buildFFmpegArgs("/s/v.divx", "/s/.v.tmp.DivX", encodePlan{removeAudio: true})
	if !slices.Equal(args[len(args)-4:], []string{"-f", "avi", "-y", "/s/.v.tmp.DivX"}) {
		t.Errorf("args = %v, want -f avi before -y and the output", args)
	}
	for _, out := range []string{"/s/.v.tmp.mp4", "/s/.v.tmp.ts", "/s/.v.tmp.avi"} {
		if args := buildFFmpegArgs("/s/v.avi", out, encodePlan{reEncode: true}); slices.Contains(args, "-f") {
			t.Errorf("%s: unexpected -f in %v", out, args)
		}
	}
}

// A DivX video named .divx is converted to H.264 .mp4 like any AVI, and the txt follows.
func TestDivXIsConverted(t *testing.T) {
	testutil.RequireFFmpeg(t)
	cfg, songDir, _ := newLibrary(t, false)
	song := filepath.Join(songDir, "A - DivX")
	video := filepath.Join(song, "video.divx")
	testutil.WriteFile(t, filepath.Join(song, "song.txt"), "#TITLE:DivX\n#ARTIST:A\n#MP3:video.divx\n#VIDEO:video.divx\n")
	makeMedia(t, video, "-c:v", "mpeg4", "-q:v", "1", "-c:a", "mp3", "-f", "avi")

	ops := fsops.New(false)
	if err := Run(cfg, ops); err != nil {
		t.Fatal(err)
	}
	if st := ops.Stats(); st.Failed != 0 {
		t.Fatalf("stats = %+v, want no failure", st)
	}
	if !testutil.Exists(filepath.Join(song, "video.mp4")) || testutil.Exists(video) {
		t.Fatalf("video.divx was not converted: %v", testutil.DirNames(t, song))
	}
	if txt := testutil.ReadFile(t, filepath.Join(song, "song.txt")); !strings.Contains(txt, "#VIDEO:video.mp4") {
		t.Errorf("txt does not name the new video:\n%s", txt)
	}
}

// An H.264 .divx whose audio is not needed (the song has its own) keeps its container:
// the audio is stripped by a stream copy written as AVI.
func TestDivXStreamCopyKeepsContainer(t *testing.T) {
	testutil.RequireFFmpeg(t)
	cfg, songDir, _ := newLibrary(t, false)
	song := filepath.Join(songDir, "A - DivX")
	video := filepath.Join(song, "video.divx")
	testutil.WriteFile(t, filepath.Join(song, "song.txt"), "#TITLE:DivX\n#ARTIST:A\n#MP3:song.mp3\n#VIDEO:video.divx\n")
	testutil.WriteFile(t, filepath.Join(song, "song.mp3"), "not checked")
	makeMedia(t, video, "-c:v", "libx264", "-crf", "35", "-c:a", "mp3", "-f", "avi")

	ops := fsops.New(false)
	if err := Run(cfg, ops); err != nil {
		t.Fatal(err)
	}
	if st := ops.Stats(); st.Failed != 0 || st.Replaced != 1 {
		t.Fatalf("stats = %+v, want one replacement and no failure", st)
	}
	if got := probeStreams(t, video); !slices.Equal(got, []string{"video:h264"}) {
		t.Errorf("streams = %v, want only the H.264 video", got)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=format_name", "-of", "csv=p=0", video).Output()
	if err != nil || strings.TrimSpace(string(out)) != "avi" {
		t.Errorf("container = %q, %v; want avi", out, err)
	}
}
