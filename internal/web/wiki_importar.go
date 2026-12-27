package web

// Traer la wiki de un zip (internal/migrate/wiki_zip.go): /{org}/{proj}/wiki/-/importar.

import (
	"errors"
	"net/http"
	"strings"

	"jighub/internal/migrate"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		if s.wiki == nil {
			return
		}
		p.HandleFunc("GET /{org}/{proj}/wiki/-/importar", s.project(s.wikiImportForm))
		p.HandleFunc("POST /{org}/{proj}/wiki/-/importar", s.project(s.wikiImportUpload))
	})
}

// isWikiImport: la subida del zip, «/organización/proyecto/wiki/-/importar».
func isWikiImport(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 6 && p[3] == "wiki" && p[4] == "-" && p[5] == "importar"
}

// wikiImportMay niega, antes de recibir nada, a quien no puede editar.
func (s *Server) wikiImportMay(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) bool {
	access, err := s.wiki.Access(r.Context(), ref.Project, wikiWho(u))
	if err == nil && !access.Edit {
		err = access.Why
	}
	if err != nil {
		s.wikiFail(w, r, err)
		return false
	}
	return true
}

func (s *Server) wikiImportPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, status int, vm vtrabajo.WikiImportVM) {
	vm.Base = wikiBase(ref)
	vm.Page = s.wikiPage(w, r, ref, u, textos.IssuesDWikiImportarA.T(r.Context()), vbase.Crumb{Label: textos.IssuesDWikiImportar.T(r.Context())})
	s.render(w, r, status, vtrabajo.WikiImportView(vm))
}

func (s *Server) wikiImportForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.wikiImportMay(w, r, ref, u) {
		return
	}
	s.wikiImportPage(w, r, ref, u, http.StatusOK, vtrabajo.WikiImportVM{})
}

func (s *Server) wikiImportUpload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.wikiImportMay(w, r, ref, u) {
		return
	}
	to := wikiBase(ref) + "/-/importar"
	done, ok := s.receiveImage(w, r, to, migrate.WikiZipMax+64<<10)
	if !ok {
		return
	}
	defer done()
	if err := r.ParseMultipartForm(64 << 10); err != nil {
		msg := textos.IssuesDDiscFormMalEntero.T(r.Context())
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			msg = textos.IssuesDWikiZipGrande.T(r.Context())
		}
		s.wikiImportPage(w, r, ref, u, http.StatusBadRequest, vtrabajo.WikiImportVM{Problem: msg})
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	f, head, err := r.FormFile("zip")
	if err != nil {
		s.wikiImportPage(w, r, ref, u, http.StatusUnprocessableEntity, vtrabajo.WikiImportVM{Problem: textos.IssuesDDiscEligeZip.T(r.Context())})
		return
	}
	defer f.Close()
	who, ok := s.wikiSigned(r)
	if !ok {
		s.toLogin(w, r)
		return
	}
	res, err := migrate.ImportWikiZip(r.Context(), s.wiki, ref.Project, who, f, head.Size)
	if err != nil {
		status, msg, ok := wikiProblem(r.Context(), w, err)
		if !ok {
			s.logErr(r, err)
		}
		s.wikiImportPage(w, r, ref, u, status, vtrabajo.WikiImportVM{Problem: msg})
		return
	}
	s.wikiImportPage(w, r, ref, u, http.StatusOK, vtrabajo.WikiImportVM{Result: &res})
}
