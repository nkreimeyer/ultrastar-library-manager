package utils

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// SniffLen is how many bytes of a file ContentExt needs.
const SniffLen = 64

// contentFormat is a container or image format recognised from a file's first bytes.
type contentFormat struct {
	exts                []string // extensions that fit it (any of them is right)
	audio, video, image string   // the extension a file of that kind gets; "" = none
}

var (
	fmtJPEG     = contentFormat{exts: []string{".jpg", ".jpeg", ".jfif"}, image: ".jpg"}
	fmtPNG      = contentFormat{exts: []string{".png"}, image: ".png"}
	fmtGIF      = contentFormat{exts: []string{".gif"}, image: ".gif"}
	fmtBMP      = contentFormat{exts: []string{".bmp"}, image: ".bmp"}
	fmtWebP     = contentFormat{exts: []string{".webp"}, image: ".webp"}
	fmtMP4      = contentFormat{exts: []string{".mp4", ".m4v", ".m4a", ".mov"}, audio: ".m4a", video: ".mp4"}
	fmtMatroska = contentFormat{exts: []string{".mkv", ".mka"}, audio: ".mka", video: ".mkv"}
	fmtWebM     = contentFormat{exts: []string{".webm", ".mkv", ".mka"}, audio: ".mka", video: ".webm"}
	fmtAVI      = contentFormat{exts: []string{".avi", ".divx"}, video: ".avi"}
	fmtWAV      = contentFormat{exts: []string{".wav"}, audio: ".wav"}
	fmtFLV      = contentFormat{exts: []string{".flv"}, video: ".flv"}
	fmtMPEG     = contentFormat{exts: []string{".mpg", ".mpeg", ".m2v", ".vob"}, video: ".mpg"}
	fmtASF      = contentFormat{exts: []string{".wmv", ".wma", ".asf"}, audio: ".wma", video: ".wmv"}
	fmtOgg      = contentFormat{exts: []string{".ogg", ".opus", ".oga", ".ogv"}, audio: ".ogg"}
	fmtFLAC     = contentFormat{exts: []string{".flac"}, audio: ".flac"}
	fmtMPA      = contentFormat{exts: []string{".mp3", ".mp2", ".mpa"}, audio: ".mp3"}
	fmtADTS     = contentFormat{exts: []string{".aac"}, audio: ".aac"}
)

// sniffFormat recognises the format of head, a file's first bytes; ok is false for
// anything else, including an ID3 tag (it may precede MP3 or AAC) and MP4 files that do
// not start with an "ftyp" box.
func sniffFormat(head []byte) (contentFormat, bool) {
	if len(head) < 12 {
		return contentFormat{}, false
	}
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
		return fmtJPEG, true
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return fmtPNG, true
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return fmtGIF, true
	case bytes.HasPrefix(head, []byte("BM")) && bytes.Equal(head[6:10], []byte{0, 0, 0, 0}):
		return fmtBMP, true // "BM", the file size, then 4 reserved zero bytes
	case bytes.HasPrefix(head, []byte("RIFF")):
		switch string(head[8:12]) {
		case "WEBP":
			return fmtWebP, true
		case "AVI ":
			return fmtAVI, true
		case "WAVE":
			if wavPCM(head) {
				return fmtWAV, true
			}
		}
	case string(head[4:8]) == "ftyp":
		return fmtMP4, true
	case bytes.HasPrefix(head, []byte{0x1A, 0x45, 0xDF, 0xA3}):
		if bytes.Contains(head, []byte("webm")) { // the EBML DocType, right after the header ID
			return fmtWebM, true
		}
		return fmtMatroska, true
	case bytes.HasPrefix(head, []byte("FLV\x01")):
		return fmtFLV, true
	case bytes.HasPrefix(head, []byte{0, 0, 1, 0xBA}), bytes.HasPrefix(head, []byte{0, 0, 1, 0xB3}):
		return fmtMPEG, true // a program stream pack, or an MPEG video sequence header
	case bytes.HasPrefix(head, []byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11}):
		return fmtASF, true
	case bytes.HasPrefix(head, []byte("OggS")):
		return fmtOgg, true
	case bytes.HasPrefix(head, []byte("fLaC")):
		return fmtFLAC, true
	case head[0] == 0xFF && head[1]&0xF0 == 0xF0 && head[1]&0x06 == 0:
		return fmtADTS, true // ADTS: a 12-bit sync and layer 0
	case head[0] == 0xFF && head[1]&0xE0 == 0xE0 && head[1]&0x06 != 0 && head[1]&0x18 != 0x08:
		return fmtMPA, true // an MPEG audio frame: 11-bit sync, a layer and a valid version
	}
	return contentFormat{}, false
}

// ContentExt returns the extension name should have for its content head (its first
// SniffLen bytes), or "" if its extension fits, the content is not recognised, or no
// extension of the same kind (audio, video or image, see IsAudioFile, IsVideoFile and
// IsImageFile) fits: a rename never changes how the file is treated. The result is lower
// case; an extension that differs only in case fits.
func ContentExt(name string, head []byte) string {
	f, ok := sniffFormat(head)
	if !ok {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(name))
	if slices.Contains(f.exts, ext) {
		return ""
	}
	var want string
	switch {
	case IsAudioFile(name):
		want = f.audio
	case IsVideoFile(name):
		want = f.video
	case IsImageFile(name):
		want = f.image
	}
	if want == "" || !sameKind(name, "x"+want) {
		return ""
	}
	return want
}

// sameKind reports whether a and b have extensions of the same media kind.
func sameKind(a, b string) bool {
	return IsAudioFile(a) == IsAudioFile(b) && IsVideoFile(a) == IsVideoFile(b) && IsImageFile(a) == IsImageFile(b)
}

// ReadHead returns the first SniffLen bytes of the file at path (fewer if it is shorter).
func ReadHead(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, SniffLen)
	n, err := io.ReadFull(f, head)
	if err == io.ErrUnexpectedEOF || err == io.EOF {
		err = nil
	}
	return head[:n], err
}

// wavPCM reports whether head, a RIFF WAVE file whose "fmt " chunk comes first (as
// usual), holds uncompressed audio: PCM, IEEE float or the extensible format. A WAV
// wrapping MP3 (format 0x0055) or another codec is no ".wav" in all but name: its
// extension (often .mp3) is left alone.
func wavPCM(head []byte) bool {
	if len(head) < 22 || string(head[12:16]) != "fmt " {
		return false
	}
	switch uint16(head[20]) | uint16(head[21])<<8 {
	case 0x0001, 0x0003, 0xFFFE:
		return true
	}
	return false
}
