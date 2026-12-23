package ansi

import (
	"strings"
	"testing"
)

func FuzzHTML(f *testing.F) {
	f.Add("\x1b[1;38;5;9mx\x1b[0m\r\ny\rz \x1b]8;;http://a\x07b\x1b]0;t\x1b\\c\x1b(")
	f.Add(strings.Repeat("\x1b]", 5000) + "fin")
	f.Add("\x1b[38;2;1\x1b[48;5\x1b[" + strings.Repeat(";", 80) + "m<script>\x9b\xff")
	f.Fuzz(func(t *testing.T, log string) {
		if out := HTML(log); strings.Contains(out, "<script") || strings.Contains(out, "\x1b") {
			t.Fatalf("sale sin limpiar: %q", out)
		}
		if out := Strip(log); strings.ContainsAny(out, "\x1b\r\x07") {
			t.Fatalf("quedan controles: %q", out)
		}
	})
}
