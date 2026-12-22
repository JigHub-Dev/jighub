package symbols

import (
	"regexp"
	"sort"
	"strings"
)

var reIdent = regexp.MustCompile(`[\p{L}_$][\p{L}\p{N}_$]*`)

func maskOf(lang string) (maskCfg, bool) {
	switch lang {
	case JavaScript, TypeScript:
		return maskJS, true
	case C, Cpp:
		return maskC, true
	case Java:
		return maskJava, true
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
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if lang == Go {
		return goIdents(text)
	}
	if cfg, ok := maskOf(lang); ok {
		text = mask(text, cfg)
	}
	var out []Ident
	for i, line := range strings.Split(text, "\n") {
		for _, m := range reIdent.FindAllStringIndex(line, -1) {
			out = append(out, Ident{Name: line[m[0]:m[1]], Line: i + 1, Col: runeCol(line, m[0])})
		}
	}
	return out
}

// Words son los identificadores distintos de una lista, ordenados. Es lo que se guarda para buscar referencias.
func Words(ids []Ident) []string {
	seen := make(map[string]struct{}, len(ids)/2)
	for _, id := range ids {
		seen[id.Name] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for w := range seen {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}
