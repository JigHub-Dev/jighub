package web

// «Cómo citar» un proyecto con CITATION.cff en la raíz (docs/diseno/CITAR-UN-PROYECTO.md).

import (
	"net/http"

	"jighub/internal/community"
	"jighub/internal/store"
)

// CitationVM es el dato de la página.
type CitationVM struct {
	Page
	Ref    ProjectRef
	Path   string
	Text   string
	BibTeX string
	Error  string
}

func (s *Server) citePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	root, err := s.com.RootFiles(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los archivos del proyecto", err.Error())
		return
	}
	file, found := root[community.CitationFile]
	if !found {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "comunidad", "Cómo citar", Crumb{Label: "Cómo citar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	data, _, err := s.jd.ReadFile(ctx, ref.Project.JigdProject, 0, file, community.CitationMaxBytes+1)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := CitationVM{Page: pg, Ref: ref, Path: file}
	if c, err := community.ParseCitation(data); err != nil {
		vm.Error = err.Error()
	} else {
		vm.Text, vm.BibTeX = c.Text(), c.BibTeX()
	}
	s.render(w, r, http.StatusOK, citePageView(vm))
}
