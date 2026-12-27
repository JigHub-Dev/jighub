// Package histlineas sigue un tramo de líneas de un archivo hacia atrás por el tronco: qué @N las tocó, con qué trozo de diff,
// hasta el que las escribió (docs/diseno/HISTORIA-DE-LINEAS.md). La autoría dice quién escribió cada línea por última vez; esto
// dice por cuántas manos pasó el tramo, también las que solo borraron algo dentro. El código que un cambio movió tal cual (de otro
// archivo o de otro sitio del mismo) se sigue hasta donde estaba. Solo lee: `log` por ruta y `diff` de cada @N.
package histlineas

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"jighub/internal/claves"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

const (
	// MaxLines es el tramo más largo que se sigue: el que se pide y en el que puede crecer al deshacer un reemplazo por un bloque
	// mayor. Así el punto desde el que seguir (Result.Next) siempre se puede volver a pedir.
	MaxLines = 1000
	// MaxFile es el tamaño del archivo del que se parte; uno mayor no se sigue.
	MaxFile = 1 << 20
	// MaxSteps es cuántos cambios se devuelven por petición; MaxLooked, cuántos diffs se miran para encontrarlos.
	MaxSteps  = 30
	MaxLooked = 100
	// MaxRows es cuántas filas de diff se enseñan de cada cambio.
	MaxRows = 60

	maxDiff  = 4 << 20 // un diff de archivo mayor no se recorre
	maxRunes = 400     // una línea más larga se corta
	pageSize = 50
	maxTime  = 8 * time.Second

	// minMoved son las letras y números que debe tener un tramo para darlo por movido: menos coincide por azar (una llave, un
	// `return nil`). maxMoveSources es cuántos archivos del mismo @N se miran buscando de dónde salió.
	minMoved       = 40
	maxMoveSources = 20
)

// Gate reparte los recorridos a la vez: cada uno son muchas peticiones seguidas a jig. Uno por dos huecos por persona.
var Gate = tope.New(6, 2, 5*time.Second)

// Source es lo que se lee de jig (*jigd.Client).
type Source interface {
	LogQuery(ctx context.Context, project string, q jigd.LogQuery) (jigd.LogPage, error)
	DiffPath(ctx context.Context, project string, tx any, path string) (jigd.Diff, error)
	DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error)
}

// Moved es de dónde venían las líneas que un cambio movió: la ruta y el tramo tal como estaban justo antes de él.
type Moved struct {
	Path     string
	From, To int
}

// Point es desde dónde se mira: las líneas From..To (desde 1, incluidas) de Path tal como están en @Tx.
type Point struct {
	Tx       uint64
	Path     string
	From, To int
}

// Row es una fila del trozo: Kind es ' ', '+' o '-'; Old y New, su número en cada lado (0 si no está en él).
type Row struct {
	Kind     byte
	Old, New int
	Text     string
	Gap      bool // entre esta fila y la anterior hay líneas sin cambios que no salen
}

// Step es un cambio que tocó el tramo.
type Step struct {
	Record jigd.Record
	// Path es la ruta del archivo en este @N; OldPath, la que tenía antes si el cambio la renombró.
	Path, OldPath string
	// From..To es el tramo tal como quedó en este @N.
	From, To int
	// Added y Removed son las líneas del tramo que escribió y las que quitó o reemplazó.
	Added, Removed int
	// Born: antes de este cambio el tramo no existía.
	Born bool
	// Moved: el cambio no escribió estas líneas, las trajo tal cual de aquí; el recorrido sigue allí.
	Moved *Moved
	// PriorPath y PriorFrom: dónde mirar el tramo justo antes de este cambio. PriorPath vacío: el cambio creó el archivo.
	PriorPath string
	PriorFrom int
	Rows      []Row
	More      int // filas que no caben en MaxRows
}

// Stop dice por qué se dejó de mirar.
type Stop string

const (
	StopBorn       Stop = "born"       // se llegó al cambio que escribió el tramo entero
	StopStart      Stop = "start"      // no hay cambios anteriores de la ruta
	StopMore       Stop = "more"       // se llegó al tope de la petición; Next dice desde dónde seguir
	StopUnreadable Stop = "unreadable" // el diff de StopTx no se puede leer (binario, demasiado grande, enlace)
	StopWide       Stop = "wide"       // el tramo creció más de lo que se sigue
)

// Result es el recorrido, del cambio más nuevo al más viejo.
type Result struct {
	Steps  []Step
	Looked int // diffs mirados
	Stop   Stop
	StopTx uint64
	Next   *Point
}

// Why es la frase de Stop en español; la web usa WhyCtx.
func (r Result) Why() string { return r.WhyCtx(idioma.Con(context.Background(), string(idioma.ES))) }

// WhyCtx es la frase de Stop en el idioma de ctx.
func (r Result) WhyCtx(ctx context.Context) string {
	switch r.Stop {
	case StopBorn:
		return textos.CodigoVerTramoNacio.T(ctx)
	case StopStart:
		return textos.CodigoVerTramoPrincipio.T(ctx)
	case StopMore:
		return textos.CodigoVerTramoQuedan.T(ctx)
	case StopUnreadable:
		return textos.CodigoVerTramoIlegible.T(ctx, r.StopTx)
	case StopWide:
		return textos.CodigoVerTramoAncho.T(ctx, r.StopTx, MaxLines)
	}
	return ""
}

var errSpan = idioma.NuevoError(textos.CodigoVerTramoMalEscrito)

// ParseSpan lee `12` o `12-30`, en cualquier orden. No mira MaxLines: lo hace quien sabe cuántas líneas tiene el archivo.
func ParseSpan(s string) (from, to int, err error) {
	a, b, two := strings.Cut(strings.TrimSpace(s), "-")
	num := func(x string) (int, bool) {
		n, err := strconv.Atoi(strings.TrimPrefix(x, "L"))
		return n, err == nil && n > 0 && n <= 10_000_000
	}
	from, ok := num(a)
	if !ok {
		return 0, 0, errSpan
	}
	to = from
	if two {
		if to, ok = num(b); !ok {
			return 0, 0, errSpan
		}
	}
	return min(from, to), max(from, to), nil
}

// CountLines cuenta las líneas como las numera la web: un salto final no abre otra.
func CountLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := strings.Count(string(data), "\n")
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// Walk sigue el tramo desde at. at.Tx es un @N ya entrado (no 0) y el tramo existe en él. El tronco lo pone ctx (jigd.WithTrunk).
func Walk(ctx context.Context, src Source, project string, at Point) (Result, error) {
	var res Result
	if at.Tx == 0 || at.Path == "" || at.From < 1 || at.To < at.From {
		return res, errSpan
	}
	path, upTo, from, to := at.Path, at.Tx, at.From, at.To
	began := time.Now()
	stop := func(why Stop, tx uint64) (Result, error) {
		res.Stop, res.StopTx = why, tx
		return res, nil
	}
	for {
		page, err := src.LogQuery(ctx, project, jigd.LogQuery{Path: path, To: upTo, Limit: pageSize})
		if err != nil {
			return res, err
		}
		renamed := false
		for _, rec := range page.Records {
			if rec.Tx > upTo {
				continue
			}
			if res.Looked > 0 && (res.Looked >= MaxLooked || len(res.Steps) >= MaxSteps || time.Since(began) > maxTime) {
				res.Next = &Point{Tx: rec.Tx, Path: path, From: from, To: to}
				return stop(StopMore, rec.Tx)
			}
			d, err := src.DiffPath(ctx, project, rec.Tx, path)
			if err != nil {
				return res, err
			}
			res.Looked++
			f, found := fileOf(d, path)
			if !found {
				continue
			}
			if f.Diff == "" {
				switch {
				case f.Op == "rename" && f.OldPath != "" && f.Added == 0 && f.Removed == 0 && f.Note == "" && !f.Binary:
					// Solo cambió de nombre: el tramo es el mismo, con la ruta de antes.
					path, upTo, renamed = f.OldPath, rec.Tx-1, true
				case f.SameContent(): // solo cambió el permiso de ejecución
					continue
				default:
					return stop(StopUnreadable, rec.Tx)
				}
				break
			}
			if len(f.Diff) > maxDiff || f.Binary {
				return stop(StopUnreadable, rec.Tx)
			}
			lines, blocks, ok := parse(f.Diff)
			if !ok {
				return stop(StopUnreadable, rec.Tx)
			}
			oldFrom, oldTo, touched := back(blocks, from, to)
			var moved *Moved
			if text, ok := arrived(lines, from, to); ok {
				own := path
				if f.Op == "rename" && f.OldPath != "" {
					own = f.OldPath
				}
				if moved, err = movedFrom(ctx, src, project, rec.Tx, path, own, lines, text, &res.Looked, began); err != nil {
					return res, err
				}
			}
			born := moved == nil && (f.Op == "add" || oldTo < oldFrom)
			if touched || born {
				step := Step{Record: rec, Path: path, From: from, To: to, Born: born, Moved: moved}
				if f.Op == "rename" {
					step.OldPath = f.OldPath
				}
				switch {
				case moved != nil:
					step.PriorPath, step.PriorFrom = moved.Path, moved.From
				case f.Op == "rename" && f.OldPath != "":
					step.PriorPath, step.PriorFrom = f.OldPath, oldFrom
				case f.Op != "add":
					step.PriorPath, step.PriorFrom = path, oldFrom
				}
				step.Rows, step.Added, step.Removed, step.More = excerpt(lines, blocks, from, to)
				res.Steps = append(res.Steps, step)
			}
			if born {
				return stop(StopBorn, rec.Tx)
			}
			if moved != nil {
				path, from, to, upTo, renamed = moved.Path, moved.From, moved.To, rec.Tx-1, true
				break
			}
			from, to = oldFrom, oldTo
			if to-from+1 > MaxLines {
				return stop(StopWide, rec.Tx)
			}
			if f.Op == "rename" && f.OldPath != "" {
				path, upTo, renamed = f.OldPath, rec.Tx-1, true
				break
			}
		}
		if renamed {
			if upTo == 0 {
				return stop(StopStart, 0)
			}
			continue
		}
		if !page.More || len(page.Records) == 0 {
			return stop(StopStart, 0)
		}
		last := page.Records[len(page.Records)-1].Tx
		if last <= 1 || last > upTo {
			return stop(StopStart, 0)
		}
		upTo = last - 1
	}
}

func fileOf(d jigd.Diff, path string) (jigd.FileDiff, bool) {
	for _, f := range d.Files {
		if f.Path == path {
			return f, true
		}
	}
	return jigd.FileDiff{}, false
}

// words cuenta las letras y números de una línea.
func words(s string) (n int) {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

// arrived es el texto del tramo a..b del lado nuevo cuando este diff lo puso entero: están todas sus líneas y son nuevas las que
// dicen algo (una llave o una línea en blanco pueden quedar como contexto). ok solo si hay bastante como para buscarlo.
func arrived(lines []line, a, b int) (text []string, ok bool) {
	next, n := a, 0
	for _, l := range lines {
		if l.kind == '-' || l.new < a || l.new > b {
			continue
		}
		w := words(l.text)
		if l.new != next || (w > 0 && l.kind != '+') {
			return nil, false
		}
		next, n, text = next+1, n+w, append(text, l.text)
	}
	return text, next == b+1 && n >= minMoved
}

// taken busca text, seguido y tal cual, en lo que este diff tenía antes: las líneas que dicen algo tienen que haberse quitado.
func taken(lines []line, text []string) (from int, ok bool) {
	old := make([]line, 0, len(lines))
	for _, l := range lines {
		if l.kind != '+' {
			old = append(old, l)
		}
	}
next:
	for i := 0; i+len(text) <= len(old); i++ {
		for j, t := range text {
			if l := old[i+j]; l.text != t || l.old != old[i].old+j || (l.kind != '-' && words(t) > 0) {
				continue next
			}
		}
		return old[i].old, true
	}
	return 0, false
}

// movedFrom busca en el mismo @N de dónde salieron las líneas: primero en el propio archivo (own, con el nombre que tenía antes) y
// después en los que perdieron al menos tantas, los borrados delante. Cada diff mirado cuenta en looked. nil: no vienen de otro sitio.
func movedFrom(ctx context.Context, src Source, project string, tx uint64, path, own string, lines []line, text []string, looked *int, began time.Time) (*Moved, error) {
	at := func(p string, from int) *Moved { return &Moved{Path: p, From: from, To: from + len(text) - 1} }
	if from, ok := taken(lines, text); ok {
		return at(own, from), nil
	}
	said := 0
	for _, t := range text {
		if words(t) > 0 {
			said++
		}
	}
	all, err := src.DiffStat(ctx, project, tx)
	if err != nil {
		return nil, err
	}
	files := slices.Clone(all.Files)
	slices.SortStableFunc(files, func(a, b jigd.FileDiff) int {
		switch {
		case (a.Op == "delete") == (b.Op == "delete"):
			return 0
		case a.Op == "delete":
			return -1
		}
		return 1
	})
	tried := 0
	for _, f := range files {
		if f.Path == path || f.Binary || f.Removed < said {
			continue
		}
		if tried >= maxMoveSources || *looked >= MaxLooked || time.Since(began) > maxTime {
			break
		}
		tried++
		*looked++
		d, err := src.DiffPath(ctx, project, tx, f.Path)
		if err != nil {
			return nil, err
		}
		g, found := fileOf(d, f.Path)
		if !found || g.Diff == "" || len(g.Diff) > maxDiff || g.Binary {
			continue
		}
		other, _, ok := parse(g.Diff)
		if !ok {
			continue
		}
		if from, ok := taken(other, text); ok {
			prior := g.Path
			if g.Op == "rename" && g.OldPath != "" {
				prior = g.OldPath
			}
			return at(prior, from), nil
		}
	}
	return nil, nil
}

// line es una línea de un tramo del diff; block, el índice de su bloque de cambios (-1 en contexto); hunk, el de su `@@`.
type line struct {
	kind        byte
	old, new    int
	text        string
	block, hunk int
}

// block es una tira seguida de líneas quitadas y puestas: empieza en old y en new (la primera línea de cada lado que ocupa o,
// si no pone o no quita ninguna, la que viene detrás).
type block struct{ old, nDel, new, nAdd int }

func hunkStart(s string) (int, bool) {
	start, length, has := strings.Cut(s[1:], ",")
	n, err := strconv.Atoi(start)
	if err != nil || n < 0 {
		return 0, false
	}
	if has && length == "0" { // un lado vacío se ancla en la línea anterior
		n++
	}
	return n, true
}

// parse lee el diff unificado de un archivo tal como lo da jig.
func parse(diff string) ([]line, []block, bool) {
	var lines []line
	var blocks []block
	oldN, newN, hunk, open := 0, 0, -1, -1
	for _, t := range strings.Split(strings.TrimSuffix(diff, "\n"), "\n") {
		if strings.HasPrefix(t, "@@ ") {
			f := strings.Fields(t)
			if len(f) < 3 || !strings.HasPrefix(f[1], "-") || !strings.HasPrefix(f[2], "+") {
				return nil, nil, false
			}
			o, okO := hunkStart(f[1])
			n, okN := hunkStart(f[2])
			if !okO || !okN {
				return nil, nil, false
			}
			oldN, newN, open = o, n, -1
			hunk++
			continue
		}
		if hunk < 0 || t == "" || t[0] == '\\' { // las cabeceras ---/+++ van antes del primer tramo
			continue
		}
		l := line{kind: t[0], text: t[1:], block: -1, hunk: hunk}
		switch t[0] {
		case ' ':
			l.old, l.new, open = oldN, newN, -1
			oldN++
			newN++
		case '-', '+':
			if open < 0 {
				blocks = append(blocks, block{old: oldN, new: newN})
				open = len(blocks) - 1
			}
			l.block = open
			if t[0] == '-' {
				l.old = oldN
				blocks[open].nDel++
				oldN++
			} else {
				l.new = newN
				blocks[open].nAdd++
				newN++
			}
		default:
			return nil, nil, false
		}
		lines = append(lines, l)
	}
	return lines, blocks, hunk >= 0
}

// touches dice si el bloque cambió algo del tramo a..b del lado nuevo: puso alguna de sus líneas o quitó algo entre dos de ellas.
// Lo quitado justo antes de a o justo después de b no es del tramo.
func (k block) touches(a, b int) bool {
	if k.nAdd > 0 {
		return k.new <= b && k.new+k.nAdd-1 >= a
	}
	return a < k.new && k.new <= b
}

// back lleva el tramo a..b del lado nuevo al viejo. Un extremo escrito por el cambio se amplía a lo que ese bloque reemplazó.
// to < from: antes no había nada de esto.
func back(blocks []block, a, b int) (from, to int, touched bool) {
	before := func(x int) (delta int, in *block) {
		for i := range blocks {
			k := &blocks[i]
			switch {
			case k.new+k.nAdd <= x:
				delta += k.nAdd - k.nDel
			case k.nAdd > 0 && k.new <= x:
				return delta, k
			}
		}
		return delta, nil
	}
	if d, in := before(a); in != nil {
		from = in.old
	} else {
		from = a - d
	}
	if d, in := before(b); in != nil {
		to = in.old + in.nDel - 1
	} else {
		to = b - d
	}
	for _, k := range blocks {
		if k.touches(a, b) {
			return from, to, true
		}
	}
	return from, to, false
}

// excerpt es lo que se enseña de un diff para el tramo a..b: sus líneas y lo que se quitó de dentro, con las claves tapadas.
func excerpt(lines []line, blocks []block, a, b int) (rows []Row, added, removed, more int) {
	mask(lines)
	lastHunk := -1
	for _, l := range lines {
		in := l.new >= a && l.new <= b
		if l.kind == '-' {
			in = blocks[l.block].touches(a, b)
		}
		if !in {
			continue
		}
		switch l.kind {
		case '+':
			added++
		case '-':
			removed++
		}
		if len(rows) >= MaxRows {
			more++
			continue
		}
		text := l.text
		if utf8.RuneCountInString(text) > maxRunes {
			text = string([]rune(text)[:maxRunes]) + "…"
		}
		rows = append(rows, Row{Kind: l.kind, Old: l.old, New: l.new, Text: text, Gap: lastHunk >= 0 && l.hunk != lastHunk})
		lastHunk = l.hunk
	}
	return rows, added, removed, more
}

// mask tapa en las líneas de un diff lo que las reglas reconocen como clave, mirando cada lado seguido (una PEM ocupa varias).
func mask(lines []line) {
	side := func(skip byte, keep func(line) bool) {
		var idx []int
		var texts []string
		for i, l := range lines {
			if l.kind != skip {
				idx, texts = append(idx, i), append(texts, l.text)
			}
		}
		out, ok := claves.RedactFile(strings.Join(texts, "\n"))
		masked := strings.Split(out, "\n")
		for n, i := range idx {
			switch {
			case !keep(lines[i]):
			case !ok || n >= len(masked):
				lines[i].text = claves.Mask
			default:
				lines[i].text = masked[n]
			}
		}
	}
	side('-', func(l line) bool { return l.kind != '-' })
	side('+', func(l line) bool { return l.kind == '-' })
}
