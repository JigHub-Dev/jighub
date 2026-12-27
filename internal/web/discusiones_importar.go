package web

// Traer discusiones de un archivo (internal/migrate/discussions_zip.go): /{org}/{proj}/discusiones/-/importar.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// isDiscussionImport: la subida del zip, «/organización/proyecto/discusiones/-/importar».
func isDiscussionImport(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 6 && p[3] == "discusiones" && p[4] == "-" && p[5] == "importar"
}

// discussionImportMay niega, antes de recibir nada, a quien no mantiene el proyecto.
func (s *Server) discussionImportMay(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if !s.canModerate(r.Context(), u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.IssuesDDiscTraerEsDeQuien.T(r.Context()), textos.IssuesDDiscAgentesUsan.T(r.Context()))
		return false
	}
	if !ref.Project.DiscussionsOn {
		s.fail(w, r, http.StatusNotFound, textos.IssuesDDiscSinSeccion.T(r.Context()), textos.IssuesDDiscSeEncienden.T(r.Context()))
		return false
	}
	return true
}

func (s *Server) discussionImportPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, status int, vm vtrabajo.DiscussionImportVM) {
	vm.Base = ref.Base() + "/discusiones"
	vm.Page = s.lite(w, r, ref, u, "discusiones", textos.IssuesDDiscTraer.T(r.Context()), vbase.Crumb{Label: textos.IssuesDDiscTitulo.T(r.Context()), Href: vm.Base}, vbase.Crumb{Label: textos.IssuesDDiscImportar.T(r.Context())})
	s.render(w, r, status, vtrabajo.DiscussionImportView(vm))
}

func (s *Server) discussionImportForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.discussionImportMay(w, r, ref, u) {
		return
	}
	s.discussionImportPage(w, r, ref, u, http.StatusOK, vtrabajo.DiscussionImportVM{})
}

func (s *Server) discussionImportUpload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.discussionImportMay(w, r, ref, u) {
		return
	}
	to := ref.Base() + "/discusiones/-/importar"
	done, ok := s.receiveImage(w, r, to, migrate.DiscussionZipMax+64<<10)
	if !ok {
		return
	}
	defer done()
	if err := r.ParseMultipartForm(64 << 10); err != nil {
		msg := textos.IssuesDDiscFormMalEntero.T(r.Context())
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			msg = textos.IssuesDDiscZipGrande.T(r.Context())
		}
		s.discussionImportPage(w, r, ref, u, http.StatusBadRequest, vtrabajo.DiscussionImportVM{Problem: msg})
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	f, head, err := r.FormFile("zip")
	if err != nil {
		s.discussionImportPage(w, r, ref, u, http.StatusUnprocessableEntity, vtrabajo.DiscussionImportVM{Problem: textos.IssuesDDiscEligeZip.T(r.Context())})
		return
	}
	defer f.Close()
	res, err := migrate.ImportDiscussionsZip(r.Context(), s.pool, ref.Project, u.Handle, f, head.Size)
	if res.Created+res.Comments > 0 {
		s.audit.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &ref.Org.ID, Action: "project.discussion.import", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r),
			Detail: map[string]any{"discusiones": res.Created, "comentarios": res.Comments}}.By(authz.ActorOf(*u)))
	}
	if err != nil {
		status, msg, ok := wikiProblem(r.Context(), w, err)
		if !ok {
			s.logErr(r, err)
		}
		if res.Created > 0 {
			msg += textos.IssuesDDiscEntraronAlgunas.T(r.Context())
		}
		s.discussionImportPage(w, r, ref, u, status, vtrabajo.DiscussionImportVM{Problem: msg})
		return
	}
	s.discussionImportPage(w, r, ref, u, http.StatusOK, vtrabajo.DiscussionImportVM{Result: &res})
}
