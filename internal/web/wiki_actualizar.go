package web

// Actualizar los enlaces tras renombrar una página (internal/wiki/actualizar.go), desde «Qué enlaza aquí».

import (
	"net/http"

	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) wikiRelink(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.wikiForm(w, r) {
		return
	}
	slug := r.PathValue("slug")
	if md.WikiSlug(slug) != slug || slug == "" {
		s.notFound(w, r)
		return
	}
	who, ok := s.wikiSigned(r)
	if u == nil || !ok {
		s.toLogin(w, r)
		return
	}
	done, err := s.wiki.Relink(r.Context(), ref.Project, who, slug, wikiBase(ref))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	kind, msg := "ok", "Enlaces actualizados en "+vbase.Plural(len(done.Updated), "página", "páginas")+"."
	if len(done.Skipped) > 0 {
		kind, msg = "aviso", msg+" Sin cambiar: "+vbase.Plural(len(done.Skipped), "página", "páginas")+" («"+done.Skipped[0].Title+"»: "+done.Skipped[0].Why+")"
	}
	s.avisoSet(w, kind, msg)
	http.Redirect(w, r, wikiBase(ref)+"/"+done.Page.Slug+"/enlazan", http.StatusSeeOther)
}
