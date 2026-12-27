package web

// El feed Atom de la wiki: los guardados de las páginas de un proyecto público, para seguirla con un lector de feeds. Siempre es
// la vista de quien no ha entrado: un proyecto reservado, la wiki apagada o una página oculta no dejan rastro.

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// wikiFeedHref es la dirección del feed; vacía si el proyecto no lo tiene.
func wikiFeedHref(ref vbase.ProjectRef) string {
	if ref.Project.Visibility != authz.VisPublic || secciones.Off(ref.Project, secciones.Wiki) {
		return ""
	}
	return ref.Base() + "/wiki.atom"
}

func (s *Server) wikiAtom(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, _ *store.User) {
	if wikiFeedHref(ref) == "" {
		s.notFound(w, r)
		return
	}
	if !s.anonFeed(w, r, ref.Project) {
		return
	}
	changes, err := s.wiki.Changes(r.Context(), ref.Project, wikiWho(nil))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	base := strings.TrimRight(s.cfg.BaseURL, "/") + ref.Base()
	feed := atomFeed{
		Lang: string(idioma.Actual(r.Context())), ID: base + "/wiki", Title: textos.IssuesDWikiFeedTitulo.T(r.Context(), ref.Org.Slug+"/"+ref.Project.Slug),
		Subtitle: textos.IssuesDWikiFeedNota.T(r.Context()),
		Links:    []atomLink{{Rel: "self", Type: "application/atom+xml", Href: base + "/wiki.atom"}, {Rel: "alternate", Type: "text/html", Href: base + "/wiki"}},
	}
	newest := ref.Project.CreatedAt.Time
	if len(changes) > 0 {
		newest = changes[0].At
	}
	for _, c := range changes[:min(len(changes), atomEntries)] {
		page := base + "/wiki/" + c.Slug
		what := textos.IssuesDWikiEditada.T(r.Context())
		if c.Prev == 0 {
			what = textos.IssuesDWikiPaginaNueva.T(r.Context())
		}
		if c.Note != "" {
			what += ": " + c.Note
		}
		feed.Entries = append(feed.Entries, atomEntry{
			ID: page + "/version/" + strconv.Itoa(int(c.Rev)), Title: c.Title, Updated: atomTime(c.At), Published: atomTime(c.At),
			Author: atomName{Name: c.By}, Link: atomLink{Rel: "alternate", Type: "text/html", Href: page},
			Summary: what, Content: atomText{Type: "text", Body: what},
		})
	}
	writeAtom(w, r, feed, newest, false)
}
