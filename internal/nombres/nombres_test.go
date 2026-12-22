package nombres

import "testing"

func TestHidden(t *testing.T) {
	for _, ok := range []string{
		"informe final.pdf", "ñandú.tar.gz", "می\u200cروم.txt", "خانه\u200cها", "क\u094d\u200dष.md", "ന\u0d4d\u200d",
		"\U0001F468\u200d\U0001F469\u200d\U0001F467.png", "\U0001F3F3\ufe0f\u200d\U0001F308", "\U0001F469\U0001F3FD\u200d\U0001F4BB",
		"\u2764\ufe0f.txt", "1\ufe0f\u20e3", "漢字.txt", "한글.txt",
	} {
		if Hidden(ok) {
			t.Errorf("%+q debía pasar", ok)
		}
	}
	for _, bad := range []string{
		"a\x00", "a\nb", "manual\u202efdp.exe", "a\u2066b", "a\u200eb", "a\u061cb", "a\u200bb", "a\ufeffb", "a\u2028b",
		"a\u200cb", "a\u200db", "\u200d", "می\u200c", "a\u200cر", "\U0001F468\u200d", "a\u3164b", "a\u115fb", "a\uffa0b", "a\u2800b",
		"a\ufe0fb", "a\ufe00", "漢\U000E0100", "a\u034fb", "a\u180bb", "a\U000E0041",
	} {
		if !Hidden(bad) {
			t.Errorf("%+q debía rechazarse", bad)
		}
	}
}
