package web

// Las páginas borradas de la wiki: verlas y restaurarlas desde la web. Quién puede qué lo decide el servicio, igual que en
// la API (internal/wiki/borradas.go): la cuenta que la borró o quien mantiene.

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// wikiTrash pide lo mismo que escribir: solo quien puede restaurar ve qué se borró.
func (s *Server) wikiTrash(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	list, err := s.wiki.Deleted(r.Context(), ref.Project, wikiWho(u))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	vm := vtrabajo.WikiTrashVM{Base: wikiBase(ref), Pages: list}
	vm.Page = s.wikiPage(w, r, ref, u, textos.IssuesDWikiBorradasWiki.T(r.Context()), vbase.Crumb{Label: textos.IssuesDWikiBorradas.T(r.Context())})
	s.render(w, r, http.StatusOK, vtrabajo.WikiTrashView(vm))
}

func (s *Server) wikiUndelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.wikiForm(w, r) {
		return
	}
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if r.PostFormValue("confirmo") != "si" {
		s.avisoSet(w, "aviso", textos.IssuesDWikiMarcaRestaurar.T(r.Context()))
		http.Redirect(w, r, wikiBase(ref)+"/-/borradas", http.StatusSeeOther)
		return
	}
	who, ok := s.wikiSigned(r)
	if !ok {
		s.toLogin(w, r)
		return
	}
	slug, err := s.wiki.Undelete(r.Context(), ref.Project, who, id, clientIP(r))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", textos.IssuesDWikiRestaurada.T(r.Context()))
	http.Redirect(w, r, wikiBase(ref)+"/"+slug, http.StatusSeeOther)
}
