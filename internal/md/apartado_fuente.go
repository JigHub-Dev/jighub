package md

// Los apartados de un Markdown sin pintar: para leer o cambiar uno solo de una página larga de la wiki. Cuentan los encabezados
// con «#» fuera de los bloques de código; los subrayados con «===» no.

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// SourceSection es un apartado: desde su encabezado hasta el siguiente de su nivel o de uno superior.
type SourceSection struct {
	Start, End int // bytes del texto
	Level      int
	Title      string // como está escrito, sin las almohadillas
}

var (
	sourceHeading = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))??(?:[ \t]+#+)?[ \t]*\r?$`)
	sourceFence   = regexp.MustCompile("^ {0,3}(```+|~~~+)")
	sourceLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
)

// SourceSections son los apartados de src, por orden.
func SourceSections(src string) []SourceSection {
	var out []SourceSection
	fence := ""
	for at := 0; at < len(src); {
		next := len(src)
		line := src[at:]
		if i := strings.IndexByte(line, '\n'); i >= 0 {
			line, next = line[:i], at+i+1
		}
		switch m := sourceFence.FindStringSubmatch(line); {
		case fence != "":
			// Cierra una valla del mismo signo, igual de larga o más, sin nada detrás.
			if m != nil && strings.HasPrefix(m[1], fence) && strings.TrimSpace(line) == m[1] {
				fence = ""
			}
		case m != nil:
			fence = m[1]
		default:
			if h := sourceHeading.FindStringSubmatch(line); h != nil {
				out = append(out, SourceSection{Start: at, End: len(src), Level: len(h[1]), Title: strings.TrimSpace(h[2])})
			}
		}
		at = next
	}
	for i := range out {
		for _, later := range out[i+1:] {
			if later.Level <= out[i].Level {
				out[i].End = later.Start
				break
			}
		}
	}
	return out
}

// FindSection son los apartados que se llaman name: el texto del encabezado o su ancla («#instalar»), sin mayúsculas ni
// tildes. Con dos iguales, «instalar-1» es el segundo, como sus anclas.
func FindSection(all []SourceSection, name string) []SourceSection {
	want := sectionKey(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(name), "#"), idPrefix))
	if want == "" {
		return nil
	}
	var found []SourceSection
	for _, s := range all {
		if sectionKey(s.Title) == want {
			found = append(found, s)
		}
	}
	if len(found) > 0 {
		return found
	}
	seen := map[string]int{}
	for _, s := range all {
		key := sectionKey(s.Title)
		if n := seen[key]; n > 0 && key+"-"+strconv.Itoa(n) == want {
			return []SourceSection{s}
		}
		seen[key]++
	}
	return nil
}

func sectionKey(title string) string {
	title = sourceLink.ReplaceAllString(title, "$1")
	folded, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn))), strings.ToLower(title))
	if err != nil {
		return ""
	}
	return strings.Join(strings.FieldsFunc(folded, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "-")
}
