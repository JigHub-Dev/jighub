package atasco

// El tronco se recuerda de una pasada a otra: a jig se le pide desde el último registro visto y no los logDepth cada vez.

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// entry es lo que las alertas miran de un registro del tronco.
type entry struct {
	tx    uint64
	ms    int64
	kind  string
	of    *uint64 // lo que deshace una reversión
	agent string
}

type seenTrunk struct {
	key     string  // jigd.ProjectKey: si la fila pasa a otro proyecto de jig, no vale
	records []entry // del más nuevo al más viejo
}

// trunk son los últimos logDepth registros del tronco, del más nuevo al más viejo.
func (s *Service) trunk(ctx context.Context, p store.Project) ([]entry, error) {
	key := jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs)
	var seen []entry
	if v, ok := s.seen.Load(p.ID); ok && v.(seenTrunk).key == key {
		seen = v.(seenTrunk).records
	}
	var from uint64
	if len(seen) > 0 {
		from = seen[0].tx
	}
	log, err := s.JD.Log(ctx, p.JigdProject, from, 0, logDepth)
	if err != nil {
		s.seen.Delete(p.ID) // por si lo que falla es pedir desde ahí
		return nil, err
	}
	records := make([]entry, len(log.Records))
	for i, r := range log.Records {
		records[i] = entry{tx: r.Tx, ms: r.TimeUnixMs, kind: r.Kind.Type, of: r.Kind.Of, agent: r.Agent}
	}
	if from > 0 {
		n := len(records)
		switch {
		case n > 0 && records[n-1].tx == from && records[n-1].ms == seen[0].ms:
			records = append(records[:n-1], seen...)
		case n == logDepth && records[n-1].tx > from: // entró más de lo que se mira: basta con lo pedido
		default: // el último visto ya no está como estaba (se sustituyó la historia o se volvió atrás)
			s.seen.Delete(p.ID)
			return s.trunk(ctx, p)
		}
	}
	records = slices.Clone(records[:min(len(records), logDepth)]) // sin la capacidad que sobre
	s.seen.Store(p.ID, seenTrunk{key: key, records: records})
	return records, nil
}

// forgetTrunks suelta lo recordado de los proyectos que ya no se miran.
func (s *Service) forgetTrunks(active []uuid.UUID) {
	s.seen.Range(func(id, _ any) bool {
		if !slices.Contains(active, id.(uuid.UUID)) {
			s.seen.Delete(id)
		}
		return true
	})
}
