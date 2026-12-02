package fixaudio

import (
	"bytes"
	"context"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	log "github.com/sirupsen/logrus"

	"github.com/nkreimeyer/library-manager/fsops"
	"github.com/nkreimeyer/library-manager/internal/testutil"
	"github.com/nkreimeyer/library-manager/journal"
	"github.com/nkreimeyer/library-manager/mediacache"
	"github.com/nkreimeyer/library-manager/mediatools"
)

// An mp3 whose ID3 cover says "image/png" but holds a JPEG (ffprobe: png, 0x0) is
// normalized: the cover is read as JPEG, copied unchanged and labelled as what it is.
func TestMislabelledCoverIsKept(t *testing.T) {
	testutil.RequireFFmpeg(t)
	cfg, ops := newLibrary(t, false)
	dir := addSong(t, cfg, "Artist - Cover", "song.mp3")
	audio := filepath.Join(dir, "song.mp3")
	audioWithCover(t, audio, "-af", "volume=-20dB", "-c:a", "libmp3lame", "-b:a", "192k", "-id3v2_version", "3")
	raw := readFile(t, audio)
	// APIC: mime "\0", picture type (0), description "\0". The empty description becomes
	// "a", so the frame keeps its length.
	old := []byte("image/jpeg\x00\x00\x00")
	if bytes.Count(raw, old) != 1 {
		t.Fatalf("fixture: APIC frame with %q not found once", old)
	}
	testutil.WriteFile(t, audio, string(bytes.Replace(raw, old, []byte("image/png\x00\x00a\x00"), 1)))
	if got := ffprobeValue(t, audio, "-select_streams", "v", "-show_entries", "stream=codec_name,width"); got != "png\n0" {
		t.Fatalf("fixture: cover = %q, want png of unknown width", got)
	}
	jpeg := coverBytes(t, raw)

	run(t, cfg, ops)

	if f := ops.Stats().Failed; f != 0 {
		t.Fatalf("Failed = %d, want 0", f)
	}
	assertPeakNear(t, audio, targetPeakDB)
	if got := ffprobeValue(t, audio, "-select_streams", "v", "-show_entries", "stream=codec_name,width:stream_disposition=attached_pic"); got != "mjpeg\n16\n1" {
		t.Errorf("cover stream = %q, want a 16 px mjpeg attached_pic", got)
	}
	if !bytes.Contains(readFile(t, audio), jpeg) {
		t.Error("the cover's JPEG data was not copied unchanged")
	}
}

// coverBytes returns the JPEG data of the (only) cover in raw: from its SOI to its EOI.
func coverBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	start := bytes.Index(raw, []byte{0xFF, 0xD8, 0xFF})
	end := bytes.Index(raw[max(start, 0):], []byte{0xFF, 0xD9})
	if start < 0 || end < 0 {
		t.Fatal("fixture: no JPEG in the file")
	}
	return raw[start : start+end+2]
}

func TestCoverDecoders(t *testing.T) {
	pic := func(codec string, width int) mediatools.Stream {
		s := mediatools.Stream{CodecType: "video", CodecName: codec, Width: width}
		s.Disposition.AttachedPic = 1
		return s
	}
	audio := mediatools.Stream{CodecType: "audio", CodecName: "mp3"}
	video := mediatools.Stream{CodecType: "video", CodecName: "png"} // no attached picture
	tests := []struct {
		name    string
		streams []mediatools.Stream
		want    []coverDecoder
	}{
		{"png that is no png", []mediatools.Stream{audio, pic("png", 0)}, []coverDecoder{{0, "mjpeg"}}},
		{"mjpeg that is no jpeg", []mediatools.Stream{audio, pic("mjpeg", 0)}, []coverDecoder{{0, "png"}}},
		{"readable cover", []mediatools.Stream{audio, pic("mjpeg", 300)}, nil},
		{"other codec", []mediatools.Stream{audio, pic("gif", 0)}, nil},
		{"no attached picture", []mediatools.Stream{audio, video}, nil},
		// N counts video streams only.
		{"second cover", []mediatools.Stream{audio, pic("mjpeg", 300), audio, pic("png", 0)}, []coverDecoder{{1, "mjpeg"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coverDecoders(mediatools.ProbeInfo{Streams: tt.streams}); !slices.Equal(got, tt.want) {
				t.Errorf("coverDecoders = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEncodeArgsCoverDecoders(t *testing.T) {
	info := audioInfo{Codec: "mp3", Channels: 2, Bitrate: 192000, CoverDecoders: []coverDecoder{{0, "mjpeg"}, {2, "png"}}}
	args := encodeArgs("/s/a/song.mp3", "/s/a/.tmp", info, nil)
	want := []string{"-nostdin", "-hide_banner", "-v", "error", "-y", "-c:v:0", "mjpeg", "-c:v:2", "png", "-i", "/s/a/song.mp3", "-map", "0:a:0", "-map", "0:v?"}
	if !slices.Equal(args[:len(want)], want) {
		t.Errorf("args = %v, want them to start with %v", args, want)
	}
	// A container whose cover is not copied gets no decoder for it.
	if args := encodeArgs("/s/a/song.ogg", "/s/a/.tmp", info, nil); slices.Contains(args, "-c:v:0") {
		t.Errorf("decoder override for a format without covers: %v", args)
	}
}

// ffmpeg prints one result per filter graph; damaged frames make it build a new one.
func TestParsePeakLevelSeveralGraphs(t *testing.T) {
	out := "Peak level dB: -18.5\nPeak level dB: 69.8\nPeak level dB: -61.9\n"
	if got, err := parsePeakLevel(out); err != nil || got != 69.8 {
		t.Errorf("parsePeakLevel = %v, %v; want the highest, 69.8", got, err)
	}
	if got, _ := parsePeakLevel("Peak level dB: -inf\nPeak level dB: -20\n"); got != -20 {
		t.Errorf("silence then sound = %v, want -20", got)
	}
	if got, _ := parsePeakLevel("Peak level dB: -20\nPeak level dB: nan\nPeak level dB: -10\n"); !math.IsNaN(got) {
		t.Errorf("a NaN result = %v, want NaN", got)
	}
	if _, err := parsePeakLevel("Peak level dB: -20\nPeak level dB: x\n"); err == nil {
		t.Error("an unparseable result after a good one is no error")
	}
}

// A decoded peak far above full scale with decoder errors comes from damaged frames: the
// file is left as it is, with a warning, and it is no failure. Without decoder errors the
// peak is real (formats that store floats can exceed full scale) and normalized.
func TestDamagedFramesPeakIsLeftAlone(t *testing.T) {
	const damage = "[mp3float @ 0x1] Error while decoding MPEG audio frame.\n"
	for _, tt := range []struct {
		name, out string
		changed   bool
	}{
		{"damaged, above the limit", damage + "Peak level dB: 6.5", false},
		{"damaged, at the limit", damage + "Peak level dB: 6.0", true},
		{"undamaged, far above", "Peak level dB: 30.0", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fakeAudioTools(t, stereoMP3JSON, tt.out, 0)
			hook := testutil.CaptureLogsAt(t, log.InfoLevel)
			p, dir := newTestProcessor(t, true)
			p.processFile(dir, "song.mp3", false)
			st := p.ops.Stats()
			if st.Failed != 0 || (st.Replaced == 1) != tt.changed {
				t.Errorf("stats = %+v, want changed %v and no failure", st, tt.changed)
			}
			warned := false
			for _, e := range hook.AllEntries() {
				warned = warned || (e.Level == log.WarnLevel && strings.Contains(e.Message, "damaged frames"))
			}
			if warned == tt.changed {
				t.Errorf("warning logged = %v, want %v", warned, !tt.changed)
			}
		})
	}
}

func TestDecoderDamage(t *testing.T) {
	for _, tt := range []struct {
		out  string
		want bool
	}{
		{"[mp3float @ 0x1] Error while decoding MPEG audio frame.", true},
		{"[mp3float @ 0x1] Header missing", true},
		{"[mp3float @ 0x1] invalid new backstep -1", true},
		{"[aist#0:0/mp3 @ 0x1] [dec:mp3float @ 0x2] Error submitting packet to decoder: Invalid data found when processing input", true},
		{"Input #0, mp3, from 'x.mp3':\n  Metadata:\n    title           : Header missing", false},
		{"[png @ 0x1] Invalid PNG signature 0xFFD8FFE000104A46.\nPeak level dB: -3.0", false},
		{"", false},
	} {
		if got := decoderDamage(tt.out); got != tt.want {
			t.Errorf("decoderDamage(%q) = %v, want %v", tt.out, got, tt.want)
		}
	}
}

// A cached measurement keeps its damage flag: a later run does not normalize the file from
// the damaged peak.
func TestCachedPeakKeepsDamage(t *testing.T) {
	fakeAudioTools(t, stereoMP3JSON, "Header missing\nPeak level dB: 40.0", 0)
	dir := t.TempDir()
	path := filepath.Join(dir, "song.mp3")
	testutil.WriteFile(t, path, "x")
	age(t, path)
	cache := mediacache.Open(context.Background(), dir)
	if cache == nil {
		t.Fatal("no cache")
	}
	if _, _, damaged, err := cachedPeak(cache, path, false); err != nil || !damaged {
		t.Fatalf("measured: damaged = %v, err = %v; want damaged", damaged, err)
	}
	fakeAudioTools(t, stereoMP3JSON, "Peak level dB: -20.0", 0) // a measurement now would differ
	peak, _, damaged, err := cachedPeak(cache, path, false)
	if err != nil || !damaged || peak != 40 || cache.Stats().Hits != 1 {
		t.Errorf("cached: peak %v, damaged %v, err %v, hits %d; want 40, true, nil, 1", peak, damaged, err, cache.Stats().Hits)
	}
}

// An .mp3 holding MPEG Layer II audio is converted to MP3 at the highest bitrate, with
// the marker tag and the cover, as an ordinary mp3.
func TestEncodeArgsRawMP2(t *testing.T) {
	info := audioInfo{Codec: "mp2", Channels: 2, Bitrate: 256000}
	args := encodeArgs("/s/a/song.mp3", "/s/a/.tmp", info, nil)
	for _, seq := range [][]string{{"-c:a", "libmp3lame"}, {"-b:a", "320000"}, {"-map", "0:v?"}, {"-metadata", normalizedTag + "=-3.0dB"}} {
		if !containsSeq(args, seq) {
			t.Errorf("missing %v in %v", seq, args)
		}
	}
	// An .mp2 file keeps its MP2 audio and bitrate.
	args = encodeArgs("/s/a/song.mp2", "/s/a/.tmp", info, nil)
	if !containsSeq(args, []string{"-c:a", "mp2"}) || !containsSeq(args, []string{"-b:a", "256000"}) {
		t.Errorf(".mp2: args = %v, want mp2 at 256000", args)
	}
}

// An .mp3 that holds MP2 audio is converted to MP3: when it is too quiet, with the gain;
// when its volume is right, or an earlier run normalized it as MP2 (journaled), without.
// A second run leaves the result alone.
func TestMP2InMP3IsConvertedOnce(t *testing.T) {
	testutil.RequireFFmpeg(t)
	for _, tt := range []struct {
		name      string
		volume    string
		journaled bool
		normalize bool // to targetPeakDB; else the peak stays
	}{
		{"quiet", "-20dB", false, true},
		{"right volume", "18dB", false, true}, // the sine and the mp2 encode end up at -21 dBFS
		{"normalized as MP2 before", "-20dB", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, ops := newLibrary(t, false)
			dir := addSong(t, cfg, "Artist - Layer II", "song.mp3")
			audio := filepath.Join(dir, "song.mp3")
			testutil.FFmpeg(t, "-f", "lavfi", "-i", "sine=f=440:d=2", "-af", "volume="+tt.volume, "-ac", "2",
				"-c:a", "mp2", "-b:a", "256k", "-f", "mp2", audio)
			want, err := measurePeak(audio, false)
			if err != nil {
				t.Fatal(err)
			}
			if tt.volume == "18dB" && math.Abs(want-targetPeakDB) > peakToleranceDB {
				t.Fatalf("fixture peak %.2f, want one that needs no gain", want)
			}
			if tt.normalize {
				want = targetPeakDB
			}
			if tt.journaled {
				j, err := journal.Open(cfg.JournalPath())
				if err != nil {
					t.Fatal(err)
				}
				if err := j.Add(journalKind, audio); err != nil {
					t.Fatal(err)
				}
				if err := j.Save(fsops.New(false)); err != nil {
					t.Fatal(err)
				}
			}

			run(t, cfg, ops)
			if st := ops.Stats(); st.Replaced != 1 || st.Failed != 0 {
				t.Fatalf("stats = %+v, want one replacement and no failure", st)
			}
			info := probe(t, audio)
			if info.Codec != "mp3" || info.Bitrate != 320000 || !info.Normalized {
				t.Errorf("result = %+v, want a tagged 320 kbit/s mp3", info)
			}
			if peak, err := measurePeak(audio, false); err != nil || math.Abs(peak-want) > 0.5 {
				t.Errorf("peak = %.2f, %v; want about %.1f", peak, err, want)
			}
			again := fsops.New(false)
			run(t, cfg, again)
			if got := again.Stats().Replaced; got != 0 {
				t.Errorf("second run replaced %d files, want 0", got)
			}
		})
	}
}
