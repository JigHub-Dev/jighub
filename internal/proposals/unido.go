package proposals

// Lo de un derivado que ya se unió en su original es un punto común, como lo traído (aldia.go): de ahí parte lo siguiente, se
// proponga o se traiga. Va ruta por ruta (commonPoint). Al proponer solo cuenta lo que el original conserva: lo que quitó, sea
// como sea, se vuelve a proponer. Al traer, lo que el original cambió encima llega como cualquier otro cambio suyo, salvo que
// conste que deshizo lo unido. Lo que se deshizo y se repuso vuelve a contar en los dos sentidos. Si la propuesta se resolvió a mano con otro nombre porque el
// original había renombrado el archivo, el nombre viejo también cuenta al traer (carried).

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/udiff"
)

// joined es hasta qué @N del derivado entró ya una ruta en el original, en qué @N del original, y si consta que se deshizo.
type joined struct {
	tx, merged uint64
	undone     bool
}

// joinedPaths dice, por ruta y en orden de entrada, lo que de `derived` (por su `trunk`) entró en `origin` hasta su @upto. Se
// parte de @start del derivado y no se pasa de su @to: una propuesta solo alarga lo unido de una ruta si su rango empieza donde
// se iba o antes, o si en el hueco la ruta no cambió. `gone` es lo mismo para las rutas que el derivado propuso y ya no iban en la
// versión que entró.
func (s *Service) joinedPaths(ctx context.Context, origin, derived store.Project, trunk string, start, to, upto uint64) (out, gone map[string][]joined, err error) {
	rows, err := s.q.ListJoinedFromSource(rls.WithOrg(ctx, origin.OrgID), store.ListJoinedFromSourceParams{
		ProjectID: origin.ID, SourceID: derived.ID, SourceTrunk: trunk, Upto: int64(min(upto, math.MaxInt64))})
	if err != nil {
		return nil, nil, err
	}
	// Antes del corte, el derivado es el original.
	if tx := derived.OriginTx; trunk == "" && tx != nil {
		start = max(start, uint64(*tx))
	}
	theirs := jigd.WithTrunk(ctx, trunk)
	out, gone = map[string][]joined{}, map[string][]joined{}
	final := map[uint64][]string{} // lo que sí iba en la versión que entró, por @N de unión
	for _, r := range rows {
		if r.Final {
			final[uint64(max(r.MergedTx, 0))] = append(final[uint64(max(r.MergedTx, 0))], r.Path, r.OldPath)
		}
	}
	for _, r := range rows {
		from, until := uint64(max(r.FromTx, 0)), uint64(max(r.ToTx, 0))
		for _, path := range []string{r.Path, r.OldPath} {
			if path == "" {
				continue
			}
			into := out
			if !r.Final {
				if slices.Contains(final[uint64(max(r.MergedTx, 0))], path) {
					continue
				}
				into = gone
			}
			at := joined{tx: start}
			if chain := out[path]; len(chain) > 0 {
				at = chain[len(chain)-1]
			}
			if until <= at.tx || until > to {
				continue
			}
			if from > at.tx {
				if at.tx == 0 {
					continue
				}
				a, err := s.fileAt(theirs, 0, derived.JigdProject, at.tx, path)
				if err != nil {
					return nil, nil, err
				}
				b, err := s.fileAt(theirs, len(a.content), derived.JigdProject, from, path)
				if err != nil {
					return nil, nil, err
				}
				if !a.same(b) {
					continue
				}
			}
			into[path] = append(into[path], joined{tx: until, merged: uint64(max(r.MergedTx, 0)), undone: r.Undone})
		}
	}
	return out, gone, nil
}

// carried pasa a lo unido el nombre viejo de un archivo que el original renombró y cuyo cambio entró con el nombre nuevo. Solo con
// el renombrado: una ruta que se sacó de la propuesta no entró, y lo del derivado ahí se conserva.
func carried(done, gone map[string][]joined, files []jigd.FileDiff) {
	for _, f := range files {
		if f.Op != "rename" || f.OldPath == "" {
			continue
		}
		for _, j := range gone[f.OldPath] {
			if slices.ContainsFunc(done[f.Path], func(n joined) bool { return n.merged == j.merged }) {
				done[f.OldPath] = append(done[f.OldPath], j)
			}
		}
		slices.SortStableFunc(done[f.OldPath], func(a, b joined) int { return cmp.Compare(a.merged, b.merged) })
	}
}

// keeps dice si `now`, lo que tiene el original, conserva lo que va de `was` a `point`. sure es false si por líneas no se sabe:
// el original cambió encima del mismo tramo o pegado a él, o no es texto.
func keeps(ctx context.Context, was, now, point file) (yes, sure bool) {
	switch {
	case now.same(point):
		return true, true
	case now.same(was):
		return false, true
	case !was.exists || !now.exists || !point.exists || isBinary(was.content) || isBinary(now.content) || isBinary(point.content):
		return false, false
	}
	// Aplicar otra vez el cambio sobre lo que hay no cambia nada si sigue puesto.
	merged, ok := udiff.Merge3(ctx, string(was.content), string(now.content), string(point.content))
	if !ok {
		return false, false
	}
	return merged == string(now.content) && (was.exec == point.exec || now.exec == point.exec), true
}

// commonPoint elige, de lo unido de una ruta (chain), lo último que cuenta: desde ahí se compara. load da lo que tenía el
// derivado en una de esas entradas (con lo traído); sin ninguna, `was`. Al proponer, cuando no se sabe si una sigue puesta,
// cuenta si no consta deshecha, y solo la desplaza otra anterior que sea exactamente lo que hay.
func commonPoint(ctx context.Context, was, now file, chain []joined, pulling bool, load func(joined) (file, bool, error)) (file, bool, error) {
	var doubt *file
	for _, j := range slices.Backward(chain) {
		point, ok, err := load(j)
		if err != nil || !ok {
			return was, ok, err
		}
		if now.same(point) {
			return point, true, nil
		}
		if doubt != nil {
			continue
		}
		switch yes, sure := keeps(ctx, was, now, point); {
		case yes || pulling && !j.undone:
			return point, true, nil
		case !sure && !j.undone:
			doubt = &point
		}
	}
	if doubt != nil {
		return *doubt, true, nil
	}
	return was, true, nil
}

// changedAfterJoin son las rutas ya unidas que el derivado dejó en su @to distintas de como entraron alguna vez y que no están en
// `have` (ordenada). El rango no siempre las trae: lo que volvió a como estaba, o se borró después de añadirlo, no sale en él.
func (s *Service) changedAfterJoin(ctx context.Context, project string, to uint64, done map[string][]joined, have []string) ([]string, error) {
	now := &listing{s: s, project: project, tx: to}
	then := map[uint64]*listing{}
	var out []string
	for _, path := range slices.Sorted(maps.Keys(done)) {
		if _, found := slices.BinarySearch(have, path); found {
			continue
		}
		for _, j := range slices.Backward(done[path]) {
			if then[j.tx] == nil {
				then[j.tx] = &listing{s: s, project: project, tx: j.tx}
			}
			changed, err := s.differing(ctx, now, then[j.tx], []string{path})
			if err != nil {
				return nil, err
			}
			if len(changed) > 0 {
				out = append(out, path)
				break
			}
		}
	}
	return out, nil
}
