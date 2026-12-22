package web

// Buscar archivos por nombre en un proyecto. Las rutas no se cargan enteras: la base devuelve como mucho fileCandidates que
// pueden coincidir (path_current) y aquí se puntúan.

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/store"
)

const (
	// fileCandidates es cuántas rutas como mucho se traen de la base para ordenar una búsqueda por nombre.
	fileCandidates = 2000
	// looseMin es lo que mide una palabra para que valga con sus letras sueltas en el nombre (como en fuzzyScore).
	looseMin = 3
	// Cada patrón se prueba contra cada ruta del proyecto y la consulta es de cualquiera, también sin cuenta: a la base van como
	// mucho maxFilePatterns (fuzzyScore y pathMatch vuelven a mirarlo todo) y las letras sueltas, solo con pocas palabras y cortas.
	maxFilePatterns = 16
	maxLooseTerms   = 4
	maxLooseBytes   = 64
)

// fileMatches son los archivos hallados, de mejor a peor y ya cortados.
type fileMatches struct {
	Paths []string
	More  int  // cuántos de los mirados quedan fuera
	Cut   bool // hay más que no se miraron
}

// findFiles busca entre los archivos de @tx los que cumplen las palabras (en minúsculas) y los filtros `ruta:`. Primero los que
// empiezan por la palabra, por índice; si ya llenan la respuesta no mira más, porque puntúan más que cualquier otro. loose admite
// letras sueltas cuando no hay nada mejor. ready es false si el índice de rutas todavía no llega a tx.
func (s *Server) findFiles(ctx context.Context, p store.Project, tx uint64, terms, paths []string, limit int, loose bool) (res fileMatches, ready bool, err error) {
	if !s.ensurePaths(ctx, p, tx) {
		return res, false, nil
	}
	seen := map[string]bool{}
	score := map[string]int{}
	add := func(found []string) {
		for _, f := range found {
			if seen[f] {
				continue
			}
			seen[f] = true
			if !pathsMatch(paths, f) || (len(paths) == 0 && isNoise(f)) {
				continue
			}
			if sc := fuzzyScore(terms, f); sc > 0 {
				score[f] = sc
				res.Paths = append(res.Paths, f)
			}
		}
	}
	if len(terms) == 1 && len(paths) == 0 {
		found, err := s.q.PathsByNamePrefix(ctx, store.PathsByNamePrefixParams{ProjectID: p.ID, Tx: int64(tx), Low: terms[0], High: terms[0] + "\U0010FFFF", Lim: fileCandidates})
		if err != nil {
			return fileMatches{}, true, err
		}
		add(found)
		res.Cut = len(res.Paths) > limit
	}
	if !res.Cut {
		patterns := []string{}
		for _, f := range paths {
			patterns = append(patterns, globLike(f))
		}
		for _, t := range terms {
			patterns = append(patterns, "%"+likeEscaper.Replace(t)+"%")
		}
		patterns = patterns[:min(len(patterns), maxFilePatterns)]
		found, err := s.q.PathsMatching(ctx, store.PathsMatchingParams{ProjectID: p.ID, Tx: int64(tx), Patterns: patterns, Lim: fileCandidates})
		if err != nil {
			return fileMatches{}, true, err
		}
		add(found)
		res.Cut = len(found) == fileCandidates
	}
	if loose && len(res.Paths) == 0 && looseWorth(terms) {
		patterns := make([]string, 0, len(terms))
		for _, t := range terms {
			patterns = append(patterns, looseRegexp(t))
		}
		found, err := s.q.PathsLoose(ctx, store.PathsLooseParams{ProjectID: p.ID, Tx: int64(tx), Patterns: patterns, Lim: fileCandidates})
		if err != nil {
			return fileMatches{}, true, err
		}
		add(found)
		res.Cut = res.Cut || len(found) == fileCandidates
	}
	// A igualdad, por ruta.
	slices.SortFunc(res.Paths, func(a, b string) int {
		if d := score[b] - score[a]; d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	if len(res.Paths) > limit {
		res.More = len(res.Paths) - limit
		res.Paths = res.Paths[:limit]
	}
	return res, true, nil
}

// looseWorth dice si merece buscar por letras sueltas: pocas palabras, ninguna larguísima y alguna desde looseMin.
func looseWorth(terms []string) bool {
	return len(terms) <= maxLooseTerms &&
		!slices.ContainsFunc(terms, func(t string) bool { return len(t) > maxLooseBytes }) &&
		slices.ContainsFunc(terms, func(t string) bool { return len(t) >= looseMin })
}

// globLike es un patrón LIKE que cumple todo lo que cumple un filtro `ruta:`. Puede sobrar: decide pathMatch.
func globLike(filter string) string {
	f := strings.ToLower(filter)
	if !strings.ContainsAny(f, "*?[") {
		return "%" + likeEscaper.Replace(f) + "%"
	}
	var b strings.Builder
	b.WriteByte('%')
	var escaped, class bool
	for _, r := range f {
		switch {
		case escaped:
			escaped = false
			if !class {
				b.WriteString(likeEscaper.Replace(string(r)))
			}
		case r == '\\':
			escaped = true
		case class:
			class = r != ']'
		case r == '[': // una clase es un carácter cualquiera
			class = true
			b.WriteByte('_')
		case r == '*':
			b.WriteByte('%')
		case r == '?':
			b.WriteByte('_')
		default:
			b.WriteString(likeEscaper.Replace(string(r)))
		}
	}
	b.WriteByte('%')
	return b.String()
}

// looseRegexp pide la palabra en la ruta o, desde looseMin, sus letras en orden dentro del nombre.
func looseRegexp(term string) string {
	re := regexp.QuoteMeta(term)
	if len(term) < looseMin {
		return re
	}
	var letters []string
	for _, r := range term {
		letters = append(letters, regexp.QuoteMeta(string(r)))
	}
	return re + "|" + strings.Join(letters, "[^/]*") + "[^/]*$"
}
