package web

// La caja de la lista de discusiones de un proyecto entiende los filtros escritos (codesearch.ParseDiscussionQuery), los
// mismos que la búsqueda en varios proyectos, y la búsqueda se puede guardar como las otras (vistas_globales.go).

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/store"
)

// filteredDiscussions busca cuando lo escrito lleva filtros. Devuelve las filas de la página, cuántas cumplen y, si no se
// pudo buscar, por qué: con un filtro que no se entiende no se busca, porque saldría de más.
func (s *Server) filteredDiscussions(ctx context.Context, ref ProjectRef, u *store.User, filter codesearch.DiscussionFilter, parseErr error, chips codesearch.DiscussionParams, page int) ([]store.ListDiscussionsRow, int, string) {
	if parseErr != nil {
		return nil, 0, parseErr.Error()
	}
	me := ""
	if u != nil {
		me = u.Handle
		viewer := u.ID
		filter.Viewer = &viewer
	}
	if err := filter.Resolve(ctx, s.q, me); err != nil {
		return nil, 0, err.Error()
	}
	filter.Apply(chips)
	page = min(page, codesearch.MaxTicketDepth/discPageSize)
	rows, total, err := codesearch.ProjectDiscussions(ctx, s.pool, ref.Project.ID, filter, (page-1)*discPageSize, discPageSize)
	switch {
	case errors.Is(err, codesearch.ErrBusy):
		return nil, 0, "Hay demasiadas búsquedas a la vez. Vuelve a intentarlo en unos segundos."
	case errors.Is(err, codesearch.ErrQuota):
		return nil, 0, "Gastaste tu tiempo de búsqueda de este minuto. " + codesearch.QuotaHint(err)
	case errors.Is(err, codesearch.ErrTicketsSlow):
		return nil, 0, "La búsqueda tardó demasiado. Escribe un texto más concreto."
	case err != nil:
		slog.ErrorContext(ctx, "discusiones del proyecto: no se pudo buscar con filtros", "error", err)
		return nil, 0, "No pudimos leer las discusiones."
	}
	return rows, max(total, 0), ""
}

// discSavedSearch es la búsqueda que se guardaría desde la lista de un proyecto: lo escrito, lo elegido en los chips como
// filtros y el proyecto, para que dé lo mismo desde donde se abra. Vacía: se está mirando la lista entera.
func discSavedSearch(vm DiscussionsVM, written codesearch.DiscussionFilter) string {
	terms := []string{}
	add := func(t string) { terms = append(terms, t) }
	if vm.Text != "" {
		add(vm.Text)
	}
	if vm.Active != "" {
		add("categoria:" + vm.Active)
	}
	if vm.State != "" {
		add("is:" + vm.State)
	}
	switch vm.Answer {
	case "sin":
		add("is:sin-responder")
	case "con":
		add("is:respondida")
	}
	if vm.Reason != "" {
		add("motivo:" + vm.Reason)
	}
	if vm.Author != "" {
		add("autor:" + vm.Author)
	}
	if vm.Label != "" {
		add(`etiqueta:"` + vm.Label + `"`)
	}
	if vm.Sort == "votos" {
		add("orden:votos")
	}
	if vm.AgentFilter.On {
		add("is:persona")
	}
	if len(terms) == 0 {
		return ""
	}
	if len(written.Projects) == 0 {
		add("proyecto:" + vm.Ref.Org.Slug + "/" + vm.Ref.Project.Slug)
	}
	return strings.Join(terms, " ")
}

// discProjectOf es la organización y el proyecto de una búsqueda guardada de uno solo («proyecto:org/nombre»).
func discProjectOf(f codesearch.DiscussionFilter) (org, project string, ok bool) {
	if len(f.Projects) != 1 {
		return "", "", false
	}
	org, project, ok = strings.Cut(f.Projects[0], "/")
	if !ok || org == "" || project == "" || (f.Org != "" && !strings.EqualFold(f.Org, org)) {
		return "", "", false
	}
	return org, project, true
}
