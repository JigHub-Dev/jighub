package codesearch

// El segundo motor de búsqueda: `code_search` de jighubd (JIGHUB_CODE_SEARCH). Solo lo usa Search, con el proyecto ya
// autorizado y la lista de archivos ya filtrada: de lo que conteste no sale nada que no esté en ella.

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/obs"
)

// Quién contesta las búsquedas.
const (
	secondOff     int32 = iota // PostgreSQL
	secondCompare              // PostgreSQL, y aparte se compara con el segundo
	secondAnswers              // el segundo; PostgreSQL si falla o se queda a medias sin índice
)

var secondMode atomic.Int32

// SetSecond se llama al arrancar con config.CodeSearch: «postgres», «compare» o «engine».
func SetSecond(mode string) {
	switch mode {
	case "compare":
		secondMode.Store(secondCompare)
	case "engine":
		secondMode.Store(secondAnswers)
	default:
		secondMode.Store(secondOff)
	}
}

// Second es lo que hace falta, además de la lista de archivos, para preguntar al segundo motor por una búsqueda.
type Second struct {
	Jigd    *jigd.Client
	Project string // nombre en jig
	Tx      uint64
	Trunk   string // "" es principal
	Author  bool   // la lista va filtrada por agente:, que el segundo no tiene: no se compara
	Tree    int    // archivos del árbol en Tx: con menos en la lista, va filtrada
}

// SecondFor arma el Second de quien solo tiene un TreeReader; nil si no sabe preguntar.
func SecondFor(jd TreeReader, project string, tx uint64, trunk string, f Filters, tree int) *Second {
	c, ok := jd.(*jigd.Client)
	if !ok {
		return nil
	}
	return &Second{Jigd: c, Project: project, Tx: tx, Trunk: trunk, Author: f.ByAuthor(), Tree: tree}
}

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
	// engineWait es lo más que se espera al motor mientras no conteste con índice.
	engineWait  = 3 * time.Second
	compareWait = 5 * time.Second
)

// expressible dice si el segundo motor sabe contestar req.
func (req Request) expressible() bool {
	long := func(s string) bool { return len(s) > engineMaxText }
	return req.Second != nil && req.Matcher.engine.Query != "" && req.Context <= engineMaxContext &&
		!slices.ContainsFunc(req.Has, long) && !slices.ContainsFunc(req.HasNot, long)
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

func (s *Second) ask(ctx context.Context, a jigd.CodeSearchArgs) (jigd.CodeSearchResult, error) {
	// El margen deja llegar la respuesta de quien agota su plazo.
	ctx, cancel := context.WithTimeout(ctx, a.Deadline+250*time.Millisecond)
	defer cancel()
	if s.Trunk != "" {
		ctx = jigd.WithTrunk(ctx, s.Trunk)
	}
	return s.Jigd.CodeSearch(ctx, s.Project, a)
}

// engineClock es el plazo de una búsqueda en el segundo motor: vence en end, y pasa a last cuando contesta con índice.
type engineClock struct {
	end, last time.Time
	indexed   bool
}

// collect pregunta al segundo motor por req hasta llenar maxMatches, acabar la lista o agotar el plazo: short, o long si contesta
// con índice. Sin causa la respuesta vale aunque esté a medias, y entonces lo dicen Cut y Slow. Con causa no vale: "error",
// "estado", "version", "orden" (el motor no contesta en orden de ruta) o "sin_indice" (se quedó a medias leyendo sin índice).
func collect(ctx context.Context, req Request, maxMatches int, short, long time.Duration) (Result, string) {
	start := time.Now()
	clock := &engineClock{end: start.Add(short), last: start.Add(long)}
	byPath := func(a, b File) int { return strings.Compare(a.Path, b.Path) }
	if slices.IsSortedFunc(req.Files, byPath) {
		return collectByPath(ctx, req, maxMatches, clock)
	}
	// En otro orden (los documentos, por recientes) se va por tandas: cada una se pregunta por ruta y vuelve a su orden.
	res := Result{Considered: len(req.Files)}
	for chunk := range slices.Chunk(req.Files, engineChunk) {
		sorted := req
		sorted.Files = slices.SortedFunc(slices.Values(chunk), byPath)
		got, cause := collectByPath(ctx, sorted, math.MaxInt32, clock)
		if cause != "" {
			return res, cause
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
	res.Candidates = len(res.Files)
	return res, ""
}

// collectByPath es collect con la lista en orden de ruta (bytes), página a página. Lo hallado va sin huecos: a medias, todo lo
// anterior al punto de corte está mirado.
func collectByPath(ctx context.Context, req Request, maxMatches int, clock *engineClock) (Result, string) {
	res := Result{Considered: len(req.Files)}
	args := req.Matcher.engine
	args.At, args.Context, args.All, args.None = req.Second.Tx, req.Context, req.Has, req.HasNot
	// Con sitio para lo que falta y un archivo entero más: el que llena el tope llega sin partir.
	args.MaxFiles, args.MaxLines, args.PerFile = engineMaxFiles, min(maxMatches+MaxLinesPerFile, engineMaxLines), MaxLinesPerFile
	args.Totals = true
	filtered := len(req.Files) < req.Second.Tree
	next, asked := 0, false // next es el primer archivo de la lista del que aún no se sabe
	partial := func() (Result, string) {
		res.Cut, res.Slow, res.Candidates = true, true, len(res.Files)
		if !clock.indexed {
			return res, "sin_indice"
		}
		return res, ""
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
		if args.Deadline = min(time.Until(clock.end), engineMaxDeadline); args.Deadline < time.Millisecond {
			return partial()
		}
		r, err := req.Second.ask(ctx, args)
		switch {
		case err != nil && clock.indexed && ctx.Err() == nil && !time.Now().Before(clock.end): // no llegó a tiempo la página siguiente
			return partial()
		case err != nil:
			return res, "error"
		case r.State != jigd.CodeSearchReady:
			return res, "estado"
		case r.At != req.Second.Tx:
			return res, "version"
		}
		asked = true
		if clock.indexed = r.Indexed; r.Indexed {
			clock.end = clock.last
		}
		hits, last := make(map[string]int, len(r.Files)), args.After
		for i, f := range r.Files {
			if f.Path <= last {
				return res, "orden"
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
					return res, "error"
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
	res.Candidates = len(res.Files)
	return res, ""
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

// foundIn pasa un archivo del segundo motor a la forma de Find; nil si no trae ninguna coincidencia.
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

// Ni lo buscado, ni rutas, ni proyectos: las etiquetas son de listas cerradas.
var (
	compareResults  = obs.NewCounterVec("jighub_code_search_compare_total", "Comparaciones entre los dos buscadores de código: igual, falta o sobra (líneas que el segundo no da o da de más), orden (archivos fuera de orden), no_comparable (con su causa) o error.", "result", "cause") // idioma: no (métrica para quien opera)
	compareDuration = obs.NewHistogram("jighub_code_search_compare_duration_seconds", "Lo que tarda cada buscador de código en las búsquedas comparadas.", "engine", obs.LatencyBuckets)                                                                                                   // idioma: no (métrica para quien opera)
)

func init() {
	obs.Default.Register(compareResults)
	obs.Default.Register(compareDuration)
}

// comparing deja correr una comparación a la vez; las que llegan mientras tanto se descartan.
var comparing = make(chan struct{}, 1)

type hitLine struct {
	path string
	n    int
}

func hitLines(files []FileResult) map[hitLine]bool {
	out := map[hitLine]bool{}
	for _, f := range files {
		for _, b := range f.Found.Blocks {
			for _, l := range b {
				if l.Hit {
					out[hitLine{f.Path, l.N}] = true
				}
			}
		}
	}
	return out
}

func notComparable(cause string) { compareResults.Inc("no_comparable", cause) }

// compare lanza aparte la comparación de res, lo que ya contestó PostgreSQL, con el segundo motor. No espera ni gasta de nadie.
func compare(req Request, res Result, maxMatches int) {
	switch {
	case !req.expressible() || req.Second.Author:
		notComparable("filtro")
		return
	case res.Cut || res.Slow || res.Broken > 0 || res.Unindexed > 0 || slices.ContainsFunc(res.Files, func(f FileResult) bool { return f.Found.Capped }):
		notComparable("recorte")
		return
	}
	select {
	case comparing <- struct{}{}:
	default:
		notComparable("cola")
		return
	}
	// Copias: la lista se devuelve al reparto de memoria en cuanto acaba la petición.
	second := *req.Second
	req.Second, req.Files = &second, slices.Clone(req.Files)
	old, took := hitLines(res.Files), res.Elapsed
	go func() {
		defer func() { <-comparing }()
		defer obs.Rescue("codesearch.comparar")
		start := time.Now()
		// Contexto propio: nada de la petición, ni su plazo ni su cuenta de llamadas.
		got, cause := collect(context.Background(), req, maxMatches, compareWait, compareWait)
		elapsed := time.Since(start)
		if cause == "" && got.Slow {
			cause = "recorte"
		}
		switch cause {
		case "":
			compareDuration.Observe("postgres", took)
			compareDuration.Observe("engine", elapsed)
			countDifferences(old, hitLines(got.Files))
		case "error", "orden":
			compareResults.Inc(cause, "")
		default:
			notComparable(cause)
		}
	}()
}

// countDifferences cuenta cómo difieren las líneas de cada uno.
func countDifferences(old, got map[hitLine]bool) {
	differs := func(a, b map[hitLine]bool) bool {
		for k := range a {
			if !b[k] {
				return true
			}
		}
		return false
	}
	missing, extra := differs(old, got), differs(got, old)
	if missing {
		compareResults.Inc("falta", "")
	}
	if extra {
		compareResults.Inc("sobra", "")
	}
	if !missing && !extra {
		compareResults.Inc("igual", "")
	}
}
