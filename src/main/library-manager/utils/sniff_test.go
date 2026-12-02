package utils

import (
	"os"
	"path/filepath"
	"testing"
)

// head pads prefix to SniffLen bytes.
func head(prefix string) []byte {
	b := make([]byte, SniffLen)
	copy(b, prefix)
	return b
}

func TestContentExt(t *testing.T) {
	const (
		jpeg = "\xFF\xD8\xFF\xE0\x00\x10JFIF"
		png  = "\x89PNG\r\n\x1a\n"
		mkv  = "\x1A\x45\xDF\xA3\x01\x00\x00\x00\x00\x00\x00\x1F\x42\x86\x81\x01\x42\x82\x88matroska"
		webm = "\x1A\x45\xDF\xA3\x01\x00\x00\x00\x00\x00\x00\x1F\x42\x86\x81\x01\x42\x82\x84webm"
		asf  = "\x30\x26\xB2\x75\x8E\x66\xCF\x11"
	)
	tests := []struct {
		name, head, want string
	}{
		// Images.
		{"cover.jpg", png, ".png"},
		{"cover.JPG", png, ".png"},
		{"cover.jpg", "RIFF\x10\x00\x00\x00WEBPVP8 ", ".webp"},
		{"bg.png", jpeg, ".jpg"},
		{"bg.png", "GIF89a", ".gif"},
		{"bg.png", "BM\x36\x00\x00\x00\x00\x00\x00\x00", ".bmp"},
		{"bg.png", "BM is no bitmap header", ""},
		{"cover.jpeg", jpeg, ""},
		{"cover.jfif", jpeg, ""},
		// Videos.
		{"v.mp4", "RIFF\x10\x00\x00\x00AVI LIST", ".avi"},
		{"v.mp4", mkv, ".mkv"},
		{"v.webm", mkv, ".mkv"},
		{"v.avi", webm, ".webm"},
		{"v.mkv", webm, ""}, // WebM is Matroska
		{"v.avi", "\x00\x00\x00\x20ftypisom", ".mp4"},
		{"v.flv", "\x00\x00\x00\x20ftypisom", ".mp4"},
		{"v.mov", "\x00\x00\x00\x20ftypisom", ""},
		{"v.avi", "FLV\x01\x05", ".flv"},
		{"v.avi", "\x00\x00\x01\xBA\x44", ".mpg"},
		{"v.mpeg", "\x00\x00\x01\xB3\x14", ""},
		{"v.avi", asf, ".wmv"},
		{"v.mp4", "\x47\x40\x11\x10 transport stream", ""}, // .ts is no video extension here
		// Audio.
		{"a.mp3", "RIFF\x10\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00", ".wav"}, // PCM
		{"a.mp3", "RIFF\x10\x00\x00\x00WAVEfmt \x12\x00\x00\x00\x03\x00", ".wav"}, // float
		{"a.mp3", "RIFF\x10\x00\x00\x00WAVEfmt \x28\x00\x00\x00\xFE\xFF", ".wav"}, // extensible
		{"a.mp3", "RIFF\x10\x00\x00\x00WAVEfmt \x1E\x00\x00\x00\x55\x00", ""},     // MP3 in a WAV
		{"a.mp3", "RIFF\x10\x00\x00\x00WAVEJUNK\x10\x00\x00\x00\x01\x00", ""},     // fmt not first
		{"a.mp3", "RIFF\x10\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x01", ""},     // 0x0101
		{"a.mp3", "\x00\x00\x00\x20ftypM4A ", ".m4a"},
		{"a.m4a", "\x00\x00\x00\x20ftypM4A ", ""},
		{"a.mp3", "OggS\x00\x02", ".ogg"},
		{"a.opus", "OggS\x00\x02", ""},
		{"a.mp3", "fLaC\x00\x00", ".flac"},
		{"a.mp3", asf, ".wma"},
		{"a.mp3", mkv, ".mka"},
		{"a.ogg", "\xFF\xFB\x90\x64", ".mp3"}, // MPEG-1 Layer III
		{"a.mp3", "\xFF\xFD\xC4\x04", ""},     // MPEG-1 Layer II in .mp3: fixaudio converts it
		{"a.mp3", "\xFF\xF1\x50\x80", ".aac"}, // ADTS
		{"a.mp3", "\xFF\xEB\x90\x64", ""},     // reserved MPEG version
		{"a.mp3", "ID3\x04\x00", ""},          // a tag may precede MP3 or AAC
		{"a.mp3", "\x00\x00\x00\x20ftypisom", ".m4a"},
		// A rename never changes the kind.
		{"a.mp3", "RIFF\x10\x00\x00\x00AVI LIST", ""}, // AVI has no audio extension
		{"v.mp4", "RIFF\x10\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00", ""},
		{"cover.jpg", "\x00\x00\x00\x20ftypisom", ""},
		{"v.mp4", jpeg, ""},
		{"notes.txt", png, ""},
		// Unknown or short content.
		{"cover.jpg", "unknown content", ""},
	}
	for _, tt := range tests {
		if got := ContentExt(tt.name, head(tt.head)); got != tt.want {
			t.Errorf("ContentExt(%q, %q) = %q, want %q", tt.name, tt.head, got, tt.want)
		}
	}
	if got := ContentExt("cover.jpg", []byte(png)[:8]); got != "" {
		t.Errorf("a head of %d bytes gave %q, want none", len(png), got)
	}
	if got := ContentExt("a.mp3", []byte("RIFF\x10\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00")); got != ".wav" {
		t.Errorf("a WAV head of exactly 22 bytes gave %q, want .wav", got)
	}
	if got := ContentExt("cover.jpg", []byte(png+"1234")); got != ".png" {
		t.Errorf("a 12-byte head gave %q, want .png", got)
	}
}

func TestReadHead(t *testing.T) {
	dir := t.TempDir()
	short := filepath.Join(dir, "short")
	long := filepath.Join(dir, "long")
	if err := os.WriteFile(short, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(long, make([]byte, 3*SniffLen), 0o644); err != nil {
		t.Fatal(err)
	}
	if h, err := ReadHead(short); err != nil || string(h) != "abc" {
		t.Errorf("short file: %q, %v", h, err)
	}
	if h, err := ReadHead(long); err != nil || len(h) != SniffLen {
		t.Errorf("long file: %d bytes, %v; want %d", len(h), err, SniffLen)
	}
	if h, err := ReadHead(filepath.Join(dir, "empty")); err == nil {
		t.Errorf("missing file: %q, no error", h)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if h, err := ReadHead(empty); err != nil || len(h) != 0 {
		t.Errorf("empty file: %q, %v", h, err)
	}
}
