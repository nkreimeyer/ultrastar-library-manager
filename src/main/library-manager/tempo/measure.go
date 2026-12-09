package tempo

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"

	"github.com/nkreimeyer/library-manager/mediacache"
	"github.com/nkreimeyer/library-manager/mediatools"
)

// MaxSeconds is how much of a file is decoded and analysed. It bounds the memory per
// worker (MaxSeconds · SampleRate float32 samples, about 16 MB) and the time; a song's
// tempo shows long before.
const MaxSeconds = 360

// KindTempo is the cache kind of Measure's result: the estimate before Snap (which
// depends on the txt), or the error message of a file ffmpeg cannot decode. Bump it when
// the estimate changes.
const KindTempo = "export.tempo/1"

// cached is a KindTempo cache entry.
type cached struct {
	Result
	Err string `json:"err,omitempty"`
}

// FileError is a decode failure that is about the file itself (no audio stream, damaged
// beyond reading): trying again gives the same result.
type FileError struct{ Msg string }

func (e *FileError) Error() string { return e.Msg }

// Measure estimates the tempo of the first audio stream of the file at path, through
// cache (nil = none). Only results that are properties of the file are stored: an
// estimate from a decode without a read or system error, or a *FileError. A stopped ctx
// returns ctx.Err().
func Measure(ctx context.Context, cache *mediacache.Cache, path string) (Result, error) {
	var c cached
	st, ok := cache.Lookup(path, KindTempo, &c)
	if ok {
		if c.Err != "" {
			return Result{}, &FileError{Msg: c.Err}
		}
		return c.Result, nil
	}
	samples, storable, err := Decode(ctx, path)
	if err != nil {
		var fe *FileError
		if errors.As(err, &fe) {
			cache.Store(st, KindTempo, cached{Err: fe.Msg})
		}
		return Result{}, err
	}
	r := Analyze(samples)
	if storable {
		cache.Store(st, KindTempo, cached{Result: r})
	}
	return r, nil
}

// Decode returns the first MaxSeconds of the first audio stream of the file at path as
// mono float samples at SampleRate, and whether the result is a property of the file (no
// read or system error in ffmpeg's output). A failure that is about the file is a
// *FileError; a read error after which ffmpeg exited 0 (the samples may be a part of the
// file) is an error too. A stopped ctx returns ctx.Err().
func Decode(ctx context.Context, path string) (samples []float32, storable bool, err error) {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-v", "error",
		"-threads", "1", "-i", path, "-map", "0:a:0", "-t", strconv.Itoa(MaxSeconds),
		"-ac", "1", "-ar", strconv.Itoa(SampleRate), "-f", "f32le", "-")
	cmd.WaitDelay = mediatools.WaitDelay
	mediatools.Detach(cmd)
	stderr := mediatools.CapOutput()
	cmd.Stderr = stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	msg := stderr.String()
	if err != nil {
		text := fmt.Sprintf("ffmpeg could not decode the audio: %v: %s", err, lastLine(msg))
		if mediatools.FileFailure(err, msg, path) {
			return nil, false, &FileError{Msg: text}
		}
		return nil, false, errors.New(text)
	}
	if mediatools.ReadError(msg, path) {
		return nil, false, fmt.Errorf("ffmpeg reported a read error, only a part of the audio may have been read: %s", lastLine(msg))
	}
	return samplesOf(out), !mediatools.SystemError(msg, path), nil
}

// samplesOf decodes little-endian float32 samples (a cut-off last sample is dropped; a
// NaN or infinite sample, which a damaged frame can decode to, becomes 0).
func samplesOf(b []byte) []float32 {
	s := make([]float32, len(b)/4)
	for i := range s {
		v := math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			v = 0
		}
		s[i] = v
	}
	return s
}

// lastLine returns the last non-empty line of ffmpeg's output.
func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
