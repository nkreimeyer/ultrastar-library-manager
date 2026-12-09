package songtxt

import "strings"

// knownTags are the header tags Melody Mania (UltraStar Play) reads without the warning
// "Unknown header field": the cases of UltraStarSongParser.ApplyOptionalHeaderField, the
// aliases of its NormalizeHeaderFieldKeys (MP3, WEBSITE, INSTRUMENTALAUDIO, VOCALSAUDIO,
// AUDIOGAP, DUETSINGERP1/2) and the legacy tags it accepts silently. They include every tag
// of the format specification 1.0–1.2 and those UltraStar Deluxe reads.
var knownTags = map[string]bool{}

func init() {
	for _, t := range strings.Fields(`
		ARTIST TITLE BPM GAP VERSION
		AUDIO MP3 AUDIOURL WEBSITE VOCALS VOCALSAUDIO INSTRUMENTAL INSTRUMENTALAUDIO AUDIOGAP
		VIDEO VIDEOURL VIDEOGAP COVER COVERURL BACKGROUND BACKGROUNDURL
		EDITION GENRE TAGS LANGUAGE YEAR START END
		PREVIEWSTART PREVIEWEND MEDLEYSTART MEDLEYEND MEDLEYSTARTBEAT MEDLEYENDBEAT CALCMEDLEY
		P1 P2 DUETSINGERP1 DUETSINGERP2
		ALBUM AUTHOR AUDIOAUTHOR AUDIOLICENSE AUDIOSOURCE BACKGROUNDAUTHOR BACKGROUNDLICENSE BACKGROUNDSOURCE
		COMMENT CREATOR ENCODING FIXER LENGTH NOTESGAP PROVIDEDBY RELATIVE RESOLUTION SOURCE YOUTUBE`) {
		knownTags[t] = true
	}
}

// KnownTag reports whether key (a header tag's name, without "#" and ":"; case and
// surrounding blanks ignored) is one Melody Mania knows.
func KnownTag(key string) bool {
	return knownTags[strings.ToUpper(strings.TrimSpace(key))]
}
