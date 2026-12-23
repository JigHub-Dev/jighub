package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// GET /api/v1/search/discussions: buscar discusiones en todos los proyectos que el token puede leer, también las preguntas que
// esperan respuesta. Como la de issues (busqueda_issues.go): los proyectos salen de la lista de visibles antes de buscar, así
// que de los demás no hay resultados ni cifras.

const maxDiscussionQuery = 300

type discussionFoundJSON struct {
	Org            string       `json:"org"`
	Project        string       `json:"project"`
	Number         int          `json:"number"`
	Title          string       `json:"title"`
	Category       string       `json:"category"`
	State          string       `json:"state"`
	Answered       *bool        `json:"answered,omitempty"` // solo en preguntas
	Snippet        string       `json:"snippet,omitempty"`
	Author         assigneeJSON `json:"author"`
	URL            string       `json:"url"`
	LastActivityAt time.Time    `json:"last_activity_at"`
}

func init() {
	docs["GET /api/v1/search/discussions"] = opDoc{Tag: tDiscs, Summary: "Buscar discusiones en todos los proyectos", Perm: authz.ProjectRead,
		List: true, Resp: discussionFoundJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Texto en el título, en el texto o en las respuestas, y filtros como en los issues: " + codesearch.DiscussionFiltersHint + ". Hasta 300 caracteres. Vacío: todas. Los demás parámetros mandan sobre lo mismo escrito aquí."},
			Param{Name: "state", In: "query", Type: "string", Desc: "Solo abiertas o cerradas.", Enum: []string{"abierta", "cerrada"}},
			Param{Name: "answered", In: "query", Type: "boolean", Desc: "Solo preguntas: false, sin respuesta aceptada; true, respondidas."},
			Param{Name: "author", In: "query", Type: "string", Desc: "Solo las que abrió esa cuenta; `yo` es quien llama."},
			Param{Name: "org", In: "query", Type: "string", Desc: "Solo las de los proyectos de esa organización que puedes leer."},
			Param{Name: "kind", In: "query", Type: "string", Desc: "Solo las de ese tipo de categoría.", Enum: []string{"general", "pregunta", "anuncio", "encuesta"}}),
		Desc: "Solo proyectos que el token puede leer y con las discusiones encendidas; las ocultas no salen y un texto oculto o borrado no coincide. Primero las que coinciden en el título y luego por actividad. Gasta un hueco y la cuota de una búsqueda."}
}

func (a *API) registerDiscussionSearch() {
	a.handle("GET /api/v1/search/discussions", a.need(a.discussionSearch))
}

func (a *API) discussionSearch(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda no está disponible.")
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	if utf8.RuneCountInString(strings.TrimSpace(q.Get("q"))) > maxDiscussionQuery {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "q admite hasta "+strconv.Itoa(maxDiscussionQuery)+" caracteres.")
		return
	}
	filter, err := codesearch.ParseDiscussionQuery(q.Get("q"))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", err.Error())
		return
	}
	me := ""
	if !c.actor.IsAnonymous() {
		me = c.actor.Handle
		viewer := c.actor.ID
		filter.Viewer = &viewer
	}
	if err := filter.Resolve(ctx, a.d.Q, me); err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if state := q.Get("state"); state != "" {
		if state != "abierta" && state != "cerrada" {
			failChoice(w, http.StatusBadRequest, "invalid_request", "state", []string{"abierta", "cerrada"})
			return
		}
		filter.State = state
	}
	if kind := q.Get("kind"); kind != "" {
		if !knownChoice(w, http.StatusBadRequest, "invalid_request", "kind", kind, codesearch.DiscussionKinds) {
			return
		}
		filter.Kind = kind
	}
	switch q.Get("answered") {
	case "":
	case "true":
		filter.Answered = "si"
	case "false":
		filter.Answered = "no"
	default:
		failChoice(w, http.StatusBadRequest, "invalid_request", "answered", []string{"true", "false"})
		return
	}
	var good bool
	if filter.Author, good = a.discussionAuthorFilter(w, r, c); !good {
		return
	}
	if filter.Author != "" { // author= manda sobre autor: en q
		filter.Authors = nil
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
	// Una organización que no existe y una sin proyectos a tu vista responden igual: la lista vacía.
	only, onlyOrg := strings.TrimSpace(q.Get("org")), uuid.Nil
	if only != "" {
		org, err := a.d.Q.GetOrgBySlug(ctx, only)
		switch {
		case err == nil:
			onlyOrg = org.ID
		case !errors.Is(err, pgx.ErrNoRows):
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
			return
		}
	}
	byID := map[uuid.UUID]store.Project{}
	ids := make([]uuid.UUID, 0, len(visible))
	for _, p := range visible {
		if only != "" && p.OrgID != onlyOrg {
			continue
		}
		byID[p.ID] = p
		ids = append(ids, p.ID)
	}
	// La de más dice si quedan.
	hits, total, err := codesearch.Discussions(ctx, a.t.SearchDB, ids, filter, skip, limit+1)
	if err != nil {
		a.failTickets(w, r, err)
		return
	}
	more := len(hits) > limit
	if more {
		hits = hits[:limit]
	}
	orgs := map[uuid.UUID]store.Organization{}
	out := make([]discussionFoundJSON, 0, len(hits))
	for _, h := range hits {
		p := byID[h.Project]
		org, found := orgs[p.OrgID]
		if !found {
			if org, err = a.d.Q.GetOrg(ctx, p.OrgID); err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
				return
			}
			orgs[p.OrgID] = org
		}
		snippet, _ := issues.VisibleLine(h.Snippet)
		out = append(out, discussionFoundJSON{Org: org.Slug, Project: p.Slug, Number: h.Number, Title: h.Title, Category: h.Category,
			State: h.State, Answered: h.Answered, Snippet: snippet, Author: assigneeJSON{Handle: h.Author, Kind: kindOf(h.Kind)},
			URL: a.discussionURL(org, p, int32(h.Number)), LastActivityAt: h.LastActivityAt})
	}
	if total >= 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	pg := Page[discussionFoundJSON]{Data: out}
	if more && skip+limit < codesearch.MaxTicketDepth {
		next := encodeCursor("o:" + strconv.Itoa(skip+limit))
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, pg)
}
