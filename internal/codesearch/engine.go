package codesearch

// La búsqueda de texto la contesta `code_search` de jighubd. Aquí se pregunta con el proyecto ya autorizado y la lista de
// archivos ya filtrada: de lo que conteste no sale nada que no esté en ella.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
)

// Engine es lo que hace falta, además de la lista de archivos, para preguntar al buscador.
type Engine struct {
	Jigd    *jigd.Client
	Project string // nombre en jig
	Tx      uint64
	Trunk   string // "" es principal
	Tree    int    // archivos del árbol en Tx: con menos en la lista, va filtrada
}

// EngineFor arma el Engine de quien solo tiene un TreeReader; sin un jigd.Client la búsqueda falla.
func EngineFor(jd TreeReader, project string, tx uint64, trunk string, tree int) Engine {
	c, _ := jd.(*jigd.Client)
	return Engine{Jigd: c, Project: project, Tx: tx, Trunk: trunk, Tree: tree}
}

// ErrSearch dice que el buscador no contestó: no es que no haya resultados.
var ErrSearch = idioma.NuevoError(textos.CodigoBuscaFailed)

// ErrNoSearch dice además que esta instalación no tiene buscador: repetir no sirve. Llega junto a ErrSearch.
var ErrNoSearch = idioma.NuevoError(textos.CodigoBuscaNoEngine)

// Topes de `code_search`.
const (
	engineMaxFiles     = 200
	engineMaxLines     = 1000
	engineMaxContext   = 5
	engineMaxPaths     = 5000
	engineMaxPathBytes = 1 << 20
	engineMaxText      = 200 // bytes de cada contiene: y -contiene:
	engineMaxDeadline  = 10 * time.Second
	engineChunk        = 256 // archivos por tanda cuando la lista no va por ruta
)

// MaxFileBytes: el buscador no mira archivos más grandes.
const MaxFileBytes = 1 << 20

// Check dice, como error de la consulta, qué hay que acortar para que el buscador pueda con ella; nil si puede.
func Check(m *Matcher, contextLines int, f Filters) error {
	long := func(s string) bool { return len(s) > engineMaxText }
	switch {
	case m.engine.Query == "": // la expresión, traducida, pasa de maxEngineRegex
		return NuevoQueryError(textos.CodigoBuscaExprBig.T, textos.CodigoBuscaExprBigHint)
	case contextLines > engineMaxContext:
		return NuevoQueryError(func(ctx context.Context) string { return textos.CodigoBuscaContextMax.T(ctx, engineMaxContext) }, idioma.Texto{})
	case slices.ContainsFunc(f.Has, long) || slices.ContainsFunc(f.HasNot, long):
		return NuevoQueryError(func(ctx context.Context) string { return textos.CodigoBuscaContainsLong.T(ctx, engineMaxText) }, idioma.Texto{})
	}
	return nil
}

// pathsFrom son las rutas de la lista desde next, las que caben en una petición.
func (req Request) pathsFrom(next int) []string {
	var paths []string
	size := 0
	for _, f := range req.Files[next:min(len(req.Files), next+engineMaxPaths)] {
		if size += len(f.Path); size > engineMaxPathBytes {
			break
		}
		paths = append(paths, f.Path)
	}
	return paths
}

// ask hace una petición. Un buscador ocupado es ErrBusy; cualquier otra cosa que no sea una respuesta lista, ErrSearch.
func (e Engine) ask(ctx context.Context, a jigd.CodeSearchArgs) (jigd.CodeSearchResult, error) {
	if e.Jigd == nil {
		return jigd.CodeSearchResult{}, ErrSearch
	}
	// El margen deja llegar la respuesta de quien agota su plazo.
	ctx, cancel := context.WithTimeout(ctx, a.Deadline+250*time.Millisecond)
	defer cancel()
	if e.Trunk != "" {
		ctx = jigd.WithTrunk(ctx, e.Trunk)
	}
	r, err := e.Jigd.CodeSearch(ctx, e.Project, a)
	var je *jigd.Error
	switch {
	case errors.As(err, &je) && je.Code == "Busy":
		return r, ErrBusy
	case errors.Is(err, jigd.ErrNoCodeSearch):
		return r, fmt.Errorf("%w: %w: %w", ErrNoSearch, ErrSearch, err)
	case err != nil:
		return r, fmt.Errorf("%w: %w", ErrSearch, err)
	case r.State != jigd.CodeSearchReady || r.At != e.Tx:
		return r, fmt.Errorf("%w: estado %q en @%d", ErrSearch, r.State, r.At) // idioma: no (detalle para el registro)
	}
	return r, nil
}

// collect busca hasta llenar maxMatches, acabar la lista o llegar a end. Lo que se queda a medias lo dicen Cut y Slow.
func collect(ctx context.Context, req Request, maxMatches int, end time.Time) (Result, error) {
	byPath := func(a, b File) int { return strings.Compare(a.Path, b.Path) }
	answered := false // alguna petición contestó: desde ahí, agotar el plazo es quedarse a medias y no fallar
	if slices.IsSortedFunc(req.Files, byPath) {
		return collectByPath(ctx, req, maxMatches, end, &answered)
	}
	// En otro orden (los documentos, por recientes) se va por tandas: cada una se pregunta por ruta y vuelve a su orden.
	res := Result{Considered: len(req.Files)}
	for chunk := range slices.Chunk(req.Files, engineChunk) {
		sorted := req
		sorted.Files = slices.SortedFunc(slices.Values(chunk), byPath)
		got, err := collectByPath(ctx, sorted, math.MaxInt32, end, &answered)
		if err != nil {
			return res, err
		}
		found := make(map[string]*Found, len(got.Files))
		for _, f := range got.Files {
			found[f.Path] = f.Found
		}
		for _, f := range chunk {
			if hit := found[f.Path]; hit != nil && res.Lines < maxMatches {
				res.Files = append(res.Files, FileResult{File: f, Found: hit})
				res.Lines += hit.Matches
			}
		}
		res.Slow = got.Slow
		if res.Cut = res.Slow || res.Lines >= maxMatches; res.Cut {
			break
		}
	}
	return res, nil
}

// collectByPath es collect con la lista en orden de ruta (bytes), página a página. Lo hallado va sin huecos: a medias, todo lo
// anterior al punto de corte está mirado.
func collectByPath(ctx context.Context, req Request, maxMatches int, end time.Time, answered *bool) (Result, error) {
	res := Result{Considered: len(req.Files)}
	args := req.Matcher.engine
	args.At, args.Context, args.All, args.None = req.Engine.Tx, req.Context, req.Has, req.HasNot
	// Con sitio para lo que falta y un archivo entero más: el que llena el tope llega sin partir.
	args.MaxFiles, args.MaxLines, args.PerFile = engineMaxFiles, min(maxMatches+MaxLinesPerFile, engineMaxLines), MaxLinesPerFile
	args.Totals = true
	filtered := len(req.Files) < req.Engine.Tree
	next, asked := 0, false // next es el primer archivo de la lista del que aún no se sabe
	partial := func() (Result, error) {
		res.Cut, res.Slow = true, true
		return res, nil
	}
pages:
	for next < len(req.Files) {
		// Una lista filtrada que no cabe se pregunta primero sin ella y se cruza: si lo buscado es raro, basta. Si no, por tramos.
		upTo := len(req.Files)
		if filtered {
			args.Paths = req.pathsFrom(next)
			if last := next + len(args.Paths); last < upTo && !asked {
				args.Paths = nil
			} else {
				upTo = last
			}
		}
		if args.Deadline = min(time.Until(end), engineMaxDeadline); args.Deadline < time.Millisecond {
			return partial()
		}
		r, err := req.Engine.ask(ctx, args)
		if err != nil {
			if *answered && ctx.Err() == nil && !time.Now().Before(end) { // no llegó a tiempo la página siguiente
				return partial()
			}
			return res, err
		}
		asked, *answered = true, true
		hits, last := make(map[string]int, len(r.Files)), args.After
		for i, f := range r.Files {
			if f.Path <= last {
				return res, fmt.Errorf("%w: fuera de orden", ErrSearch) // idioma: no (detalle para el registro)
			}
			hits[f.Path], last = i, f.Path
		}
		for ; next < upTo && (r.Cut == "" || req.Files[next].Path <= r.Next); next++ {
			file := req.Files[next]
			i, ok := hits[file.Path]
			if !ok {
				continue
			}
			hit := r.Files[i]
			// La página se llenó a mitad de este archivo: se vuelve a pedir desde el anterior, si lo hay.
			if i > 0 && hit.More && hit.Path == r.Next && (r.Cut == "lines" || r.Cut == "bytes") && matching(hit) < MaxLinesPerFile {
				args.After = r.Files[i-1].Path
				continue pages
			}
			found := foundIn(hit)
			if found == nil {
				continue
			}
			if hit.More {
				if hit.Total == nil {
					return res, fmt.Errorf("%w: sin total", ErrSearch) // idioma: no (detalle para el registro)
				}
				found.Matches, found.Total, found.Capped = hit.Total.Lines, hit.Total.Matches, true
			}
			res.Files = append(res.Files, FileResult{File: file, Found: found})
			res.Lines += found.Matches
			if res.Lines >= maxMatches {
				res.Cut = true
				break pages
			}
		}
		switch {
		case r.Cut == "":
			args.After = req.Files[upTo-1].Path
		case r.Next <= args.After: // no dice por dónde seguir
			return partial()
		default:
			args.After = r.Next
		}
	}
	return res, nil
}

// hitSpans son los tramos no vacíos de una línea, dentro de su texto.
func hitSpans(l jigd.CodeSearchLine) [][2]int {
	var out [][2]int
	for _, sp := range l.Spans {
		if a, b := sp[0], min(sp[1], len(l.Text)); a >= 0 && b > a {
			out = append(out, [2]int{a, b})
		}
	}
	return out
}

// matching son las líneas coincidentes que trae un archivo.
func matching(f jigd.CodeSearchFile) int {
	n := 0
	for _, l := range f.Lines {
		if l.Matches > 0 {
			n++
		}
	}
	return n
}

// foundIn pasa un archivo del buscador a la forma de Find; nil si no trae ninguna coincidencia.
func foundIn(f jigd.CodeSearchFile) *Found {
	out := &Found{}
	var cur Block
	for _, l := range f.Lines {
		spans := hitSpans(l)
		line := clip(l.Text, spans[:min(len(spans), MaxKeptSpans)])
		line.N, line.Hit = l.N, l.Matches > 0
		if len(cur) > 0 && l.N != cur[len(cur)-1].N+1 {
			out.Blocks = append(out.Blocks, cur)
			cur = nil
		}
		cur = append(cur, line)
		if l.Matches > 0 {
			out.Matches++
			out.Total += l.Matches
			out.Trimmed = out.Trimmed || l.Matches > MaxKeptSpans
		}
	}
	if out.Matches == 0 {
		return nil
	}
	out.Blocks = append(out.Blocks, cur)
	return out
}
