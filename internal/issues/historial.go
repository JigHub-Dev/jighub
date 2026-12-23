package issues

import (
	"context"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// History devuelve una página de la historia de un issue (lo que se le hizo, sin los comentarios), de lo más viejo a lo
// más nuevo, tal como la ve v en la página. after es el último evento de la página anterior; next, cero si no hay más.
// Lo que nombra otros proyectos necesita en ctx quién puede leerlos (conv.WithReadable).
func (s *Service) History(ctx context.Context, p conv.Project, number int, v conv.Viewer, after int64, limit int) (entries []conv.Entry, next int64, err error) {
	if _, err := s.Get(ctx, p, number); err != nil {
		return nil, 0, err
	}
	sub := Subject(p, number)
	rows, err := s.q.ExportEventsPage(ctx, store.ExportEventsPageParams{ProjectID: p.ID, SubjectKey: sub.Key, AfterID: after, MaxRows: int32(limit) + 1})
	if err != nil {
		return nil, 0, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = rows[limit-1].ID
	}
	events := make([]store.ConvEvent, len(rows))
	renamed := false
	for i, r := range rows {
		events[i] = store.ConvEvent{ID: r.ID, Kind: r.Kind, ActorKind: r.ActorKind, ActorName: r.ActorName, Data: r.Data, CreatedAt: r.CreatedAt}
		renamed = renamed || r.Kind == "renamed"
	}
	if entries, err = s.conv.EventEntries(ctx, sub, v, events); err != nil {
		return nil, 0, err
	}
	s.Redact(ctx, p, entries)
	// Redact solo ve esta página: que se fuera a un proyecto que no se lee puede estar en otra.
	if renamed {
		to, moved, err := s.MovedTo(ctx, p.ID, number)
		if err != nil {
			return nil, 0, err
		}
		if moved && !conv.CanRead(ctx, p.ID, to.ToProjectID) {
			for _, e := range entries {
				if e.Event != nil && e.Event.Kind == "renamed" {
					conv.ForgetTitles(e.Event.Data)
				}
			}
		}
	}
	return entries, next, nil
}
