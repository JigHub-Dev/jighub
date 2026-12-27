package api

// GET /api/v1/search/questions: las preguntas que los agentes hicieron a personas, con su respuesta, en todos los proyectos de
// los que el token es miembro. Como en la lista de un proyecto (preguntas.go), de los demás no hay resultados ni cifras.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

type questionFoundJSON struct {
	Org        string    `json:"org"`
	Project    string    `json:"project"`
	ID         string    `json:"id"`
	Agent      string    `json:"agent"`
	Question   string    `json:"question"`
	Options    []string  `json:"options"`
	Issue      int       `json:"issue,omitempty"`
	Path       string    `json:"path,omitempty"`
	State      string    `json:"state"`
	Answer     string    `json:"answer,omitempty"`
	AnsweredBy string    `json:"answered_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	URL        string    `json:"url"`
}

func init() {
	docs["GET /api/v1/search/questions"] = opDoc{Tag: tIssues, Summary: "Buscar en las preguntas de los agentes", Perm: authz.ProjectRead,
		List: true, Resp: questionFoundJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Palabras (las tiene todas, sin distinguir mayúsculas ni tildes) o una \"frase\", en la pregunta, sus opciones, la respuesta o la ruta; hasta 300 caracteres. Vacío: todas."},
			Param{Name: "state", In: "query", Type: "string", Desc: "Solo las de ese estado; `answered`, las contestadas.", Enum: []string{"waiting", "answered", "withdrawn", "expired"}},
			Param{Name: "agent", In: "query", Type: "string", Desc: "Solo las de ese agente (el nombre con que trabaja)."},
			Param{Name: "org", In: "query", Type: "string", Desc: "Solo las de los proyectos de esa organización."},
			Param{Name: "project", In: "query", Type: "string", Desc: "Solo las de ese proyecto, como `organización/proyecto`."}),
		Desc: "Solo proyectos que el token puede leer y de los que es miembro. Las más nuevas primero. Gasta un hueco y la cuota de una búsqueda."}
}

func (a *API) registerQuestionSearch() {
	a.handle("GET /api/v1/search/questions", a.need(a.questionSearch))
}

func (a *API) questionSearch(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda no está disponible.")
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > 300 {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "q admite hasta 300 caracteres.")
		return
	}
	filter := codesearch.QuestionFilter{State: q.Get("state"), Agent: q.Get("agent")}
	switch filter.State {
	case "", "waiting", "answered", "withdrawn", "expired":
	default:
		failChoice(w, http.StatusBadRequest, "invalid_request", "state", []string{"waiting", "answered", "withdrawn", "expired"})
		return
	}
	filter.Patterns, _ = wiki.Terms(text)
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
	only := strings.TrimSpace(q.Get("org"))
	onlyOrg, onlySlug := uuid.Nil, ""
	if project := strings.TrimSpace(q.Get("project")); project != "" {
		var found bool
		if only, onlySlug, found = strings.Cut(project, "/"); !found || only == "" || onlySlug == "" {
			fail(w, http.StatusBadRequest, "invalid_request", "project se escribe como organización/proyecto.")
			return
		}
	}
	// Una organización o un proyecto que no existen responden como los que no están a tu vista: la lista vacía.
	if only != "" {
		org, err := a.d.Q.GetOrgBySlug(ctx, only)
		if sinLeer(w, r, err) {
			return
		}
		onlyOrg = org.ID
	}
	byID := map[uuid.UUID]store.Project{}
	ids := make([]uuid.UUID, 0, len(visible))
	for _, p := range visible {
		if only != "" && p.OrgID != onlyOrg || onlySlug != "" && !strings.EqualFold(p.Slug, onlySlug) {
			continue
		}
		byID[p.ID] = p
		ids = append(ids, p.ID)
	}
	// El hueco y la cuota, antes de lo que cuesta: SearchQuestions usa el mismo.
	ctx = codesearch.Enter(ctx)
	defer codesearch.Leave(ctx)
	if err := codesearch.Refused(ctx); err != nil {
		a.failTickets(w, r, err)
		return
	}
	// Ser miembro cuesta varias consultas y a la vista están todos los públicos: se pregunta solo por los que tienen preguntas.
	asked, err := codesearch.AskedProjects(ctx, a.t.SearchDB, ids)
	if err != nil {
		a.failTickets(w, r, err)
		return
	}
	ids = ids[:0]
	for _, id := range asked {
		if p, found := byID[id]; found && a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
			ids = append(ids, id)
		}
	}
	// La de más dice si quedan.
	hits, total, err := codesearch.SearchQuestions(ctx, a.t.SearchDB, ids, filter, skip, limit+1)
	if err != nil {
		a.failTickets(w, r, err)
		return
	}
	more := len(hits) > limit
	if more {
		hits = hits[:limit]
	}
	orgs := map[uuid.UUID]store.Organization{}
	out := make([]questionFoundJSON, 0, len(hits))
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
		options := h.Options
		if options == nil {
			options = []string{}
		}
		out = append(out, questionFoundJSON{Org: org.Slug, Project: p.Slug, ID: h.ID.String(), Agent: h.Agent, Question: h.Question,
			Options: options, Issue: h.Issue, Path: h.Path, State: h.State, Answer: h.Answer, AnsweredBy: h.AnsweredBy,
			CreatedAt: h.CreatedAt, URL: a.base(org, p) + "/preguntas#p-" + h.ID.String()})
	}
	if total >= 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	pg := Page[questionFoundJSON]{Data: out}
	if more && skip+limit < codesearch.MaxTicketDepth {
		next := encodeCursor("o:" + strconv.Itoa(skip+limit))
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, pg)
}
