package api

// GET /api/v1/search/wiki: buscar en las wikis de todos los proyectos que el token puede leer, sin preguntar proyecto por
// proyecto. Es la misma consulta que la pestaña «Wiki» de /buscar (web/busqueda_global.go): los proyectos salen de la lista
// de visibles antes de buscar, así que de los demás no hay resultados ni cifras.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

// maxWikiFound es hasta dónde se pagina; X-Total-Count dice cuántas cumplen en total.
const maxWikiFound = 200

type wikiFoundJSON struct {
	Org       string    `json:"org"`
	Project   string    `json:"project"`
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Snippet   string    `json:"snippet"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url"`
}

func init() {
	docs["GET /api/v1/search/wiki"] = opDoc{Tag: tWiki, Summary: "Buscar en las wikis de todos los proyectos", Perm: authz.ProjectRead,
		List: true, Resp: wikiFoundJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Required: true, Desc: "De 2 a 100 caracteres, sin distinguir mayúsculas ni tildes; con varias palabras, las páginas que las tienen todas; entre comillas, la frase."},
			Param{Name: "org", In: "query", Type: "string", Desc: "Solo las de los proyectos de esa organización que puedes leer."}),
		Desc: "Solo proyectos que el token puede leer y con la wiki encendida; las páginas ocultas no salen. Primero las que coinciden en el título y luego las más recientes. `X-Total-Count` trae cuántas cumplen; se pagina hasta la 200: con más, añade palabras u `org`."}
}

func (a *API) wikiSearchAll(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	text := strings.TrimSpace(r.URL.Query().Get("q"))
	patterns, first := wiki.Terms(text)
	if n := utf8.RuneCountInString(text); !utf8.ValidString(text) || strings.ContainsRune(text, 0) || n < 2 || n > 100 || len(patterns) == 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", `La búsqueda va de 2 a 100 caracteres (parámetro q): palabras (salen las páginas que las tienen todas) o una "frase".`)
		return
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	// Una organización que no existe y una sin proyectos a tu vista responden igual: la lista vacía.
	only := strings.TrimSpace(r.URL.Query().Get("org"))
	var onlyOrg uuid.UUID
	if only != "" {
		org, err := a.d.Q.GetOrgBySlug(ctx, only)
		if sinLeer(w, r, err) {
			return
		}
		onlyOrg = org.ID
	}
	ids := make([]uuid.UUID, 0, len(visible))
	for _, p := range visible {
		if only == "" || p.OrgID == onlyOrg {
			ids = append(ids, p.ID)
		}
	}
	out := []wikiFoundJSON{}
	total := int64(0)
	if len(ids) > 0 {
		in := store.SearchWikiAcrossParams{ProjectIds: ids, Patterns: patterns, First: first, ViewerIds: []uuid.UUID{}, MaxRows: maxWikiFound}
		if u, err := a.d.Q.GetUser(ctx, c.actor.ID); err == nil { // los bloqueos, como en la web
			root := community.Root(u)
			in.Viewer, in.ViewerIds = &root, []uuid.UUID{root, u.ID}
		}
		rows, err := a.d.Q.SearchWikiAcross(ctx, in)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo buscar en las wikis.")
			return
		}
		for _, h := range rows {
			total = h.Total
			out = append(out, wikiFoundJSON{Org: h.OrgSlug, Project: h.ProjectSlug, Slug: h.Slug, Title: h.Title,
				Snippet: strings.Join(strings.Fields(h.Snippet), " "), UpdatedAt: h.UpdatedAt.Time,
				URL: a.webURL("/" + h.OrgSlug + "/" + h.ProjectSlug + "/wiki/" + h.Slug)})
		}
	}
	w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
	if pg, good := paginate(w, r, out, func(h wikiFoundJSON) string { return h.Org + "/" + h.Project + "/" + h.Slug }, seqKey); good {
		ok(w, pg)
	}
}
