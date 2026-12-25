package proposals

// Lo de un derivado que ya se unió en su original es un punto común, como lo traído (aldia.go): de ahí parte lo siguiente, se
// proponga o se traiga. Va ruta por ruta: solo cuenta lo que de verdad entró.

import (
	"context"
	"maps"
	"math"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// joined es hasta qué @N del derivado entró ya una ruta en el original, y en qué @N del original.
type joined struct{ tx, merged uint64 }

// joinedPaths dice, por ruta, lo que de `derived` (por su `trunk`) entró en `origin` hasta su @upto. Se parte de @start del
// derivado y no se pasa de su @to: una propuesta solo alarga lo unido de una ruta si su rango empieza donde se iba o antes, o si
// en el hueco la ruta no cambió.
func (s *Service) joinedPaths(ctx context.Context, origin, derived store.Project, trunk string, start, to, upto uint64) (map[string]joined, error) {
	rows, err := s.q.ListJoinedFromSource(rls.WithOrg(ctx, origin.OrgID), store.ListJoinedFromSourceParams{
		ProjectID: origin.ID, SourceID: derived.ID, SourceTrunk: trunk, Upto: int64(min(upto, math.MaxInt64))})
	if err != nil {
		return nil, err
	}
	// Antes del corte, el derivado es el original.
	if tx := derived.OriginTx; trunk == "" && tx != nil {
		start = max(start, uint64(*tx))
	}
	theirs := jigd.WithTrunk(ctx, trunk)
	out := map[string]joined{}
	for _, r := range rows {
		from, until := uint64(max(r.FromTx, 0)), uint64(max(r.ToTx, 0))
		for _, path := range []string{r.Path, r.OldPath} {
			if path == "" {
				continue
			}
			at, seen := out[path]
			if !seen {
				at.tx = start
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
					return nil, err
				}
				b, err := s.fileAt(theirs, len(a.content), derived.JigdProject, from, path)
				if err != nil {
					return nil, err
				}
				if !a.same(b) {
					continue
				}
			}
			out[path] = joined{tx: until, merged: uint64(max(r.MergedTx, 0))}
		}
	}
	return out, nil
}

// changedAfterJoin son las rutas ya unidas que el derivado dejó en su @to distintas de como entraron y que no están en `have`
// (ordenada). El rango no siempre las trae: lo que volvió a como estaba, o se borró después de añadirlo, no sale en él.
func (s *Service) changedAfterJoin(ctx context.Context, project string, to uint64, done map[string]joined, have []string) ([]string, error) {
	now := &listing{s: s, project: project, tx: to}
	then := map[uint64]*listing{}
	var out []string
	for _, path := range slices.Sorted(maps.Keys(done)) {
		if _, found := slices.BinarySearch(have, path); found {
			continue
		}
		tx := done[path].tx
		if then[tx] == nil {
			then[tx] = &listing{s: s, project: project, tx: tx}
		}
		changed, err := s.differing(ctx, now, then[tx], []string{path})
		if err != nil {
			return nil, err
		}
		out = append(out, changed...)
	}
	return out, nil
}
