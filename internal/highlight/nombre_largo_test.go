package highlight

import (
	"context"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"jighub/internal/notebook"
)

// Ataque: el nombre de lenguaje lo escribe quien hizo el cuaderno o el markdown; uno enorme no llega a chroma.
func TestHugeLanguageNameNeverReachesChroma(t *testing.T) {
	var got []string
	real := findLexer
	findLexer = func(lang string) chroma.Lexer { got = append(got, lang); return real(lang) }
	t.Cleanup(func() { findLexer = real })

	huge := strings.Repeat("h", 200_000)
	nb, err := notebook.Parse([]byte(`{"nbformat":4,"nbformat_minor":5,"metadata":{"language_info":{"name":"` + huge + `"}},` +
		`"cells":[{"cell_type":"code","source":"a < b","metadata":{},"outputs":[]}]}`))
	if err != nil || len(nb.Lang) != len(huge) || len(nb.Cells) != 1 {
		t.Fatalf("el cuaderno no trae el nombre entero: %v", err)
	}
	ctx := context.Background()
	for from, r := range map[string]Result{
		"cuaderno": LinesLang(ctx, nb.Lang, []byte(nb.Cells[0].Source)),
		"markdown": ByLanguage(huge, []byte("a < b")),
		"41 bytes": LinesLang(ctx, strings.Repeat("h", maxLangName+1), []byte("a < b")),
	} {
		if !r.Plain || r.Busy || len(r.Lines) != 1 || r.Lines[0] != "a &lt; b" {
			t.Errorf("%s: el texto no sale tal cual: plain=%v busy=%v líneas=%d", from, r.Plain, r.Busy, len(r.Lines))
		}
	}
	if len(got) != 0 {
		t.Errorf("llegaron %d nombres demasiado largos a chroma", len(got))
	}
	if r := LinesLang(ctx, "python", []byte("import os")); r.Plain || len(got) != 1 {
		t.Errorf("un nombre normal no llegó a chroma: plain=%v llamadas=%d", r.Plain, len(got))
	}
}

// El tope no deja fuera ningún nombre ni alias que chroma conozca.
func TestMaxLangNameFitsEveryLexer(t *testing.T) {
	for _, n := range lexers.Names(true) {
		if len(n) > maxLangName {
			t.Errorf("%q mide %d", n, len(n))
		}
	}
}
