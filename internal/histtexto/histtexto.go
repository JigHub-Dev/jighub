// Package histtexto busca en qué @N se añadió o se quitó un texto (docs/diseno/QUIEN-PUSO-UN-TEXTO.md): recorre el tronco hacia atrás
// y cuenta, en el diff de cada cambio, las veces que sale en las líneas puestas y en las quitadas de cada archivo. Solo lee: `log`
// y `diff`.
package histtexto

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/codesearch"
	"jighub/internal/histlineas"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

const (
	// MinRunes y MaxBytes son el tamaño del texto que se busca.
	MinRunes = 3
	MaxBytes = 200
	// MaxLooked es cuántos cambios se miran por petición; MaxHits, cuántos se devuelven.
	MaxLooked = 200
	MaxHits   = 30
	// MaxFiles y MaxLines son lo que se enseña de cada cambio: archivos, y líneas de cada uno.
	MaxFiles = 20
	MaxLines = 4
	// MaxUnread es cuántos @N con algo sin leer se nombran.
	MaxUnread = 20

	maxPages = 40      // páginas de diff de un cambio
	maxDiff  = 4 << 20 // un diff de archivo mayor no se recorre
	maxRunes = 300     // de una línea larga se enseña el trozo de alrededor del texto
	logPage  = 100
	maxTime  = 8 * time.Second
	// maxEmptyPages es cuántas páginas de historia sin ningún registro se siguen por petición.
	maxEmptyPages = 10
)

// Gate reparte los recorridos a la vez: cada uno son cientos de peticiones seguidas a jig.
var Gate = tope.New(4, 1, 5*time.Second)

// ErrText es un texto que no se busca.
var ErrText = errors.New("escribe de 3 caracteres a 200 bytes en una línea, o un bloque de hasta 40 líneas y 2000 bytes") // idioma: no: API (la web escribe el suyo)

// Check dice si text se puede buscar. Se busca tal cual, con sus espacios; con saltos de línea, como un bloque (bloque.go).
func Check(text string) error {
	if text = normalize(text); strings.Contains(text, "\n") {
		return checkBlock(text)
	}
	if len(text) > MaxBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || utf8.RuneCountInString(strings.TrimSpace(text)) < MinRunes {
		return ErrText
	}
	return nil
}

// ErrEmptyMatch es una expresión que coincide con nada: contaría en todas las líneas.
var ErrEmptyMatch = errors.New("la expresión no puede coincidir con el texto vacío") // idioma: no: API (la web escribe el suyo)

// ErrRegexLines es una expresión regular escrita en varias líneas: se busca línea a línea.
var ErrRegexLines = errors.New("la expresión regular se busca línea a línea: escríbela en una sola") // idioma: no: API (la web escribe el suyo)

// Regex compila text como expresión regular RE2, con los topes y el turno de la búsqueda de código. Distingue mayúsculas. El
// error es *codesearch.SyntaxError, ErrEmptyMatch o el de no haber hueco.
func Regex(ctx context.Context, text string) (*regexp.Regexp, error) {
	if MultiLine(text) {
		return nil, ErrRegexLines
	}
	m, err := codesearch.CompileFor(ctx, codesearch.Options{Pattern: text, Regex: true, CaseSensitive: true})
	if err != nil {
		return nil, err
	}
	if m.Re.MatchString("") {
		return nil, ErrEmptyMatch
	}
	return m.Re, nil
}

// found son las veces que sale lo buscado en s, y dónde empieza y cuánto mide la primera.
func (q Query) found(s string) (n, at, size int) {
	if q.Re == nil {
		if n = strings.Count(s, q.Text); n > 0 {
			at, size = strings.Index(s, q.Text), len(q.Text)
		}
		return n, at, size
	}
	for _, m := range q.Re.FindAllStringIndex(s, -1) {
		if m[1] == m[0] {
			continue
		}
		if n == 0 {
			at, size = m[0], m[1]-m[0]
		}
		n++
	}
	return n, at, size
}

// prefix es un literal que toda coincidencia lleva: un diff sin él no se mira.
func (q Query) prefix() string {
	if q.Re == nil {
		return q.Text
	}
	p, _ := q.Re.LiteralPrefix()
	return p
}

// Source es lo que se lee de jig (*jigd.Client).
type Source interface {
	LogQuery(ctx context.Context, project string, q jigd.LogQuery) (jigd.LogPage, error)
	DiffPage(ctx context.Context, project string, tx uint64, path string, from int) (jigd.Diff, error)
	// ReadFile solo se usa al buscar varias líneas.
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// Query es lo que se busca: Text, desde @Tx hacia atrás. Path es "" (todo el proyecto), una carpeta o un archivo; File dice que
// es un archivo que existe en @Tx: entonces solo se miran sus cambios y se le sigue por sus renombres.
type Query struct {
	Text, Path string
	File       bool
	Tx         uint64
	// Re, si no es nil, es lo que se busca en lugar de Text como literal (Regex).
	Re *regexp.Regexp
	// Agent deja solo los cambios de ese agente; Since y Until (sin incluirlo), los de ese intervalo. Vacíos no filtran.
	Agent        string
	Since, Until time.Time
	// Proposed son los @N que Agent propuso y se unieron (autoria.Propuestos): también son suyos, aunque jig anote a quien unió.
	Proposed map[uint64]bool
}

// wants dice si el cambio entra en los filtros.
func (q Query) wants(rec jigd.Record) bool {
	return (q.Agent == "" || rec.Agent == q.Agent || q.Proposed[rec.Tx]) && (q.Since.IsZero() || !rec.Time().Before(q.Since)) &&
		(q.Until.IsZero() || rec.Time().Before(q.Until))
}

// Line es una línea puesta ('+') o quitada ('-') que lleva el texto. At es dónde empieza en Text.
type Line struct {
	Kind     byte
	Old, New int
	Text     string
	At, Len  int
}

// Before, Match y After parten la línea para resaltar el texto.
func (l Line) Before() string { return l.Text[:l.At] }
func (l Line) Match() string  { return l.Text[l.At : l.At+l.Len] }
func (l Line) After() string  { return l.Text[l.At+l.Len:] }

// File es un archivo de un cambio en el que la cuenta del texto se movió.
type File struct {
	Path, OldPath  string
	Added, Removed int // veces que sale en lo puesto y en lo quitado
	Lines          []Line
	MoreLines      int
}

// Kind dice qué hizo un cambio con el texto.
type Kind string

const (
	Added   Kind = "added"
	Removed Kind = "removed"
	Moved   Kind = "moved" // lo quitó de un sitio y lo puso en otro, las mismas veces
)

// Hit es un cambio que añadió, quitó o movió el texto.
type Hit struct {
	Record         jigd.Record
	Files          []File
	MoreFiles      int
	Added, Removed int
}

// Kind resume el cambio.
func (h Hit) Kind() Kind {
	switch {
	case h.Added > h.Removed:
		return Added
	case h.Added < h.Removed:
		return Removed
	}
	return Moved
}

// Stop dice por qué se dejó de mirar.
type Stop string

const (
	StopStart Stop = "start" // no hay cambios anteriores
	StopMore  Stop = "more"  // se llegó a un tope de la petición; NextTx y NextPath dicen desde dónde seguir
)

// Result es el recorrido, del cambio más nuevo al más viejo.
type Result struct {
	Hits     []Hit
	Looked   int
	Stop     Stop
	NextTx   uint64
	NextPath string
	// Unread son los @N con algún archivo de texto que no se pudo leer (demasiado grande); UnreadMore, los que no caben.
	Unread     []uint64
	UnreadMore int
}

// Why es la frase de Stop.
func (r Result) Why() string { return r.WhyText().En(idioma.ES) }

// WhyText es Why en los dos idiomas.
func (r Result) WhyText() idioma.Texto {
	if r.Stop == StopMore {
		return textos.ProyectoBaseBQuedanCambios
	}
	return textos.ProyectoBaseBHastaElPrimero
}

// Walk busca q en la historia. El tronco lo pone ctx (jigd.WithTrunk).
func Walk(ctx context.Context, src Source, project string, q Query) (Result, error) {
	res := Result{Stop: StopStart}
	if err := Check(q.Text); err != nil {
		return res, err
	}
	if q.Re != nil && MultiLine(q.Text) {
		return res, ErrRegexLines
	}
	q.Text = normalize(q.Text)
	path, upTo := q.Path, q.Tx
	if upTo == 0 {
		return res, nil
	}
	began := time.Now()
	empty := 0
	for {
		lq := jigd.LogQuery{To: upTo, Limit: logPage}
		if q.File {
			lq.Path = path // se piden todos: un renombre puede venir de un cambio que los filtros dejan fuera
		} else {
			if len(q.Proposed) == 0 {
				lq.Agent = q.Agent // con cambios propuestos, jig no puede filtrar: se cruza aquí (wants)
			}
			if !q.Since.IsZero() {
				lq.Since = strconv.FormatInt(q.Since.UnixMilli()-1, 10) // jig da lo posterior
			}
			if !q.Until.IsZero() {
				lq.Until = strconv.FormatInt(q.Until.UnixMilli()-1, 10)
			}
		}
		page, err := src.LogQuery(ctx, project, lq)
		if err != nil {
			return res, err
		}
		renamed := false
		for _, rec := range page.Records {
			if rec.Tx > upTo || !q.File && !q.wants(rec) {
				continue
			}
			if res.Looked > 0 && (res.Looked >= MaxLooked || len(res.Hits) >= MaxHits || time.Since(began) > maxTime) {
				res.Stop, res.NextTx, res.NextPath = StopMore, rec.Tx, path
				return res, nil
			}
			hit, from, unread, err := look(ctx, src, project, rec, path, q, began)
			if err != nil {
				return res, err
			}
			res.Looked++
			if len(hit.Files) > 0 && q.wants(rec) {
				res.Hits = append(res.Hits, hit)
			}
			if unread && q.wants(rec) {
				if len(res.Unread) < MaxUnread {
					res.Unread = append(res.Unread, rec.Tx)
				} else {
					res.UnreadMore++
				}
			}
			if from != "" {
				path, upTo, renamed = from, rec.Tx-1, true
				break
			}
		}
		if renamed {
			if upTo == 0 {
				return res, nil
			}
			continue
		}
		if !page.More {
			return res, nil
		}
		// Se sigue por el cursor de jig: con un filtro que casi nada cumple, una página viene vacía y queda historia.
		var next uint64
		if page.NextBefore != nil {
			next = *page.NextBefore
		} else if n := len(page.Records); n > 0 {
			next = page.Records[n-1].Tx
		}
		if next == 0 || next > upTo {
			return res, fmt.Errorf("histtexto: la historia quedó incompleta: jig no avanza de página (@%d)", next) // idioma: no: registro y comparación con jig
		}
		if next == 1 {
			return res, nil
		}
		upTo = next - 1
		if len(page.Records) == 0 {
			if empty++; empty >= maxEmptyPages || time.Since(began) > maxTime {
				res.Stop, res.NextTx, res.NextPath = StopMore, upTo, path
				return res, nil
			}
		}
	}
}

// look mira el diff de un cambio. from es la ruta anterior del archivo seguido, si este cambio lo renombró.
func look(ctx context.Context, src Source, project string, rec jigd.Record, path string, q Query, began time.Time) (hit Hit, from string, unread bool, err error) {
	hit.Record = rec
	next := 0
	for pages := 1; ; pages++ {
		d, err := src.DiffPage(ctx, project, rec.Tx, path, next)
		if err != nil {
			return hit, "", false, err
		}
		for _, f := range d.Files {
			if q.File {
				if f.Path != path {
					continue
				}
				if f.Op == "rename" && f.OldPath != "" {
					from = f.OldPath
				}
			}
			if f.Binary {
				continue
			}
			if f.Diff == "" {
				// Sin texto y con líneas o con una nota que no sea de «no cambió nada»: era demasiado grande.
				if !f.SameContent() && (f.Note != "" || f.Added+f.Removed > 0) {
					unread = true
				}
				continue
			}
			if len(f.Diff) > maxDiff {
				unread = true
				continue
			}
			var file File
			var ok bool
			if q.Re == nil && strings.Contains(q.Text, "\n") {
				if time.Since(began) > 2*maxTime { // leer versiones enteras pesa más que mirar el diff
					unread = true
					continue
				}
				if file, ok, err = countBlock(ctx, src, project, rec.Tx, f, q); err != nil {
					return hit, "", false, err
				}
			} else {
				file, ok = count(f.Diff, q)
			}
			if !ok {
				unread = true
				continue
			}
			if file.Added == file.Removed {
				continue
			}
			file.Path = f.Path
			if f.Op == "rename" {
				file.OldPath = f.OldPath
			}
			hit.Added += file.Added
			hit.Removed += file.Removed
			if len(hit.Files) >= MaxFiles {
				hit.MoreFiles++
				continue
			}
			hit.Files = append(hit.Files, file)
		}
		if d.Next == nil || *d.Next <= next {
			return hit, from, unread, nil
		}
		if pages >= maxPages || time.Since(began) > 2*maxTime {
			return hit, from, true, nil
		}
		next = *d.Next
	}
}

// count cuenta lo buscado en las líneas puestas y quitadas de un diff, ya tapado. ok es false si el diff no se puede leer.
func count(diff string, q Query) (File, bool) {
	var f File
	if !strings.Contains(diff, q.prefix()) { // lo tapado solo puede quitar apariciones: aquí no hay ninguna
		return f, true
	}
	rows, ok := histlineas.MaskedRows(diff)
	if !ok {
		return f, false
	}
	for _, r := range rows {
		if r.Kind == ' ' {
			continue
		}
		n, at, size := q.found(r.Text)
		if n == 0 {
			continue
		}
		if r.Kind == '+' {
			f.Added += n
		} else {
			f.Removed += n
		}
		if len(f.Lines) >= MaxLines {
			f.MoreLines++
			continue
		}
		f.Lines = append(f.Lines, excerpt(r, at, size))
	}
	// Primero lo quitado, como en un diff.
	slices.SortStableFunc(f.Lines, func(a, b Line) int { return int(b.Kind) - int(a.Kind) })
	return f, true
}

// excerpt es la línea de r, o el trozo de alrededor de la coincidencia (desde at, size bytes) si es muy larga.
func excerpt(r histlineas.Row, at, size int) Line {
	s := r.Text
	if utf8.RuneCountInString(s) > maxRunes {
		start := at
		for n := 0; start > 0 && n < 80; n++ {
			_, size := utf8.DecodeLastRuneInString(s[:start])
			start -= size
		}
		end := start
		for n := 0; end < len(s) && n < maxRunes; n++ {
			_, size := utf8.DecodeRuneInString(s[end:])
			end += size
		}
		size = min(size, end-at) // una coincidencia más larga que el trozo se resalta hasta donde llega
		head, tail := "", ""
		if start > 0 {
			head = "…"
		}
		if end < len(s) {
			tail = "…"
		}
		s = head + s[start:end] + tail
		at = at - start + len(head)
	}
	return Line{Kind: r.Kind, Old: r.Old, New: r.New, Text: s, At: at, Len: size}
}
