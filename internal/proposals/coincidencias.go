package proposals

import (
	"context"

	"jighub/internal/store"
)

// Qué otras propuestas abiertas tocan los mismos archivos: con muchos agentes a la vez, lo que dice antes de unir que dos se van
// a pisar, o que se está haciendo dos veces lo mismo.

const (
	maxOverlapRows = 200
	// MaxOverlaps es cuántas propuestas se nombran.
	MaxOverlaps = 20
)

// Overlap es otra propuesta abierta y los archivos que comparte.
type Overlap struct {
	Number int
	Title  string // lo escribió quien la subió: solo texto
	Author string
	Draft  bool
	Files  []string
}

// Overlaps devuelve las otras abiertas que tocan algún archivo de la versión actual de pr, por número; more dice que hay más de
// lo que se nombra. De una que no está abierta no hay nada que avisar. Quien llama ya comprobó que puede ver el proyecto.
func (s *Service) Overlaps(ctx context.Context, pr Proposal) (out []Overlap, more bool, err error) {
	if pr.State != StateOpen {
		return nil, false, nil
	}
	rows, err := s.q.ListProposalOverlaps(ctx, store.ListProposalOverlapsParams{ID: pr.ID, MaxRows: maxOverlapRows})
	if err != nil {
		return nil, false, err
	}
	more = len(rows) == maxOverlapRows
	for _, r := range rows {
		if n := len(out); n > 0 && out[n-1].Number == int(r.Number) {
			out[n-1].Files = append(out[n-1].Files, r.Path)
			continue
		}
		if len(out) == MaxOverlaps {
			return out, true, nil
		}
		out = append(out, Overlap{Number: int(r.Number), Title: r.Title, Author: r.AuthorName, Draft: r.Draft, Files: []string{r.Path}})
	}
	return out, more, nil
}
