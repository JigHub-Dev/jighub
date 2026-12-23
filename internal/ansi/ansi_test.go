package ansi

import (
	"strings"
	"testing"
)

func TestHTML(t *testing.T) {
	for in, want := range map[string]string{
		"a <b> & c":                               "a &lt;b&gt; &amp; c",
		"\x1b[32mok\x1b[0m fin":                   `<span class="ansi-2">ok</span> fin`,
		"\x1b[1;91mmal\x1b[m":                     `<span class="ansi-9 ansi-b">mal</span>`,
		"\x1b[38;5;3mx\x1b[38;5;200my\x1b[39mz":   `<span class="ansi-3">x</span><span class="ansi-3">y</span>z`,
		"\x1b[38;2;1;2;3mrgb":                     "rgb",
		"10%\r50%\r100%\r\nfin\r\n":               "100%\nfin\n",
		"\x1b]8;;https://x\x07enlace\x1b]8;;\x07": "enlace",
		"\x1b[2Klimpia\x07\b":                     "limpia",
		"cortado \x1b[3":                          "cortado 3",
		"\x1b[31muna\ndos":                        "<span class=\"ansi-1\">una</span>\n<span class=\"ansi-1\">dos</span>",
	} {
		if got := HTML(in); got != want {
			t.Errorf("%q: %q, quería %q", in, got, want)
		}
	}
	if got := HTML(strings.Repeat("\x1b[31ma\x1b[0mb", maxSpans+10)); strings.Count(got, "<span") != maxSpans {
		t.Error("tope de tramos")
	}
	if got := Strip("\x1b[32mok\x1b[0m <b>\r\nfin"); got != "ok <b>\nfin" {
		t.Errorf("sin colores: %q", got)
	}
}
