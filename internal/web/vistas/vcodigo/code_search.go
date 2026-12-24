package vcodigo

import (
	"context"
	"jighub/internal/web/vistas/vbase"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
)

// Query es una búsqueda ya separada en texto libre y filtros.
type Query struct {
	Text  string
	Paths []string
	Agent string
	Tag   string // etiqueta de la conversación (las del tronco: «urgente», «revisar»…)
	Task  string // nombre de la tarea que el agente declaró en jig
	Raw   string
	// AfterTx deja fuera de los cambios hallados en el índice los @N hasta él (0: todos). Lo pone la paleta.
	AfterTx uint64
}

// Terms son las palabras del texto libre en minúsculas.
func (q Query) Terms() []string {
	var out []string
	for _, t := range strings.Fields(strings.ToLower(q.Text)) {
		if utf8.RuneCountInString(t) >= 1 {
			out = append(out, t)
		}
	}
	return out
}

// Filtered dice si hay algún filtro puesto.
func (q Query) Filtered() bool {
	return len(q.Paths) > 0 || q.Agent != "" || q.Tag != "" || q.Task != ""
}

// FileHit es un archivo hallado por nombre.
type FileHit struct {
	Path string
	Last *vbase.LastChange
}

// CodeHit es un trozo de código hallado por jig.
type CodeHit struct {
	Path    string
	Start   int
	End     int
	Score   float64
	Snippet []string
	Last    *vbase.LastChange
	Href    string
}

// ChangeHit es un cambio hallado.
type ChangeHit struct {
	Tx     uint64
	Agent  string
	Motive string
	Task   string
	At     time.Time
	Href   string
	// Declared: subido con jig desde otro jig; aquí no se probó.
	Declared bool
	Aparte   string // como en vbase.TrunkRow
}

// SearchResults reúne todo lo hallado.
type SearchResults struct {
	Query    Query
	Jump     uint64 // si la consulta es un @N que existe
	Files    []FileHit
	FileMore int  // archivos que coinciden y no se muestran
	FileCut  bool // además hay otros que ni se miraron: no se sabe cuántos quedan fuera
	Code     []CodeHit
	Changes  []ChangeHit
	Agents   []string
	Tasks    []string
	Pending  bool     // el índice de rutas aún no llega a la punta
	Unknown  []string // etiquetas del filtro que no existen en este proyecto
	Err      string
}

// failed deja dicho que una parte de la búsqueda no se pudo hacer: lo que no aparece puede existir.
func (r *SearchResults) Failed(ctx context.Context, err error) {
	slog.WarnContext(ctx, "búsqueda sin terminar", "error", err)
	r.Err = "Una parte de la búsqueda falló: pueden faltar resultados. Vuelve a buscar."
}

// SearchVM es el dato de la página de búsqueda.
type SearchVM struct {
	vbase.Page
	Base string
	Q    string
	Res  SearchResults
	Tip  uint64
	Otro string // el tronco que se pidió; la búsqueda solo cubre principal
	// Meaning: hay búsqueda por significado. AskedMeaning: se pidió (modo=significado) y no la hay.
	Meaning      bool
	AskedMeaning bool
}

const avisoSinSignificado = "La búsqueda por significado no está disponible en este servidor: jig no tiene el modelo listo."

// markSeg es un tramo de una línea, resaltado si coincide con alguna palabra buscada.
type MarkSeg struct {
	Text string
	Hit  bool
}

// markSegments parte una línea en tramos marcando las palabras buscadas (sin distinguir mayúsculas ni acentos de ASCII).
func MarkSegments(line string, terms []string) []MarkSeg {
	if len(terms) == 0 || line == "" {
		return []MarkSeg{{Text: line}}
	}
	low := strings.ToLower(line)
	if len(low) != len(line) { // minúsculas que cambian el largo en bytes: no se puede mapear, se deja sin marcar
		return []MarkSeg{{Text: line}}
	}
	hit := make([]bool, len(line))
	for _, t := range terms {
		if t == "" {
			continue
		}
		for from := 0; ; {
			i := strings.Index(low[from:], t)
			if i < 0 {
				break
			}
			for k := from + i; k < from+i+len(t); k++ {
				hit[k] = true
			}
			from += i + len(t)
		}
	}
	var out []MarkSeg
	start := 0
	for i := 1; i <= len(line); i++ {
		if i == len(line) || hit[i] != hit[start] {
			// no se corta en medio de un carácter UTF-8
			j := i
			for j < len(line) && !utf8.RuneStart(line[j]) {
				j++
			}
			out = append(out, MarkSeg{Text: line[start:j], Hit: hit[start]})
			start = j
			i = j
		}
	}
	return out
}
