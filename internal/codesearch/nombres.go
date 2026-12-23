package codesearch

// Buscar archivos por su nombre o su ruta en la lista de un @N («ir a archivo»). No lee contenidos: es la misma lista de
// archivos, ya apartada y con sus topes, que usa la búsqueda de texto.

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"
)

// MaxNamed es lo más que devuelve una búsqueda por nombre.
const MaxNamed = 100

// NameQuery es lo que se pidió al buscar archivos: las palabras que debe llevar la ruta (con * o ?, un patrón) y los filtros
// ruta:, -ruta:, archivo:, -archivo:, lenguaje: y -lenguaje:.
type NameQuery struct {
	Words   []string
	Filters Filters
	// InName pide además que el nombre del archivo, y no solo sus carpetas, lleve alguna de las palabras.
	InName bool
	// After, sin palabras, sigue el listado después de esa ruta.
	After string
}

// ParseNames lee una consulta de archivos. Los errores son *QueryError o *UnknownLangError.
func ParseNames(raw string) (NameQuery, error) {
	var q NameQuery
	if len(raw) > MaxPattern {
		return q, &QueryError{Reason: "La consulta es demasiado larga."}
	}
	rest, filt := ParseQuery(raw)
	q.Filters = filt
	wild := 0
	for _, w := range strings.Fields(rest) {
		w = strings.Trim(w, `"`)
		if w == "" {
			continue
		}
		wild += strings.Count(w, "*") + strings.Count(w, "?")
		q.Words = append(q.Words, w)
	}
	switch {
	case filt.TooBig || wild > maxWildcards || len(q.Words) > maxFilters:
		return q, &QueryError{Reason: "Son demasiadas palabras, filtros o comodines.", Hint: "Usa como mucho diez, y ocho * o ?."}
	case filt.ByContent() > 0:
		return q, &QueryError{Reason: "contiene: no vale al buscar archivos.", Hint: "Busca ese texto en la búsqueda de código."}
	case filt.ByAuthor():
		return q, &QueryError{Reason: "agente: no vale al buscar archivos.", Hint: "Quién tocó un archivo sale en la búsqueda de texto y en su historia."}
	case len(q.Words) == 0 && !filt.Any():
		return q, &QueryError{Reason: "Falta el nombre que buscar.", Hint: "Por ejemplo server, *_test.go o config lenguaje:go."}
	}
	if _, unknown := resolveLangs(slices.Concat(filt.Langs, filt.NotLangs)); len(unknown) > 0 {
		return q, &UnknownLangError{Langs: unknown}
	}
	return q, nil
}

// Named son los archivos de files que cumplen q, los más probables primero (el nombre antes que la carpeta, lo escrito a mano
// antes que lo generado, la ruta corta antes que la larga), como mucho limit; total es cuántos cumplen. Sin palabras (solo
// filtros) es un listado: van por orden de ruta, desde la que sigue a q.After. Gasta como filtrar en una búsqueda: hueco, plazo
// y cuota.
func Named(ctx context.Context, files []File, q NameQuery, limit int) (hits []File, total int, err error) {
	limit = min(max(limit, 1), MaxNamed+1) // una de más dice si el listado sigue
	done, err := turn(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer done()
	deadline := time.Now().Add(min(maxFilterTime, timeLeft(ctx)))
	pass := q.Filters.PathFilter()
	words := make([]string, len(q.Words))
	globs := make([]func(string) bool, len(q.Words))
	for i, w := range q.Words {
		words[i] = strings.ToLower(w)
		globs[i] = glob(w)
	}
	type found struct{ i, rank int }
	var best []found
	order := func(a, b found) int {
		pa, pb := files[a.i].Path, files[b.i].Path
		if len(q.Words) == 0 {
			return cmp.Compare(pa, pb)
		}
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(len(pa), len(pb)), cmp.Compare(pa, pb))
	}
next:
	for i, f := range files {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			if time.Now().After(deadline) {
				return nil, 0, ErrSlowFilter
			}
		}
		if !pass(f.Path) {
			continue
		}
		lp := strings.ToLower(f.Path)
		for _, match := range globs {
			if !match(lp) {
				continue next
			}
		}
		base := path.Base(lp)
		if q.InName && !slices.ContainsFunc(words, func(w string) bool { return strings.Contains(base, w) }) {
			continue
		}
		total++
		x := found{i: i}
		if len(words) == 0 {
			if f.Path <= q.After {
				continue
			}
		} else if x.rank = nameRank(base, words); IsNoise(f.Path) {
			x.rank += 10
		}
		// Se guardan solo los limit mejores: con un árbol grande, todo puede cumplir.
		at, _ := slices.BinarySearchFunc(best, x, order)
		if at < limit {
			best = slices.Insert(best, at, x)
			best = best[:min(len(best), limit)]
		}
	}
	for _, x := range best {
		hits = append(hits, files[x.i])
	}
	return hits, total, nil
}

// nameRank puntúa el nombre de un archivo (en minúsculas) frente a las palabras buscadas: menos es mejor.
func nameRank(base string, words []string) int {
	first := words[0]
	stem := strings.TrimSuffix(base, path.Ext(base))
	switch {
	case len(words) == 1 && (base == first || stem == first):
		return 0
	case strings.HasPrefix(base, first):
		return 1
	}
	for _, w := range words {
		if !strings.Contains(base, w) {
			return 3
		}
	}
	return 2
}
