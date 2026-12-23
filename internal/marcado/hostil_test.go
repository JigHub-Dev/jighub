package marcado

import (
	"strings"
	"testing"
)

var converters = map[string]func([]byte) []byte{"rst": FromRST, "adoc": FromAsciiDoc, "org": FromOrg}

// Una línea de solo blancos que no son el espacio (un « \u00a0» pegado de una web) no deja a nadie dando vueltas.
func TestLineasDeBlancosRaros(t *testing.T) {
	for _, src := range []string{" \u00a0", "a\n\n \u00a0\nb", " \f", " \v\nx", "  \u2003", "[source]\n \u00a0\n", "* a\n \u00a0\n"} {
		for _, convert := range converters {
			convert([]byte(src))
		}
	}
}

// Lo que sale no crece con el cuadrado de lo que entra.
func TestSalidaProporcionada(t *testing.T) {
	for name, src := range map[string]string{
		"viñeta muy sangrada": strings.Repeat(" ", 100_000) + "- x::\n" + strings.Repeat(" y\n", 20_000),
		"racha de comillas":   ".. code::\n\n   " + strings.Repeat("`", 500_000) + "\n",
		"celda repartida":     "|===\n|a\n" + strings.Repeat("b\n", 200_000) + "|===\n",
	} {
		for format, convert := range converters {
			if n := len(convert([]byte(src))); n > 40*len(src) {
				t.Errorf("%s en %s: %d bytes de %d", name, format, n, len(src))
			}
		}
	}
}

func FuzzConverters(f *testing.F) {
	f.Add("Título\n=====\n\n.. note:: a\n   b\n\n- uno::\n\n   x\n.. |a| image:: b.png\n\n|a|_ `c <d>`__ e_\n")
	f.Add("= T\n:imagesdir: i\n[source,go]\n----\nx\n----\n|===\n|a|b\nc\n|===\nimage::{imagesdir}[x,link=y] <<a,b>> +++x+++ http://a[b]\n")
	f.Add("* T\n#+begin_quote\n#+begin_src go\n`\n#+end_src\n| a | b |\n|---+---|\n: x\n- [X] [[a][b]] *c* =d=\n:PROPERTIES:\n:END:\n")
	f.Add(" \u00a0\n::\n \u2003")
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 1<<16 {
			return
		}
		for _, convert := range converters {
			convert([]byte(src))
		}
	})
}
