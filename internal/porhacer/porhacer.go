// Package porhacer lista los TODO y FIXME del código de un @N: dónde están y qué cambio, agente y persona escribieron cada uno
// (docs/diseno/CODIGO-POR-HACER.md). Se busca al pedirlo con el índice de texto de la búsqueda; no se guarda nada.
package porhacer

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/claves"
	"jighub/internal/codesearch"
	"jighub/internal/jigd"
)

const (
	// MaxMarks son las líneas que se recogen; con más, la respuesta lo dice.
	MaxMarks = 500
	// PageSize son las que salen por página.
	PageSize = 40
	// MaxSigned son los archivos de una página cuya autoría se pide.
	MaxSigned = 20
	// signWall es lo que se gasta como mucho en pedir autorías.
	signWall = 10 * time.Second
	maxText  = 200 // runas de cada línea
)

// Tags son las marcas que se buscan.
var Tags = []string{"TODO", "FIXME"}

var tagRE = regexp.MustCompile(`\b(TODO|FIXME)\b(?:\(([^()\n]{1,40})\))?`)

// Mark es una línea con TODO o FIXME.
type Mark struct {
	Path  string
	Line  int
	Tag   string // TODO | FIXME
	Owner string // lo que va entre paréntesis: TODO(ana)
	Text  string // la línea sin la sangría, con las claves reconocidas tapadas
	// Tx es el cambio que escribió la línea; 0 si no se supo. Agent, Human y At, de él.
	Tx    uint64
	Agent string
	Human string
	At    time.Time
}

// Matcher es la búsqueda de una marca, o de las dos con tag vacío; false si tag no es una de Tags.
func Matcher(tag string) (*codesearch.Matcher, bool) {
	pattern := "TODO|FIXME"
	if tag != "" {
		if tag != "TODO" && tag != "FIXME" {
			return nil, false
		}
		pattern = tag
	}
	// El patrón es nuestro: vale aunque la instalación tenga apagadas las expresiones regulares de quien busca.
	m, err := codesearch.Compile(codesearch.Options{Pattern: pattern, Regex: true, CaseSensitive: true, Word: true})
	return m, err == nil
}

// InDir deja los archivos de la carpeta dir (o el archivo dir); con "", todos.
func InDir(files []codesearch.File, dir string) []codesearch.File {
	if dir == "" {
		return files
	}
	out := make([]codesearch.File, 0, len(files))
	for _, f := range files {
		if f.Path == dir || strings.HasPrefix(f.Path, dir+"/") {
			out = append(out, f)
		}
	}
	return out
}

// Collect saca las marcas de lo que encontró la búsqueda, por orden de ruta y línea, hasta MaxMarks. more dice que hay más.
func Collect(res codesearch.Result) (marks []Mark, more bool) {
	more = res.Cut
	for _, f := range res.Files {
		more = more || f.Found.Capped
		for _, b := range f.Found.Blocks {
			for _, line := range b {
				if !line.Hit {
					continue
				}
				if len(marks) == MaxMarks {
					return marks, true
				}
				m := Mark{Path: f.Path, Line: line.N}
				text := strings.TrimSpace(claves.Redact(line.Text))
				if at := tagRE.FindStringSubmatch(text); at != nil {
					m.Tag, m.Owner = at[1], strings.TrimSpace(at[2])
				}
				cut := line.CutR // la búsqueda ya recorta las líneas largas
				if utf8.RuneCountInString(text) > maxText {
					text, cut = string([]rune(text)[:maxText]), true
				}
				if line.CutL {
					text = "…" + text
				}
				if cut {
					text += "…"
				}
				m.Text = text
				marks = append(marks, m)
			}
		}
	}
	return marks, more
}

// Sign pone en cada marca el cambio que escribió su línea en @tx, pidiendo la autoría de los primeros MaxSigned archivos. Dice si
// quedó alguna sin firmar.
func Sign(ctx context.Context, marks []Mark, tx uint64, blame func(ctx context.Context, path string, tx uint64) (jigd.BlameResult, error)) (partial bool) {
	ctx, cancel := context.WithTimeout(ctx, signWall)
	defer cancel()
	asked := map[string][]jigd.BlameRange{}
	for i := range marks {
		m := &marks[i]
		ranges, done := asked[m.Path]
		if !done {
			if len(asked) == MaxSigned || ctx.Err() != nil {
				partial = true
				continue
			}
			if res, err := blame(ctx, m.Path, tx); err == nil {
				ranges = res.Ranges
			}
			asked[m.Path] = ranges
		}
		signed := false
		for _, rg := range ranges {
			if m.Line < rg.From || m.Line > rg.To || rg.Tx == nil {
				continue
			}
			m.Tx, m.Agent, signed = *rg.Tx, rg.Agent, true
			if rg.Human != nil {
				m.Human = *rg.Human
			}
			if rg.TimeUnixMs > 0 {
				m.At = time.UnixMilli(rg.TimeUnixMs).UTC()
			}
			break
		}
		partial = partial || !signed
	}
	return partial
}
