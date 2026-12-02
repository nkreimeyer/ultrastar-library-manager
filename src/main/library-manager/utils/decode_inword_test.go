package utils

import (
	"strings"
	"testing"
	"unicode"
)

// TestDecodeTxtGreekCyrillicInWord: an isolated Greek or Cyrillic letter next to an ASCII
// letter is real UTF-8 (a look-alike typed into romanized lyrics), unless its CP1252 reading
// is a letter followed by punctuation that ordinary text has after a letter.
func TestDecodeTxtGreekCyrillicInWord(t *testing.T) {
	const notes = "#TITLE:T\n#ARTIST:A\n#LANGUAGE:Japanese\n"
	tests := []struct {
		name        string
		raw         string
		wantEnc     string
		wantProblem string // substring; "" = no Problem
		wantText    string
	}{
		{"Cyrillic е inside a word", notes + ": 0 1 2 tеi\nE\n", EncUTF8, "", "tеi"},
		{"Cyrillic е at the end of a syllable", notes + ": 0 1 2 dе\r\nE\n", EncUTF8, "", "dе\n"},
		{"Cyrillic е at the start of a syllable", notes + ": 0 1 2 еn\nE\n", EncUTF8, "", "еn"},
		{"Cyrillic Я before a Latin word", "#TITLE:T\n#ARTIST:ЯeaL\n: 0 1 2 a\nE\n", EncUTF8, "", "ЯeaL"},
		{"Greek α inside a word", notes + ": 0 1 2 xαy\nE\n", EncUTF8, "", "xαy"},
		// Not next to an ASCII letter: still doubtful.
		{"Cyrillic е between blanks", notes + ": 0 1 2  е \nE\n", EncUTF8, "isolated ones", ""},
		{"Cyrillic е after a digit", notes + ": 0 1 2 1е\nE\n", EncUTF8, "isolated ones", ""},
		// Cyrillic і (D1 96) is CP1252 "Ñ–": a Spanish capital and a dash.
		{"Cyrillic і reads as Ñ and a dash", notes + ": 0 1 2 Aіb\nE\n", EncUTF8, "isolated ones", ""},
		// U+0252 (C9 92) is Latin: CP1252 "JOSÉ’s".
		{"Latin Extended-B stays accidental", "#TITLE:JOS\xC9\x92s\n", EncUTF8, "isolated ones", ""},
		// Combining marks are no letters.
		{"combining mark after a letter", "#TITLE:a\xCC\x81b\n", EncUTF8, "isolated ones", ""},
		// In a file that is not UTF-8, the look-alike is UTF-8 evidence: mixed.
		{"look-alike in CP1252 text", "#TITLE:\xE9 t\xD0\xB5i\n", EncCP1252, "mixes UTF-8", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := DecodeTxt([]byte(tt.raw))
			if d.Encoding != tt.wantEnc {
				t.Errorf("Encoding = %q, want %q (Problem %q)", d.Encoding, tt.wantEnc, d.Problem)
			}
			switch {
			case tt.wantProblem == "" && d.Problem != "":
				t.Errorf("unexpected Problem %q", d.Problem)
			case tt.wantProblem != "" && !strings.Contains(d.Problem, tt.wantProblem):
				t.Errorf("Problem = %q, want it to contain %q", d.Problem, tt.wantProblem)
			}
			if tt.wantText != "" && !strings.Contains(d.Text, tt.wantText) {
				t.Errorf("Text = %q, want it to contain %q", d.Text, tt.wantText)
			}
		})
	}
}

// TestCP1252InWordPunct pins every continuation byte of the punctuation table, so each
// entry decides one case: a Cyrillic or Greek letter with that second byte between ASCII letters.
func TestCP1252InWordPunct(t *testing.T) {
	punct := "\x82\x84\x85\x8B\x91\x92\x93\x94\x96\x97\x99\x9B\xA0\xA9\xAB\xAD\xAE\xB4\xB7\xBB"
	for b := 0x80; b <= 0xBF; b++ {
		want := strings.IndexByte(punct, byte(b)) < 0
		for _, lead := range []byte{0xCE, 0xCF, 0xD0, 0xD1} {
			raw := []byte{'a', lead, byte(b), 'b'}
			r := []rune(string(raw[1:3]))[0]
			if !unicode.IsLetter(r) || !unicode.In(r, unicode.Greek, unicode.Cyrillic) {
				continue
			}
			if got := greekOrCyrillicInWord(raw, 1); got != want {
				t.Errorf("greekOrCyrillicInWord(% X) = %v, want %v", raw, got, want)
			}
		}
	}
}

// TestUTF8SequencesInWord checks the neighbours of inWord at the start and end of the data.
func TestUTF8SequencesInWord(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{"\xD0\xB5x", true},
		{"\xD0\xB5 ", false},
		{"x\xD0\xB5", true},
		{" \xD0\xB5", false},
		{"ab \xD0\xB5 .", false}, // the letters two bytes away do not count
		{"\xD0\xB5", false},
	}
	for _, tt := range tests {
		seqs := utf8Sequences([]byte(tt.raw))
		if len(seqs) != 1 || seqs[0].inWord != tt.want {
			t.Errorf("utf8Sequences(%q) = %+v, want one sequence with inWord %v", tt.raw, seqs, tt.want)
		}
	}
}

func TestIsASCIILetter(t *testing.T) {
	for b := 0; b < 0x80; b++ {
		want := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		if got := isASCIILetter(byte(b)); got != want {
			t.Errorf("isASCIILetter(%q) = %v, want %v", rune(b), got, want)
		}
	}
}
