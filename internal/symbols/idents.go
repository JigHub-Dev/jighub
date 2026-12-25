package symbols

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"jighub/internal/ajeno"
)

func maskOf(lang string) (maskCfg, bool) {
	switch lang {
	case JavaScript, TypeScript:
		return maskJS, true
	case C, Cpp:
		return maskC, true
	case Java:
		return maskJava, true
	case CSharp:
		return maskCSharp, true
	case Kotlin:
		return maskKotlin, true
	case Swift:
		return maskSwift, true
	case Rust:
		return maskRust, true
	case PHP:
		return maskPHP, true
	case Python:
		return maskPython, true
	case Ruby:
		return maskRuby, true
	case Shell:
		return maskShell, true
	}
	return maskCfg{}, false
}

// Idents devuelve todos los identificadores del archivo fuera de comentarios y cadenas, con su posición.
func Idents(lang string, src []byte) []Ident {
	var out []Ident
	eachIdent(lang, normalize(src), func(name string, line, col int) { out = append(out, Ident{Name: name, Line: line, Col: col}) })
	return out
}

// normalize deja los finales de línea en `\n`.
func normalize(src []byte) string {
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

// eachIdent recorre los identificadores uno a uno: un archivo de 1 MiB puede tener medio millón, y juntarlos en una lista
// cuesta decenas de MB.
func eachIdent(lang, text string, yield func(name string, line, col int)) {
	if lang == Go {
		goIdents(text, yield)
		return
	}
	if cfg, ok := maskOf(lang); ok {
		text = mask(text, cfg)
	}
	for n := 1; ; n++ {
		line, rest, more := strings.Cut(text, "\n")
		start, startCol, col := -1, 0, 0
		for i, r := range line {
			col++
			letter := r == '_' || r == '$' || unicode.IsLetter(r)
			switch {
			case start < 0 && letter:
				start, startCol = i, col
			case start >= 0 && !letter && !unicode.IsNumber(r):
				yield(line[start:i], n, startCol)
				start = -1
			}
		}
		if start >= 0 {
			yield(line[start:], n, startCol)
		}
		if !more {
			return
		}
		text = rest
	}
}

// WordsIn son las palabras distintas de un archivo: lo mismo que Words(Idents(…)) sin la lista intermedia.
func WordsIn(lang string, src []byte) []string {
	out, _ := wordsChecked(lang, src)
	return out
}

func wordsChecked(lang string, src []byte) ([]string, error) {
	return ajeno.Analizar(context.Background(), "symbols.words", len(src), ajeno.Tope, ajeno.Plazo, func() ([]string, error) { return wordsInHere(lang, src), nil })
}

func wordsInHere(lang string, src []byte) []string {
	seen := map[string]struct{}{}
	eachIdent(lang, normalize(src), func(name string, _, _ int) { seen[name] = struct{}{} })
	return sortedKeys(seen)
}

// Words son los identificadores distintos de una lista, ordenados. Es lo que se guarda para buscar referencias.
func Words(ids []Ident) []string {
	seen := make(map[string]struct{}, len(ids)/2)
	for _, id := range ids {
		seen[id.Name] = struct{}{}
	}
	return sortedKeys(seen)
}

func sortedKeys(seen map[string]struct{}) []string {
	out := make([]string, 0, len(seen))
	for w := range seen {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}
