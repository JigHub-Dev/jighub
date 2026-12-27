package api

// GET /api/v1/search/change-comments: lo dicho al revisar los @N de todos los proyectos que el token puede leer. La búsqueda
// de cambios (busqueda_cambios.go) mira motivos, tareas y notas de jig; la conversación está aquí, en jighub.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

type changeCommentFoundJSON struct {
	Org       string       `json:"org"`
	Project   string       `json:"project"`
	Tx        uint64       `json:"tx"`
	ID        string       `json:"id"`
	Role      string       `json:"role"` // comment | description
	Author    assigneeJSON `json:"author"`
	Snippet   string       `json:"snippet"`
	CreatedAt time.Time    `json:"created_at"`
	URL       string       `json:"url"`
}

// changeCommentFilters son los de la búsqueda de cambios que aquí no filtran nada: pasarlos por alto daría de más.
var changeCommentFilters = map[string]bool{"agente": true, "agent": true, "persona": true, "human": true, "tarea": true, "task": true,
	"tipo": true, "type": true, "desde": true, "since": true, "hasta": true, "until": true, "antes": true, "before": true,
	"ruta": true, "path": true, "etiqueta": true, "label": true}

func init() {
	docs["GET /api/v1/search/change-comments"] = opDoc{Tag: tDiscs, Summary: "Buscar en la conversación de los cambios", Perm: authz.ProjectRead,
		List: true, Resp: changeCommentFoundJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Required: true, Desc: "Palabras (las tiene todas, sin distinguir mayúsculas ni tildes) o una \"frase\", hasta 300 caracteres. Admite `org:` y `proyecto:organización/nombre`; los demás filtros de la búsqueda de cambios dan 422."}),
		Desc:  "Comentarios y descripciones de los @N de los proyectos que el token puede leer, los más nuevos primero; sin lo borrado, sin enviar u oculto. Gasta un hueco y la cuota de una búsqueda."}
}

func (a *API) registerChangeCommentSearch() {
	a.handle("GET /api/v1/search/change-comments", a.need(a.changeCommentSearch))
}

func (a *API) changeCommentSearch(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda no está disponible.")
		return
	}
	ctx := r.Context()
	raw := r.URL.Query().Get("q")
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) || utf8.RuneCountInString(raw) > 300 {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "q admite hasta 300 caracteres.")
		return
	}
	only, onlySlug := "", ""
	var words []string
	for _, tok := range strings.Fields(raw) {
		key, val, found := strings.Cut(tok, ":")
		key = strings.ToLower(key)
		switch {
		case found && val != "" && key == "org":
			only = val
		case found && val != "" && (key == "proyecto" || key == "project"):
			var both bool
			if only, onlySlug, both = strings.Cut(val, "/"); !both || only == "" || onlySlug == "" {
				fail(w, http.StatusUnprocessableEntity, "invalid_query", "proyecto: se escribe como organización/nombre.")
				return
			}
		case strings.HasPrefix(tok, "-") || found && val != "" && changeCommentFilters[key]:
			fail(w, http.StatusUnprocessableEntity, "invalid_query", "En la conversación de los cambios solo valen palabras, \"frases\", org: y proyecto:organización/nombre.")
			return
		default:
			words = append(words, tok)
		}
	}
	patterns, first := wiki.Terms(strings.Join(words, " "))
	if len(patterns) == 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "Falta qué buscar: una palabra de lo que se dijo.")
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
	// Una organización o un proyecto que no existen responden como los que no están a tu vista: la lista vacía.
	var onlyOrg uuid.UUID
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
	// La de más dice si quedan.
	hits, total, err := codesearch.SearchChangeComments(ctx, a.t.SearchDB, ids, patterns, first, skip, limit+1)
	if err != nil {
		a.failTickets(w, r, err)
		return
	}
	more := len(hits) > limit
	if more {
		hits = hits[:limit]
	}
	orgs := map[uuid.UUID]store.Organization{}
	out := make([]changeCommentFoundJSON, 0, len(hits))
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
		tx, err := strconv.ParseUint(h.Tx, 10, 64)
		if err != nil {
			continue
		}
		snippet, _ := issues.VisibleLine(h.Text)
		out = append(out, changeCommentFoundJSON{Org: org.Slug, Project: p.Slug, Tx: tx, ID: h.ID.String(), Role: h.Role,
			Author: assigneeJSON{Handle: h.Author, Kind: kindOf(h.AuthorKind)}, Snippet: snippet, CreatedAt: h.CreatedAt,
			URL: a.base(org, p) + "/cambio/" + h.Tx})
	}
	if total >= 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	pg := Page[changeCommentFoundJSON]{Data: out}
	if more && skip+limit < codesearch.MaxTicketDepth {
		next := encodeCursor("o:" + strconv.Itoa(skip+limit))
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, pg)
}
