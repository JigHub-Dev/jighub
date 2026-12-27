package web

// «Guardados» de «Avisos» tiene consultas propias: la lista principal está recortada y un aviso guardado hace tiempo caería
// fuera. No hay tope de guardados, así que la vista va por páginas.

import (
	"context"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vrevision"
)

const savedPerPage = 50

// savedRows y savedNotices son todo lo guardado, con las columnas de la lista; loadInbox quita lo que la persona ya no ve.
func (s *Server) savedRows(ctx context.Context, user uuid.UUID) ([]store.ListInboxRow, error) {
	rows, err := s.q.ListSavedInbox(ctx, user)
	if err != nil {
		return nil, savedError{err}
	}
	out := make([]store.ListInboxRow, len(rows))
	for i, row := range rows {
		out[i] = store.ListInboxRow(row)
	}
	return out, nil
}

func (s *Server) savedNotices(ctx context.Context, user uuid.UUID) ([]store.ListNoticesForUserRow, error) {
	rows, err := s.q.ListSavedNotices(ctx, &user)
	if err != nil {
		return nil, savedError{err}
	}
	out := make([]store.ListNoticesForUserRow, len(rows))
	for i, row := range rows {
		out[i] = store.ListNoticesForUserRow(row)
	}
	return out, nil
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
