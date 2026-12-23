package trunks

// La historia completa de un marcador: cuándo se creó, cada vez que se movió (desde dónde, quién y por qué) y, si jig la
// conserva, su borrado. La guarda jig; aquí solo se lee.

import (
	"context"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// MaxMarkerHistory son los movimientos que se enseñan de un marcador: los últimos.
const MaxMarkerHistory = 200

// historyJig es aparte de Jig para no obligar a quien no la enseña.
type historyJig interface {
	MarkHistory(ctx context.Context, project, name string) ([]jigd.MarkEvent, error)
}

// MarkerHistory da la historia del marcador name del tronco de ctx, de la más nueva a la más vieja; true si hay más de las que
// salen. Los del servidor (@verde) no tienen.
func (s *Service) MarkerHistory(ctx context.Context, p store.Project, name string) ([]jigd.MarkEvent, bool, error) {
	h, ok := s.jig.(historyJig)
	if !ok {
		return nil, false, nil
	}
	events, err := h.MarkHistory(ctx, p.JigdProject, name)
	if err != nil {
		return nil, false, err
	}
	events = slices.Clone(events)
	slices.Reverse(events)
	if len(events) > MaxMarkerHistory {
		return events[:MaxMarkerHistory], true, nil
	}
	return events, false, nil
}
