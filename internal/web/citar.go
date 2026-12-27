package web

// «Cómo citar» un proyecto con CITATION.cff en la raíz (docs/diseno/CITAR-UN-PROYECTO.md).

import (
	"net/http"

	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) citePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	root, err := s.com.RootFiles(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesCitarNoLeimos.T(ctx), err.Error())
		return
	}
	file, found := root[community.CitationFile]
	if !found {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "comunidad", textos.RevisionAgentesCitarTitulo.T(ctx), vbase.Crumb{Label: textos.RevisionAgentesCitarTitulo.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	data, _, err := s.jd.ReadFile(ctx, ref.Project.JigdProject, 0, file, community.CitationMaxBytes+1)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vbase.CitationVM{Page: pg, Ref: ref, Path: file}
	if c, err := community.ParseCitation(data); err != nil {
		vm.Error = idioma.Mensaje(ctx, err)
	} else {
		vm.Text, vm.BibTeX = c.Text(), c.BibTeX()
	}
	s.render(w, r, http.StatusOK, vbase.CitePageView(vm))
}
