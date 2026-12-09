package songtxt

import "testing"

func TestKnownTag(t *testing.T) {
	for _, k := range []string{"ARTIST", "title", " Mp3 ", "AUDIO", "VOCALS", "DUETSINGERP1", "P2", "MEDLEYSTARTBEAT", "PROVIDEDBY", "YOUTUBE", "ENCODING", "COVERURL"} {
		if !KnownTag(k) {
			t.Errorf("KnownTag(%q) = false", k)
		}
	}
	for _, k := range []string{"", "MYNOTE", "ARTISTS", "UPDATED", "#ARTIST", "ARTIST:"} {
		if KnownTag(k) {
			t.Errorf("KnownTag(%q) = true", k)
		}
	}
}
