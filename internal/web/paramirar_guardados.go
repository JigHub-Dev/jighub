package web

// «Guardados» de «Avisos» tiene consultas propias: la lista principal está recortada y un aviso guardado hace tiempo caería
// fuera. No hay tope de guardados, así que la vista va por páginas.

import (
	"context"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vrevision"
)

const savedPerPage = 50

// loadSaved trae todo lo guardado que la persona todavía puede ver, sin los títulos de los motivos: los pone quien enseña la
// página (inboxTitles).
func (s *Server) loadSaved(ctx context.Context, u store.User) ([]vrevision.InboxItem, error) {
	var rows []store.ListSavedInboxRow
	var notices []store.ListSavedNoticesRow
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { rows, err = s.q.ListSavedInbox(ctx, u.ID); return },
		func(ctx context.Context) (err error) { notices, err = s.q.ListSavedNotices(ctx, &u.ID); return },
	); err != nil {
		return nil, err
	}
	readers, me := notify.NewReader(s.q), actorOf(&u)
	var of []uuid.UUID
	for _, n := range rows {
		of = append(of, notify.Named(n.Kind, n.ProjectID, n.Detail)...)
	}
	for _, n := range notices {
		of = append(of, n.ProjectID)
	}
	readers.Load(ctx, me, of)
	var items []vrevision.InboxItem
	for _, row := range rows {
		n := store.ListInboxRow(row)
		if readers.Shows(ctx, me, n.Kind, n.ProjectID, n.Detail) {
			items = append(items, inboxNotification(n))
		}
	}
	named := make([]store.ListNoticesForUserRow, len(notices))
	for i, row := range notices {
		named[i] = store.ListNoticesForUserRow(row)
	}
	ref := s.noticeRefs(ctx, u, named)
	for _, n := range named {
		if readers.Shows(ctx, me, n.Kind, &n.ProjectID, nil) {
			items = append(items, s.inboxNotice(n, ref))
		}
	}
	sortInbox(items)
	return items, nil
}

// savedPage da la página de «Guardados» que se enseña y los enlaces a las de al lado. Sin ?pag es la del aviso elegido (sel),
// para que abrir una fila o refrescar la lista no vuelva a la primera.
func savedPage(items []vrevision.InboxItem, proyecto, pag, sel string) (page []vrevision.InboxItem, prev, next string) {
	last := max(1, (len(items)+savedPerPage-1)/savedPerPage)
	n, err := strconv.Atoi(pag)
	if err != nil || n < 1 {
		n = 1
		if i := slices.IndexFunc(items, func(it vrevision.InboxItem) bool { return it.Key == sel }); i >= 0 {
			n = i/savedPerPage + 1
		}
	}
	n = min(n, last)
	href := func(n int) string {
		return vrevision.InboxQuery(vrevision.InboxSaved, proyecto, "") + "&pag=" + strconv.Itoa(n)
	}
	if n > 1 {
		prev = href(n - 1)
	}
	if n < last {
		next = href(n + 1)
	}
	from := (n - 1) * savedPerPage
	return items[from:min(from+savedPerPage, len(items))], prev, next
}
