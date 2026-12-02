// Package fixaudio downmixes multichannel audio to stereo and peak-normalizes every audio
// file of the library to -3 dB.
//
// Files are re-encoded with the source codec and (for lossy codecs) the source bitrate,
// keeping metadata and, where the container supports it, embedded cover art. The encoder
// writes to a temporary file next to the input. A copy of the original is kept in
// cfg.OriginalsDir() before the temporary file atomically replaces it.
//
// Stems referenced by #VOCALS or #INSTRUMENTAL are never touched: normalizing them
// independently would change their mix balance.
package fixaudio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/nkreimeyer/library-manager/config"
	"github.com/nkreimeyer/library-manager/fsops"
	"github.com/nkreimeyer/library-manager/journal"
	"github.com/nkreimeyer/library-manager/mediacache"
	"github.com/nkreimeyer/library-manager/mediatools"
	"github.com/nkreimeyer/library-manager/utils"
	log "github.com/sirupsen/logrus"
)

const (
	// targetPeakDB is the peak level files are normalized to.
	targetPeakDB = -3.0
	// peakToleranceDB: files whose peak is within this distance of the target are left alone.
	peakToleranceDB = 0.5
	// maxPlausiblePeakDB is the highest decoded peak of a file whose decoder reported
	// damaged frames that is still taken as the file's peak. A lossy decode of a clipped
	// master overshoots 0 dBFS by a few dB; damaged mp3 frames decode to loud clicks of
	// +30 to +70 dBFS, and a gain computed from them would make the song nearly silent.
	// (Formats that store floats can hold more than +6 dBFS on purpose; without decoder
	// errors such a peak is normalized as usual.)
	maxPlausiblePeakDB = 6.0
	// maxLossyBitrate caps the bitrate passed to lossy encoders. The fallback probe
	// (container bitrate) includes overhead such as cover art, and a downmixed 5.1 source
	// does not need its full multichannel bitrate in stereo.
	maxLossyBitrate = 320000
	// maxWorkers caps the number of song folders processed at the same time.
	maxWorkers = 16
	// stereoFilter downmixes to stereo inside the filter graph, so the peak can be measured
	// on exactly the signal that is encoded later (an output "-ac 2" would only be applied
	// after the measurement). rematrix_maxval=1 pins the downmix matrix: by default
	// swresample normalizes it only for integer sample formats, so graphs negotiating
	// different sample formats would produce differently scaled downmixes. It also
	// guarantees the downmix cannot clip.
	stereoFilter = "aresample=ochl=stereo:rematrix_maxval=1"
	// peakFilter measures the true sample peak. It runs on float samples: lossy decoders
	// output float and their peaks can exceed 0 dBFS, which an integer measurement (such
	// as volumedetect, which works on s16) would clamp to 0 dB. The volume filter of the
	// encode works on float as well.
	peakFilter = "aformat=sample_fmts=flt,astats=measure_perchannel=none:measure_overall=Peak_level"
	// journalKind is the media journal entry for files normalized by this module.
	journalKind = "audio-normalized"
	// normalizedTag is a metadata tag written into normalized files. Peak normalization of
	// a lossy file does not converge (the peak moves slightly with every lossy encode), so
	// files carrying the tag are not normalized again on later runs.
	normalizedTag = "SANITIZER_NORMALIZED"
)

// noMetadataExts cannot carry the custom normalizedTag. For files of these formats the
// media journal is the only record (see processor.journal), which matters most for
// lossy raw ADTS AAC, whose peak drifts with every re-encode. MP4 (.m4a) could carry it
// only with "-movflags +use_metadata_tags", which writes all metadata as QuickTime mdta
// keys instead of iTunes ilst atoms: the cover ("covr") is dropped and players reading
// iTunes tags (TagLib, mutagen, iTunes) lose title and artist.
var noMetadataExts = map[string]bool{".wav": true, ".aac": true, ".m4a": true}

// workers is the number of song folders processed at the same time. It is a variable so
// tests can force folders to be processed concurrently on machines with a single CPU.
var workers = min(maxWorkers, runtime.NumCPU())

// coverExts are the containers verified to carry embedded cover art via "-c:v copy".
// Other formats (ogg/opus store pictures as metadata, wav/wma/aac cannot) map audio only.
// Matroska (.mka) is not among them: ffmpeg reads a cover attachment as a picture
// stream, but writes it back as a video track, not as an attachment, so it is dropped
// (the original keeps it, in originals/).
var coverExts = map[string]bool{".mp3": true, ".m4a": true, ".flac": true}

// Options configures RunWith.
type Options struct {
	Ctx      context.Context       // nil = Background; once done no further file starts (running ffmpeg encodes finish)
	Progress func(done, total int) // called after each song folder; may be nil
	// Cache holds probe and peak results of unchanged files from earlier runs (nil = no
	// cache: every file is probed and measured). The caller opens and saves it.
	Cache *mediacache.Cache
	// MoveBadAudio moves a song folder whose main audio (#AUDIO, else #MP3) is unusable to
	// invalid/, mirroring the library: audio ffprobe cannot read or that has no usable audio
	// stream, and audio whose damaged frames decode to loud clicks (see badAudio). Without
	// it such files are only logged.
	MoveBadAudio bool
}

// Run processes all audio files of all song folders below cfg.SongDir, without a stop
// or progress (see RunWith).
func Run(cfg config.Config, ops *fsops.Ops) error { return RunWith(cfg, ops, Options{}) }

// RunWith processes all audio files of all song folders below cfg.SongDir. A panic in one
// folder is logged and counted as a failure, and the other folders are still processed.
//
// Once opts.Ctx is done no further file is probed or encoded; an encode already running
// finishes, so a file is never left half replaced. A stopped run returns an error that
// wraps the ctx's error (errors.Is(err, context.Canceled)); the journal keeps the files
// done so far (it is saved after each one).
func RunWith(cfg config.Config, ops *fsops.Ops, opts Options) error {
	ctx := opts.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	// The filters use options of the minimum release (aresample's ochl is new in 5.1);
	// an older ffmpeg would fail on every file.
	if err := mediatools.Require(ctx, mediatools.Names...); err != nil {
		// With a done ctx "-version" cannot run: that is a stop, not a missing ffmpeg.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("the audio module was stopped: %w", ctxErr)
		}
		return fmt.Errorf("the audio module needs ffmpeg and ffprobe %d.%d or newer: %w", mediatools.MinMajor, mediatools.MinMinor, err)
	}

	folders, err := utils.GetAllSongFolders(ops, cfg.SongDir)
	if err != nil {
		return fmt.Errorf("reading song dir %q: %w", cfg.SongDir, err)
	}
	// Without the journal, files without a marker tag would be re-encoded on every run.
	j, err := journal.Open(cfg.JournalPath())
	if err != nil {
		return fmt.Errorf("opening media journal: %w", err)
	}

	p := &processor{cfg: cfg, ops: ops, journal: j, ctx: ctx, cache: opts.Cache, moveBadAudio: opts.MoveBadAudio}
	poolErr := utils.ForEachParallel(ctx, folders, utils.Parallel{
		Workers:  workers,
		Progress: opts.Progress,
		OnPanic: func(i int, _ any) {
			log.Errorf("fixaudio: %s not finished: internal error (logged above)", folders[i])
			ops.Fail()
		},
	}, func(_ int, folder string) { folderProcessor(p, folder) })

	if err := j.Save(ops); err != nil {
		log.Errorf("Saving media journal: %v", err) // counted by ops
	}
	// The pool only reports folders it never started; a file stopped at its probe counts
	// too.
	if poolErr == nil && p.stopped.Load() {
		poolErr = ctx.Err()
	}
	if n := p.setAside.Load(); n > 0 {
		log.Warnf("%d song(s) with unusable audio set aside in %s", n, cfg.InvalidDir())
	}
	if poolErr != nil {
		log.Warnf("The audio module was stopped; the remaining files were not processed.")
		return fmt.Errorf("the audio module was stopped: %w", poolErr)
	}
	log.Infof("All audio files have been processed.")
	return nil
}

// folderProcessor is what RunWith runs per folder; a variable so tests can make it panic.
var folderProcessor = (*processor).processFolder

// processor holds the state of one run. It is safe for concurrent use.
type processor struct {
	cfg config.Config
	ops *fsops.Ops
	// journal records every file this module normalized, also those that carry
	// normalizedTag (the tag can be lost, e.g. when another tool rewrites the file). For
	// noMetadataExts it is the only record.
	journal *journal.Journal
	// ctx stops the run (nil = never, as in tests that build a processor); stopped
	// records that a file was left out because of it.
	ctx     context.Context
	stopped atomic.Bool
	// cache serves the probe and the peak of files unchanged since an earlier run (nil =
	// none). A re-encoded file has a new size and mtime, so its old entries never match.
	cache *mediacache.Cache
	// moveBadAudio is Options.MoveBadAudio; setAside counts the song folders it moved.
	moveBadAudio bool
	setAside     atomic.Int64
}

// context returns the run's ctx, Background if none was set.
func (p *processor) context() context.Context {
	if p.ctx == nil {
		return context.Background()
	}
	return p.ctx
}

// isStop reports whether err only says the run was stopped (mediatools.Probe returns
// the ctx's error then): that says nothing about the file, so it is no failure. It
// records the stop for RunWith.
func (p *processor) isStop(err error) bool {
	ctxErr := p.context().Err()
	if ctxErr == nil || !errors.Is(err, ctxErr) {
		return false
	}
	p.stopped.Store(true)
	return true
}

// processFolder processes every audio file directly inside folder, the song's main audio
// first: if that is unusable and moveBadAudio is set, the folder is set aside and its
// other files are left as they are.
func (p *processor) processFolder(folder string) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		log.Errorf("reading directory %q: %v", folder, err)
		p.ops.FailUnreadable(folder) // same key as the folder discovery
		return
	}
	stems, mainAudio, err := songAudioFiles(p.ops, folder)
	if err != nil {
		// Without the txt it is unknown which files are stems; leave the folder alone.
		log.Errorf("Skipping %s: reading the song txt: %v", folder, err)
		p.ops.Fail()
		return
	}
	// The main audio first (a stable sort keeps the others in name order).
	slices.SortStableFunc(entries, func(a, b os.DirEntry) int {
		return cmpBool(b.Name() == mainAudio, a.Name() == mainAudio)
	})
	for _, entry := range entries {
		name := entry.Name()
		// Hidden files are skipped: they are leftovers of interrupted runs
		// (".song.sanitizer-123.mp3") or macOS AppleDouble files ("._song.mp3").
		if utils.IsHidden(name) || !utils.IsAudioFile(name) || !utils.IsRegularFile(folder, entry) {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			// Replacing it would turn the link into a processed regular copy, and the file
			// it points to (maybe shared by other songs) would stay unprocessed.
			log.Warnf("Skipping %s: it is a symbolic link; normalize the file it points to instead", filepath.Join(folder, name))
			continue
		}
		if stems[name] {
			log.Infof("Skipping %s: it is a #VOCALS/#INSTRUMENTAL stem, normalizing it would change the mix balance", filepath.Join(folder, name))
			continue
		}
		setAside := p.moveBadAudio && name == mainAudio
		if why := p.processFile(folder, name, setAside); why != "" {
			p.setAsideSong(folder, name, why)
			return
		}
	}
}

// cmpBool orders false before true.
func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// setAsideSong moves the song folder whose main audio name is unusable (why) to invalid/,
// mirroring its path in the library. Errors are logged (and counted by ops).
func (p *processor) setAsideSong(folder, name, why string) {
	log.Warnf("Setting aside %s: its audio %s %s", folder, name, why)
	if _, err := p.ops.MoveInto(folder, p.cfg.InvalidDir(), p.cfg.RelPath(folder)); err != nil {
		log.Errorf("Could not move %s to invalid: %v", folder, err)
		return
	}
	p.setAside.Add(1)
}

// songAudioFiles returns the on-disk names of the files referenced by the #VOCALS and
// #INSTRUMENTAL tags of the song txt in folder, and of its main audio (#AUDIO, else #MP3;
// "" if none resolves), read through ops (see utils.ReadSongTags). A repeated tag resolves
// like UltraStar does: the last occurrence names the file. A folder without a song txt has
// neither.
func songAudioFiles(ops *fsops.Ops, folder string) (stems map[string]bool, mainAudio string, err error) {
	tags, err := utils.ReadSongTags(ops, folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	stems = map[string]bool{}
	for _, tag := range []string{"VOCALS", "INSTRUMENTAL"} {
		if name, _, found := utils.ResolveFileName(folder, tags[tag]); found {
			stems[name] = true
		}
	}
	ref := tags["AUDIO"] // format >= 1.1: #AUDIO replaces #MP3
	if ref == "" {
		ref = tags["MP3"]
	}
	if name, _, found := utils.ResolveFileName(folder, ref); found && !stems[name] {
		mainAudio = name
	}
	return stems, mainAudio, nil
}

// processFile downmixes and/or normalizes the audio file name in folder in a single
// encode, keeping a copy of the original. With setAside, unusable audio (badAudio) is not
// logged as a failure: processFile returns why it is unusable, for the caller to set the
// song aside; otherwise it returns "".
func (p *processor) processFile(folder, name string, setAside bool) (unusable string) {
	ops := p.ops
	path := filepath.Join(folder, name)
	if ops.WouldBeMoved(path) {
		log.Debugf("Skipping %s: an earlier module would have moved it", path)
		return ""
	}

	probe, err := mediacache.Probe(p.context(), p.cache, path)
	if p.isStop(err) {
		log.Debugf("Not processing %s: the run was stopped", path)
		return ""
	}
	var info audioInfo
	if err == nil {
		info, err = audioFromProbe(probe)
		if err != nil && setAside {
			return "has no usable audio stream (" + err.Error() + ")"
		}
	} else if setAside && mediatools.UnreadableFile(err, path) {
		// Only a failure about the file itself: a read error of the file system (a NAS
		// dropping out) says nothing about the song.
		return fmt.Sprintf("cannot be read (%v)", err)
	}
	if err != nil {
		log.Errorf("Skipping %s: probing audio failed: %v", path, err)
		ops.Fail()
		return ""
	}
	if why := cannotKeep(info); why != "" {
		log.Warnf("Skipping %s: %s, it is left unchanged", path, why)
		return ""
	}

	downmix := info.Channels > 2
	peak, decoded, damaged, err := cachedPeak(p.cache, path, downmix)
	if err != nil {
		log.Errorf("Skipping %s: measuring the peak failed: %v", path, err)
		ops.Fail()
		return ""
	}
	if math.IsInf(peak, -1) {
		log.Warnf("Skipping %s: audio is silent", path)
		return ""
	}
	if damaged && peak > maxPlausiblePeakDB {
		why := fmt.Sprintf("has damaged frames that play as loud clicks (decoded peak %+.1f dBFS)", peak)
		if setAside {
			return why
		}
		log.Warnf("Skipping %s: it %s; it is left unchanged", path, why)
		return ""
	}

	gain := targetPeakDB - peak
	needGain := math.Abs(gain) > peakToleranceDB
	if needGain && (info.Normalized || p.journal.Has(journalKind, path)) {
		log.Debugf("Not normalizing %s again: it was normalized by an earlier run (peak %.1f dB)", path, peak)
		needGain = false
	}
	convert := rawMP2(strings.ToLower(filepath.Ext(name)), info)
	if !downmix && !needGain && !convert {
		log.Debugf("Skipping %s: %d channel(s), peak %.1f dB, gain needed %.2f dB", path, info.Channels, peak, gain)
		return ""
	}

	filters := baseFilters(downmix)
	var actions []string
	if convert {
		actions = append(actions, "convert MP2 audio to MP3")
	}
	if downmix {
		actions = append(actions, fmt.Sprintf("downmix %d channels to stereo", info.Channels))
	}
	if needGain {
		filters = append(filters, fmt.Sprintf("volume=%.2fdB", gain))
		actions = append(actions, fmt.Sprintf("apply %+.2f dB gain", gain))
	}
	action := strings.Join(actions, " and ")
	backupRel := filepath.Join(p.cfg.RelPath(folder), name)
	// The peak measuring does not stop with the ctx; a stop during it must not start the
	// encode.
	if p.context().Err() != nil {
		p.stopped.Store(true)
		log.Debugf("Not processing %s: the run was stopped", path)
		return ""
	}

	if ops.DryRun {
		// Both calls only log and count in dry-run mode.
		if _, err := ops.CopyInto(path, p.cfg.OriginalsDir(), backupRel); err != nil {
			log.Errorf("Would not %s to %s: %v", action, path, err)
			return ""
		}
		ops.PlanReplace(path, fmt.Sprintf("%s (peak %.1f dB) to", action, peak))
		return ""
	}

	tmp, err := fsops.TempFileNear(path, strings.ToLower(filepath.Ext(path)))
	if err != nil {
		log.Errorf("Skipping %s: creating temp file: %v", path, err)
		ops.Fail()
		return ""
	}
	if err := encode(path, tmp, info, filters); err != nil {
		os.Remove(tmp)
		log.Errorf("Failed to %s to %s: %v", action, path, err)
		ops.Fail()
		return ""
	}
	if err := checkEncoded(p.context(), tmp, decoded); err != nil {
		os.Remove(tmp) // our own temp file, not a library file
		if p.isStop(err) {
			log.Infof("Not replacing %s: the run was stopped before its result was checked", path)
			return ""
		}
		log.Errorf("Not replacing %s, keeping the original: %v", path, err)
		ops.Fail()
		return ""
	}
	// The original is only replaced once a copy of it is safe.
	if _, err := ops.CopyInto(path, p.cfg.OriginalsDir(), backupRel); err != nil {
		os.Remove(tmp)
		log.Errorf("Not replacing %s: keeping a copy of the original failed: %v", path, err)
		return ""
	}
	if err := ops.Replace(tmp, path); err != nil {
		log.Errorf("Failed to %s to %s: %v", action, path, err)
		return ""
	}
	// Every normalized file is journaled, whether or not it carries normalizedTag (see
	// processor.journal). A failing Save is counted by ops (WriteReport); a failing Add
	// (fingerprinting the new file) is counted here.
	if err := p.journal.Add(journalKind, path); err != nil {
		log.Errorf("Recording %s in the media journal: %v", path, err)
		ops.Fail()
	} else if err := p.journal.Save(ops); err != nil {
		log.Errorf("Saving the media journal after %s: %v", path, err) // counted by ops
	}
	log.Infof("Processed %s: %s", path, action)
	return ""
}

// baseFilters returns the filters that precede the gain in the encode. The peak is
// measured after exactly these filters, so the gain is computed on the encoded signal.
func baseFilters(downmix bool) []string {
	if downmix {
		return []string{stereoFilter}
	}
	return nil
}

// heAACProfiles are AAC profiles with SBR (and PS). ffmpeg's native aac encoder only
// produces AAC-LC, which at the low bitrates HE-AAC is used with sounds much worse.
var heAACProfiles = map[string]bool{"HE-AAC": true, "HE-AACv2": true}

// cannotKeep returns why the audio described by info cannot be re-encoded as itself, or
// "" if it can.
func cannotKeep(info audioInfo) string {
	if _, _, known := encoderFor(info.Codec); !known {
		// ffmpeg would pick its default encoder for the extension (Vorbis at a low default
		// quality for .mka): a silent loss of quality, fixed in place by the marker tag.
		return fmt.Sprintf("no encoder known to keep its %q audio", info.Codec)
	}
	if info.Codec == "aac" && heAACProfiles[info.Profile] {
		return fmt.Sprintf("its %s audio would become AAC-LC (ffmpeg's aac encoder has no SBR)", info.Profile)
	}
	return ""
}

// audioInfo describes the first audio stream of a file.
type audioInfo struct {
	Codec     string
	Profile   string // codec profile as ffprobe names it, e.g. "LC" or "HE-AAC"
	Channels  int
	SampleFmt string
	Bitrate   int // bits per second, 0 if unknown
	// Normalized reports that the file carries normalizedTag, i.e. it was normalized by an
	// earlier run.
	Normalized bool
	// CoverDecoders are input decoder overrides for cover pictures whose label does not
	// match their data (see coverDecoders).
	CoverDecoders []coverDecoder
}

// coverDecoder makes ffmpeg read the Nth video stream of the input ("-c:v:N") with Decoder.
type coverDecoder struct {
	N       int
	Decoder string
}

// mislabelledCover is the decoder to try for a cover picture whose dimensions ffprobe could
// not read: an ID3 APIC frame (or MP4 "covr" atom) that says PNG but holds a JPEG, or the
// reverse. Copying such a stream fails ("Could not write header"); read with the right
// decoder, it is copied unchanged and written back with the right label.
var mislabelledCover = map[string]string{"png": "mjpeg", "mjpeg": "png"}

// coverDecoders returns the decoder overrides for the cover pictures of probe whose
// dimensions are unknown and whose codec has a likely counterpart in mislabelledCover.
func coverDecoders(probe mediatools.ProbeInfo) []coverDecoder {
	var out []coverDecoder
	n := 0
	for _, s := range probe.Streams {
		if s.CodecType != "video" {
			continue
		}
		if dec, ok := mislabelledCover[s.CodecName]; ok && s.Disposition.AttachedPic == 1 && s.Width == 0 {
			out = append(out, coverDecoder{N: n, Decoder: dec})
		}
		n++
	}
	return out
}

// probeAudio reads codec, channel count, sample format and bitrate of the first audio
// stream. The stream bitrate is preferred; if the container does not report one (e.g.
// opus), the overall format bitrate is used instead.
// A done ctx stops the probe; the error is then ctx.Err(). The probe goes through cache
// (nil = none, see mediacache.Probe).
func probeAudio(ctx context.Context, cache *mediacache.Cache, path string) (audioInfo, error) {
	probe, err := mediacache.Probe(ctx, cache, path)
	if err != nil {
		return audioInfo{}, err
	}
	return audioFromProbe(probe)
}

// audioFromProbe describes the first audio stream of probe.
func audioFromProbe(probe mediatools.ProbeInfo) (audioInfo, error) {
	s, ok := probe.FirstStream("audio")
	if !ok {
		return audioInfo{}, errors.New("no audio stream")
	}
	if s.Channels <= 0 {
		return audioInfo{}, errors.New("unknown channel count")
	}
	info := audioInfo{Codec: s.CodecName, Profile: s.Profile, Channels: s.Channels, SampleFmt: s.SampleFmt,
		// The marker of the container or of this stream: fixaudio processes only 0:a:0, so a
		// tagged other stream (one audio file holding two) does not mean this one was done.
		Normalized:    mediatools.HasTagIn(probe.Format.Tags, normalizedTag) || mediatools.HasTagIn(s.Tags, normalizedTag),
		CoverDecoders: coverDecoders(probe)}
	for _, br := range []string{s.BitRate, probe.Format.BitRate} {
		if n, err := strconv.Atoi(br); err == nil && n > 0 {
			info.Bitrate = n
			break
		}
	}
	return info, nil
}

// durationTolerance is how much the duration of an encode may differ from the original's
// (checkEncoded): codecs pad the start and end by a few milliseconds, a lost part of the
// file makes a difference of seconds.
func durationTolerance(d float64) float64 { return max(0.5, d/100) }

// checkEncoded checks the encode tmp before it replaces the original, which decoded to
// decoded seconds when its peak was measured (0 = unknown): tmp must not be empty, and its
// duration must match decoded within durationTolerance. The decoded length, not the
// original's header, is the measure: a cut-off download keeps the header of the whole file
// but decodes (and encodes) to the part that is there. A duration ffprobe only estimates
// is not compared. ffprobe reads tmp directly, never through the media cache (a temp file
// just written). A done ctx stops the probe; the error is then ctx.Err().
func checkEncoded(ctx context.Context, tmp string, decoded float64) error {
	st, err := os.Stat(tmp)
	if err != nil {
		return err
	}
	if st.Size() == 0 {
		return errors.New("ffmpeg wrote an empty file")
	}
	if decoded <= 0 {
		return nil // nothing to compare with
	}
	probe, err := mediatools.Probe(ctx, tmp)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("ffprobe cannot read the result: %w", err)
	}
	got, ok := mediatools.ParseSeconds(probe.Format.Duration)
	if !ok || probe.DurationEstimated() {
		return nil // nothing to compare
	}
	if math.Abs(got-decoded) > durationTolerance(decoded) {
		return fmt.Errorf("the result is %.3f s long instead of %.3f s (a read error?)", got, decoded)
	}
	return nil
}

// kindPeak is the cache kind of measurePeakResult's result. /1 had no decoded length, /2
// took the last astats result instead of the highest (see parsePeakLevel).
const kindPeak = "fixaudio.peak/3"

// peakResult is a cached measurePeakResult result. JSON has no -Inf, so silence is a flag.
type peakResult struct {
	Downmix bool    `json:"downmix"` // measured on the stereo downmix
	Silent  bool    `json:"silent,omitempty"`
	PeakDB  float64 `json:"peakDb"`
	Decoded float64 `json:"decodedSec,omitempty"` // seconds decoded; 0 = unknown
	Damaged bool    `json:"damaged,omitempty"`    // the decoder reported damaged frames
}

// cachedPeak is measurePeakResult through cache (nil = none): a full decode, the most
// expensive step for a file that needs no change. It returns the peak and the decoded
// length in seconds (0 = unknown), and whether the decoder reported damaged frames. Only
// successful measurements are stored, and a stored one is used only if it was measured
// with the same downmix. A measurement during which ffmpeg named a read error is an error
// (see measurePeakResult).
func cachedPeak(cache *mediacache.Cache, path string, downmix bool) (peak, decoded float64, damaged bool, err error) {
	var r peakResult
	st, ok := cache.Lookup(path, kindPeak, &r)
	if ok && r.Downmix == downmix {
		if r.Silent {
			return math.Inf(-1), r.Decoded, r.Damaged, nil
		}
		return r.PeakDB, r.Decoded, r.Damaged, nil
	}
	peak, decoded, damaged, fileResult, err := measurePeakResult(path, downmix)
	if err != nil {
		return 0, 0, false, err
	}
	if !fileResult {
		return peak, decoded, damaged, nil // ffmpeg exited with an error after printing the peak: not stored
	}
	r = peakResult{Downmix: downmix, Silent: math.IsInf(peak, -1), Decoded: decoded, Damaged: damaged}
	if !r.Silent {
		if math.IsNaN(peak) || math.IsInf(peak, 0) {
			return peak, decoded, damaged, nil // not representable in JSON; not stored
		}
		r.PeakDB = peak
	}
	cache.Store(st, kindPeak, r)
	return peak, decoded, damaged, nil
}

// decoderDamage reports whether ffmpeg's output names damaged frames of the input
// (indented lines, ffmpeg's dump of the tags, are skipped).
func decoderDamage(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, " ") {
			continue
		}
		for _, msg := range decoderDamageMessages {
			if strings.Contains(line, msg) {
				return true
			}
		}
	}
	return false
}

// decoderDamageMessages are what ffmpeg's audio decoders print for a damaged frame.
var decoderDamageMessages = []string{
	"Error while decoding", "Header missing", "invalid new backstep", "Error submitting packet to decoder",
}

// peakLevelRe matches astats' result line, e.g. "Peak level dB: -12.345678" or "-inf".
var peakLevelRe = regexp.MustCompile(`Peak level dB:\s*(\S+)`)

// measurePeak returns the sample peak in dBFS (-Inf for silence), measured on float
// samples so that peaks above 0 dBFS are not clamped. If downmix is set, the peak of the
// stereo downmix is measured, because that is what will be encoded.
func measurePeak(path string, downmix bool) (float64, error) {
	peak, _, _, _, err := measurePeakResult(path, downmix)
	return peak, err
}

// measurePeakResult is measurePeak that also returns the decoded length in seconds (the
// last out_time of "-progress"; 0 if unknown), whether the decoder reported damaged frames
// (decoderDamage) and whether the result is a property
// of the file and may be cached: false if ffmpeg exited with an error after printing the
// peak. If ffmpeg's output names a read error (mediatools.ReadError, e.g. on a NAS), the
// decode may have stopped early and the peak is that of a part of the file: an error, so
// that no gain is computed from it (ffmpeg exits 0 after such a read error).
func measurePeakResult(path string, downmix bool) (peak, decoded float64, damaged, fileResult bool, err error) {
	filter := strings.Join(append(baseFilters(downmix), peakFilter), ",")
	// astats prints its result when the graph closes, and the last progress block comes at
	// the end, so both are in the kept end of the output even if a damaged file made the
	// decoder print megabytes before them.
	out, err := mediatools.CombinedOutput(exec.Command("ffmpeg",
		"-nostdin", "-hide_banner", "-v", "info",
		"-i", path,
		"-map", "0:a:0",
		"-af", filter,
		"-f", "null", "-progress", "pipe:1", "-nostats", "-"))
	peak, perr := parsePeakLevel(string(out))
	if perr != nil {
		if err != nil {
			return 0, 0, false, false, fmt.Errorf("ffmpeg astats: %v: %s", err, lastLines(string(out), 3))
		}
		return 0, 0, false, false, perr
	}
	if mediatools.ReadError(string(out), path) {
		return 0, 0, false, false, fmt.Errorf("ffmpeg reported a read error, the peak may be that of a part of the file: %s", lastLines(string(out), 3))
	}
	decoded, _ = mediatools.ParseProgressDuration(string(out))
	return peak, decoded, decoderDamage(string(out)), err == nil, nil
}

// parsePeakLevel returns the highest peak level in astats output. ffmpeg rebuilds the
// filter graph when the decoded format changes mid-file (damaged frames of an mp3), and
// each graph prints the peak of its own part; per-channel values never exceed the overall
// one. A NaN anywhere is returned as NaN.
func parsePeakLevel(output string) (float64, error) {
	m := peakLevelRe.FindAllStringSubmatch(output, -1)
	if m == nil {
		return 0, errors.New("peak level not found in ffmpeg output")
	}
	peak := math.Inf(-1)
	for _, sub := range m {
		p, err := strconv.ParseFloat(sub[1], 64) // also accepts "-inf"
		if err != nil {
			return 0, fmt.Errorf("parsing peak level %q: %w", sub[1], err)
		}
		if math.IsNaN(p) {
			return p, nil
		}
		peak = max(peak, p)
	}
	return peak, nil
}

// encode runs ffmpeg to write the processed version of in to out (an existing temp file).
// ffmpeg exits 0 after a read error of the input (a NAS dropping out for a moment) and
// writes only what it read so far: a run whose output names a read error
// (mediatools.ReadError) fails too, so the original stays and the next run tries again.
func encode(in, out string, info audioInfo, filters []string) error {
	output, err := mediatools.CombinedOutput(exec.Command("ffmpeg", encodeArgs(in, out, info, filters)...))
	if err == nil && mediatools.ReadError(string(output), in, out) {
		err = errors.New("ffmpeg reported a read error, the result may be incomplete")
	}
	if err != nil {
		return fmt.Errorf("ffmpeg: %v: %s", err, lastLines(string(output), 5))
	}
	return nil
}

// encodeArgs builds the ffmpeg arguments for re-encoding in to out with the given audio
// filters, keeping codec, quality, metadata and (where supported) cover art.
func encodeArgs(in, out string, info audioInfo, filters []string) []string {
	ext := strings.ToLower(filepath.Ext(in))
	args := []string{
		"-nostdin", "-hide_banner", "-v", "error",
		"-y", // out already exists (created by fsops.TempFileNear)
	}
	if coverExts[ext] {
		for _, c := range info.CoverDecoders {
			args = append(args, fmt.Sprintf("-c:v:%d", c.N), c.Decoder)
		}
	}
	args = append(args, "-i", in, "-map", "0:a:0")
	if coverExts[ext] {
		// Embedded cover art is a video stream with the attached_pic disposition; copy it
		// unchanged. "?" makes the mapping optional for files without a cover.
		args = append(args, "-map", "0:v?", "-c:v", "copy")
	}
	args = append(args, "-map_metadata", "0")
	if !noMetadataExts[ext] {
		args = append(args, "-metadata", fmt.Sprintf("%s=%.1fdB", normalizedTag, targetPeakDB))
	}
	if len(filters) > 0 {
		args = append(args, "-af", strings.Join(filters, ","))
	}

	// processFile only encodes codecs encoderFor knows.
	codec, bitrate := info.Codec, min(info.Bitrate, maxLossyBitrate)
	if rawMP2(ext, info) {
		// Converted at the highest MP3 bitrate, above the MP2's, so the change of codec
		// adds as little loss as possible to the re-encode that happens anyway.
		codec, bitrate = "mp3", maxLossyBitrate
	}
	encoder, lossy, _ := encoderFor(codec)
	if encoder != "" {
		args = append(args, "-c:a", encoder)
	}
	switch {
	case lossy && bitrate > 0:
		args = append(args, "-b:a", strconv.Itoa(bitrate))
	case !lossy && info.SampleFmt != "":
		// Keep the bit depth: the volume filter outputs float, which would otherwise turn
		// a 16-bit FLAC into a 24-bit one.
		args = append(args, "-sample_fmt", info.SampleFmt)
	}
	return append(args, out)
}

// rawMP2 reports whether a file with extension ext holds MPEG Layer II audio where the
// extension promises Layer III: ffmpeg's mp3 muxer refuses anything but mp3 ("Exactly one
// MP3 audio stream is required"). Such a file is converted to MP3 (see encodeArgs), also
// when its volume needs no change; the result is an ordinary mp3 with normalizedTag and
// cover, and is never converted again.
func rawMP2(ext string, info audioInfo) bool {
	return ext == ".mp3" && info.Codec == "mp2"
}

// encoderFor returns the ffmpeg encoder that produces the given codec, and whether it is
// lossy. known is false for codecs not listed here (DTS, TrueHD, ...: their ffmpeg
// encoders are experimental or missing); such files are not re-encoded.
func encoderFor(codec string) (encoder string, lossy, known bool) {
	switch codec {
	case "mp3":
		return "libmp3lame", true, true
	case "mp2", "ac3", "eac3":
		return codec, true, true // ffmpeg's native encoders
	case "aac":
		return "aac", true, true
	case "vorbis":
		return "libvorbis", true, true
	case "opus":
		return "libopus", true, true
	case "wmav1", "wmav2":
		return codec, true, true
	case "flac", "alac":
		return codec, false, true
	}
	if strings.HasPrefix(codec, "pcm_") {
		// The PCM codec fixes the sample format, e.g. pcm_s24le stays 24-bit.
		return codec, false, true
	}
	return "", false, false
}

// lastLines returns the last n non-empty lines of s, for compact error messages.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
