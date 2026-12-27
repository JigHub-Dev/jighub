package codesearch

// El segundo motor de búsqueda: `code_search` de jighubd (JIGHUB_CODE_SEARCH). Solo lo usa Search, con el proyecto ya
// autorizado y la lista de archivos ya filtrada: de lo que conteste no sale nada que no esté en ella.

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"jighub/internal/jigd"
	"jighub/internal/obs"
)

// Quién contesta las búsquedas.
const (
	secondOff     int32 = iota // PostgreSQL
	secondCompare              // PostgreSQL, y aparte se compara con el segundo
	secondAnswers              // el segundo; PostgreSQL cuando no puede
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
}

// SecondFor arma el Second de quien solo tiene un TreeReader; nil si no sabe preguntar.
func SecondFor(jd TreeReader, project string, tx uint64, trunk string, f Filters) *Second {
	c, ok := jd.(*jigd.Client)
	if !ok {
		return nil
	}
	return &Second{Jigd: c, Project: project, Tx: tx, Trunk: trunk, Author: f.ByAuthor()}
}

// Topes de `code_search`.
const (
	engineMaxFiles   = 200
	engineMaxLines   = 1000
	engineMaxContext = 5
	engineWait       = 3 * time.Second
	compareWait      = 5 * time.Second
)

// expressible dice si el segundo motor sabe contestar req: no tiene contiene: ni -contiene:.
func (req Request) expressible() bool {
	return req.Second != nil && len(req.Has)+len(req.HasNot) == 0 && req.Context <= engineMaxContext
}

func (s *Second) ask(ctx context.Context, o Options, maxLines, around int, wait time.Duration) (jigd.CodeSearchResult, error) {
	// El margen deja llegar la respuesta de quien agota su plazo.
	ctx, cancel := context.WithTimeout(ctx, wait+250*time.Millisecond)
	defer cancel()
	if s.Trunk != "" {
		ctx = jigd.WithTrunk(ctx, s.Trunk)
	}
	return s.Jigd.CodeSearch(ctx, s.Project, jigd.CodeSearchArgs{At: s.Tx, Query: o.Pattern, Regex: o.Regex, Case: o.CaseSensitive,
		Word: o.Word, MaxFiles: engineMaxFiles, MaxLines: min(maxLines, engineMaxLines), PerFile: MaxLinesPerFile, Context: around, Deadline: wait})
}

// answer contesta req con el segundo motor; false si tiene que hacerlo PostgreSQL.
func answer(ctx context.Context, req Request, maxMatches int, wait time.Duration) (Result, bool) {
	if wait < time.Millisecond {
		return Result{}, false
	}
	r, err := req.Second.ask(ctx, req.Matcher.opts, maxMatches, req.Context, wait)
	if err != nil || r.State != jigd.CodeSearchReady || r.At != req.Second.Tx {
		return Result{}, false
	}
	hits := make(map[string]jigd.CodeSearchFile, len(r.Files))
	for _, f := range r.Files {
		hits[f.Path] = f
	}
	res := Result{Considered: len(req.Files)}
	// El orden y lo que puede salir los pone la lista, no la respuesta.
	for _, f := range req.Files {
		hit, ok := hits[f.Path]
		if !ok {
			continue
		}
		found := foundIn(hit)
		if found == nil {
			continue
		}
		res.Files = append(res.Files, FileResult{File: f, Found: found})
		res.Lines += found.Matches
		if res.Lines >= maxMatches {
			res.Cut = true
			break
		}
	}
	// Una respuesta a medias solo vale si, ya cruzada, llena el tope: con menos, puede faltar lo que la lista sí deja ver.
	if !res.Cut && !r.Whole() {
		return Result{}, false
	}
	res.Candidates = len(res.Files)
	return res, true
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

// foundIn pasa un archivo del segundo motor a la forma de Find; nil si no trae ninguna coincidencia.
func foundIn(f jigd.CodeSearchFile) *Found {
	out := &Found{Capped: f.More}
	var cur Block
	for _, l := range f.Lines {
		l.Text = strings.TrimSuffix(l.Text, "\r")
		spans := hitSpans(l)
		total := len(spans)
		line := clip(l.Text, spans[:min(total, MaxKeptSpans)])
		line.N, line.Hit = l.N, total > 0
		if len(cur) > 0 && l.N != cur[len(cur)-1].N+1 {
			out.Blocks = append(out.Blocks, cur)
			cur = nil
		}
		cur = append(cur, line)
		if total > 0 {
			out.Matches++
			out.Total += total
			out.Trimmed = out.Trimmed || total > MaxKeptSpans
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
	compareResults  = obs.NewCounterVec("jighub_code_search_compare_total", "Comparaciones entre los dos buscadores de código: igual, falta o sobra (líneas que el segundo no da o da de más), no_comparable (con su causa) o error.", "result", "cause") // idioma: no (métrica para quien opera)
	compareDuration = obs.NewHistogram("jighub_code_search_compare_duration_seconds", "Lo que tarda cada buscador de código en las búsquedas comparadas.", "engine", obs.LatencyBuckets)                                                                  // idioma: no (métrica para quien opera)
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

// unicodeClass son las clases y bordes que RE2 lee solo en ASCII y el segundo motor en Unicode.
var unicodeClass = regexp.MustCompile(`\\[bBwWdDsS]`)

func notComparable(cause string) { compareResults.Inc("no_comparable", cause) }

// compare lanza aparte la comparación de res, lo que ya contestó PostgreSQL, con el segundo motor. searchable son las huellas
// cuyo texto está en el índice: lo que PostgreSQL no mira (grande, binario, minificado) no cuenta. No espera ni gasta de nadie.
func compare(req Request, res Result, searchable map[string]bool) {
	switch {
	case !req.expressible() || req.Second.Author:
		notComparable("filtro")
		return
	case res.Cut || res.Slow || res.Broken > 0 || res.Unindexed > 0:
		notComparable("recorte")
		return
	}
	for _, f := range res.Files {
		if f.Found.Capped {
			notComparable("recorte")
			return
		}
	}
	select {
	case comparing <- struct{}{}:
	default:
		notComparable("cola")
		return
	}
	// Copias: la lista se devuelve al reparto de memoria en cuanto acaba la petición.
	paths := make(map[string]bool, len(req.Files))
	for _, f := range req.Files {
		if searchable[f.Hash] {
			paths[f.Path] = true
		}
	}
	old := map[hitLine]string{}
	for _, f := range res.Files {
		for _, b := range f.Found.Blocks {
			for _, l := range b {
				if l.Hit {
					old[hitLine{f.Path, l.N}] = l.Text
				}
			}
		}
	}
	second, o, took := *req.Second, req.Matcher.opts, res.Elapsed
	go func() {
		defer func() { <-comparing }()
		defer obs.Rescue("codesearch.comparar")
		start := time.Now()
		// Contexto propio: nada de la petición, ni su plazo ni su cuenta de llamadas.
		r, err := second.ask(context.Background(), o, engineMaxLines, 0, compareWait)
		elapsed := time.Since(start)
		switch {
		case err != nil:
			compareResults.Inc("error", "")
			return
		case r.State != jigd.CodeSearchReady:
			notComparable("estado")
			return
		case r.At != second.Tx:
			notComparable("version")
			return
		case !r.Whole():
			notComparable("recorte")
			return
		}
		got := map[hitLine]string{}
		for _, f := range r.Files {
			if f.More {
				notComparable("recorte")
				return
			}
			if !paths[f.Path] {
				continue
			}
			for _, l := range f.Lines {
				if len(hitSpans(l)) > 0 {
					got[hitLine{f.Path, l.N}] = l.Text
				}
			}
		}
		compareDuration.Observe("postgres", took)
		compareDuration.Observe("engine", elapsed)
		countDifferences(old, got, o.Word || o.Regex && unicodeClass.MatchString(o.Pattern))
	}()
}

// countDifferences cuenta cómo difieren las líneas de cada uno. Con ascii, una diferencia en una línea con letras fuera de ASCII
// es la conocida entre los dos motores.
func countDifferences(old, got map[hitLine]string, ascii bool) {
	known := false
	differs := func(a, b map[hitLine]string) bool {
		for k, text := range a {
			if _, ok := b[k]; ok {
				continue
			}
			if ascii && strings.IndexFunc(text, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0 {
				known = true
				continue
			}
			return true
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
	switch {
	case missing || extra:
	case known:
		notComparable("ascii")
	default:
		compareResults.Inc("igual", "")
	}
}
