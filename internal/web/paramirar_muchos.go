package web

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vrevision"
)

// «Avisos» con muchos agentes (docs/NOTIFICACIONES.md, «Con muchos agentes»): lo que pide algo va delante y no se queda
// fuera de la lista, y lo repetido se pliega en una fila.

const (
	inboxRecent = 200  // los avisos más nuevos que se leen siempre
	inboxDeep   = 1000 // hasta dónde se busca lo que pide algo cuando no caben
)

// inboxRows son los avisos de la lista. Si no caben, a los más nuevos se suma lo que pide algo y quedó más atrás.
func (s *Server) inboxRows(ctx context.Context, user uuid.UUID, withDone bool) ([]store.ListInboxRow, error) {
	rows, err := s.q.ListInbox(ctx, store.ListInboxParams{UserID: user, IncluirHechas: withDone, MaxFilas: inboxRecent})
	if err != nil || len(rows) < inboxRecent {
		return rows, err
	}
	all, err := s.q.ListInbox(ctx, store.ListInboxParams{UserID: user, IncluirHechas: withDone, MaxFilas: inboxDeep})
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for i, r := range all {
		if i < inboxRecent || r.State != "hecha" && !notify.Informational(r.Kind, r.Urgency) {
			out = append(out, r)
		}
	}
	return out, nil
}

// asksFirst pone delante de lo pendiente lo que pide algo; dentro de cada parte se conserva el orden.
func asksFirst(items []vrevision.InboxItem) {
	rank := func(it vrevision.InboxItem) int {
		switch {
		case it.Done:
			return 2
		case it.Informa:
			return 1
		}
		return 0
	}
	slices.SortStableFunc(items, func(a, b vrevision.InboxItem) int { return rank(a) - rank(b) })
}

type foldKey struct {
	kind, ProjectV string
	informa        bool
}

// foldRepeated deja una fila por cada tanda de avisos pendientes del mismo tipo y proyecto (desde notify.GroupFrom): la primera,
// que dice cuántos hay y lleva a verlos todos. keep es el aviso pedido en la dirección: no se pliega.
func foldRepeated(ctx context.Context, items []vrevision.InboxItem, keep string) []vrevision.InboxItem {
	agentOf := func(it vrevision.InboxItem) string {
		by, _ := it.Detail["por"].(string)
		return by
	}
	key := func(it vrevision.InboxItem) (foldKey, bool) {
		return foldKey{it.Kind, it.Project, it.Informa}, !it.Done && notify.Groupable(it.Kind, agentOf(it))
	}
	agents := map[foldKey][]string{}
	for _, it := range items {
		if k, ok := key(it); ok {
			agents[k] = append(agents[k], agentOf(it))
		}
	}
	out := make([]vrevision.InboxItem, 0, len(items))
	shown := map[foldKey]bool{}
	for _, it := range items {
		k, ok := key(it)
		if n := len(agents[k]); ok && n >= notify.GroupFrom {
			if !shown[k] {
				shown[k] = true
				it.More, it.MoreHref = n-1, vrevision.InboxQuery(it.Group, it.Project, "")
				it.Title = notify.GroupTitle(ctx, it.Kind, n, agents[k]) + " · " + it.Title
			} else if it.Key != keep {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}
