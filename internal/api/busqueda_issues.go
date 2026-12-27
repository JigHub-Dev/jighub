package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// GET /api/v1/search/issues: buscar issues y propuestas de todos los proyectos que el token puede leer, en una sola lista
// (internal/codesearch/tickets.go, docs/diseno/BUSCAR-ISSUES-Y-PROPUESTAS.md). Los proyectos salen de la lista de visibles
// (alcance del token, 2FA, SSO, redes) antes de buscar, así que de los demás no hay resultados ni cifras.

type ticketJSON struct {
	Type    string `json:"type"` // issue | proposal
	Org     string `json:"org"`
	Project string `json:"project"`
	// Según `type` viene uno de los dos.
	Issue    *issueJSON `json:"issue,omitempty"`
	Proposal *propJSON  `json:"proposal,omitempty"`
}

func init() {
	docs["GET /api/v1/search/issues"] = opDoc{Tag: tIssues, Summary: "Buscar issues y propuestas en todos los proyectos", Perm: authz.ProjectRead,
		List: true, Resp: ticketJSON{}, Page: ticketPageJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Obligatorio, hasta 300 caracteres y 20 términos. Texto (en el título, el número o los comentarios; en propuestas, también la descripción y la conversación de la revisión), `is:issue`, `is:propuesta`, `is:open`, `is:closed`, `is:unida`, `is:borrador`, `is:lista`, `is:cambios-pedidos`, `is:aprobada`, `is:sin-revisar`, `is:desactualizada`, `is:esperando`, `is:bloqueada` (solo propuestas), `is:aceptado` (solo issues: los aceptados para contribuir), `autor:`, `is:agente`, `is:persona`, `asignado:`, `agente:`, `etiqueta:`, `no:etiqueta`, `tipo:`, `motivo:`, `org:`, `proyecto:`, `desde:`, `hasta:`, `actualizado-desde:`, `actualizado-hasta:` (AAAA-MM-DD, UTC), `creado:`/`actualizado:` con `>`, `<` o `A..B` y `orden:antiguos|actualizados|comentados`. `yo` es quien llama."}),
		Desc:  "Solo proyectos que el token puede leer; los demás no se miran ni se cuentan. Cada resultado trae `type` (`issue` o `proposal`), `org`, `project` y el objeto del mismo nombre. Las propuestas unidas no cuentan como `is:closed`. `asignado:`, `agente:`, `tipo:` y `motivo:` dejan solo issues; los de revisión, solo propuestas (con `autor:yo is:cambios-pedidos`, las tuyas que hay que rehacer). `X-Total-Count` trae cuántos cumplen; se pagina hasta el resultado 10.000. Gasta un hueco y la cuota de una búsqueda."}
}

func (a *API) registerTicketSearch() {
	a.handle("GET /api/v1/search/issues", a.need(a.ticketSearch))
}

func (a *API) ticketSearch(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.SearchDB == nil || a.iss.Issues == nil || a.iss.Labels == nil || a.prop.Props == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda no está disponible.")
		return
	}
	ctx := r.Context()
	filter, scope, err := codesearch.ParseTickets(r.URL.Query().Get("q"), c.actor.Handle)
	if err == nil { // `autor:` y `asignado:` con un nombre de antes
		filter.Author, filter.Assignee = antes.Now(r.Context(), a.d.Q, filter.Author), antes.Now(r.Context(), a.d.Q, filter.Assignee)
	}
	if err != nil {
		a.failTickets(w, r, err)
		return
	}
	limit, skip, good := issueCursor(w, r)
	if !good {
		return
	}
	if skip >= codesearch.MaxTicketDepth {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "Se pagina hasta el resultado "+strconv.Itoa(codesearch.MaxTicketDepth)+": acota la búsqueda.")
		return
	}
	limit = min(limit, codesearch.MaxTicketDepth-skip)

	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	type where struct {
		org store.Organization
		p   store.Project
		cp  conv.Project
	}
	orgs := map[uuid.UUID]store.Organization{}
	byID := map[uuid.UUID]where{}
	cps := make([]conv.Project, 0, len(visible))
	for _, p := range visible {
		org, found := orgs[p.OrgID]
		if !found {
			if org, err = a.d.Q.GetOrg(ctx, p.OrgID); err != nil {
				continue
			}
			orgs[p.OrgID] = org
		}
		cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}
		byID[p.ID] = where{org, p, cp}
		cps = append(cps, cp)
	}
	var ids []uuid.UUID
	for _, cp := range issues.Scope(cps, scope) {
		ids = append(ids, cp.ID)
	}

	// El de más dice si quedan.
	hits, total, err := codesearch.Tickets(ctx, a.t.SearchDB, ids, filter, skip, limit+1)
	if err != nil {
		a.failTickets(w, r, err)
		return
	}
	more := len(hits) > limit
	if more {
		hits = hits[:limit]
	}

	// Lo hallado se lee con lo de siempre, por proyecto.
	nums, props, propNums := map[uuid.UUID][]int{}, map[uuid.UUID][]string{}, map[uuid.UUID][]int{}
	for _, h := range hits {
		if h.Proposal {
			props[h.Project] = append(props[h.Project], strconv.Itoa(h.Number))
			propNums[h.Project] = append(propNums[h.Project], h.Number)
		} else {
			nums[h.Project] = append(nums[h.Project], h.Number)
		}
	}
	type key struct {
		p uuid.UUID
		n int
	}
	found := map[key]issues.Issue{}
	for id, ns := range nums {
		list, err := a.iss.Issues.All(ctx, byID[id].cp, issues.Query{Numbers: ns}, len(ns))
		if err != nil {
			a.failIssue(w, err)
			return
		}
		for _, i := range list {
			found[key{id, i.Number}] = i
		}
	}
	proposed := map[key]proposals.Proposal{}
	for id, ns := range propNums {
		list, err := a.prop.Props.Many(ctx, byID[id].p, ns)
		if err != nil {
			a.failProp(w, err)
			return
		}
		for n, pr := range list {
			proposed[key{id, n}] = pr
		}
	}
	labelled := map[key][]labelJSON{}
	for id, keys := range props {
		list, err := a.iss.Labels.ForSubjects(ctx, byID[id].cp, "proposal", keys)
		if err != nil {
			a.failIssue(w, err)
			return
		}
		for k, ls := range list {
			n, _ := strconv.Atoi(k)
			for _, l := range ls {
				labelled[key{id, n}] = append(labelled[key{id, n}], labelJSON{Name: l.Name, Color: l.Color})
			}
		}
	}

	out := make([]ticketJSON, 0, len(hits))
	marked, views := map[uuid.UUID][]proposals.Proposal{}, map[uuid.UUID]*propJSON{}
	for _, h := range hits {
		x := byID[h.Project]
		item := ticketJSON{Type: "issue", Org: x.org.Slug, Project: x.p.Slug}
		if h.Proposal {
			pr, still := proposed[key{h.Project, h.Number}]
			if !still { // se borró entre la búsqueda y ahora
				continue
			}
			pr.PendingApproval = "" // es de la ficha, para miembros
			view := a.propView(a.projectBase(x.org.Slug, x.p.Slug), pr)
			view.Labels = labelled[key{h.Project, h.Number}]
			item.Type, item.Proposal = "proposal", &view
			marked[h.Project], views[pr.ID] = append(marked[h.Project], pr), &view
		} else {
			i, still := found[key{h.Project, h.Number}]
			if !still {
				continue
			}
			view := issueView(a.base(x.org, x.p), i)
			item.Issue = &view
		}
		out = append(out, item)
	}
	for id, list := range marked {
		a.propMarks(ctx, byID[id].p, list, views)
	}
	if total >= 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	pg := ticketPageJSON{Page: Page[ticketJSON]{Data: out}}
	if more && skip+limit < codesearch.MaxTicketDepth {
		next := encodeCursor("o:" + strconv.Itoa(skip+limit))
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	if len(out) == 0 && skip == 0 { // puede ser un filtro de otra plataforma, buscado como texto
		pg.Hint = codesearch.ForeignFilterHint(codesearch.HintTickets, r.URL.Query().Get("q"))
	}
	ok(w, pg)
}

func (a *API) failTickets(w http.ResponseWriter, r *http.Request, err error) {
	var query *codesearch.QueryError
	switch {
	case r.Context().Err() != nil:
		fail(w, http.StatusServiceUnavailable, "server_busy", "La petición tardó demasiado.")
	case errors.As(err, &query):
		fail(w, http.StatusUnprocessableEntity, "invalid_query", query.Reason+suffix(query.Hint))
	case errors.Is(err, codesearch.ErrBusy):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas búsquedas a la vez. Vuelve a intentarlo en unos segundos.")
	case errors.Is(err, codesearch.ErrQuota):
		failSearchTime(w, err)
	case errors.Is(err, codesearch.ErrTicketsSlow):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "La búsqueda tardó demasiado: acótala con org:, proyecto: o desde:.")
	default:
		slog.Error("API: no se pudo buscar issues y propuestas", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo buscar.")
	}
}

// suffix añade la pista de un error de consulta, si la hay.
func suffix(hint string) string {
	if hint == "" {
		return ""
	}
	return " " + hint
}
