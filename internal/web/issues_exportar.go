package web

// «Exportar issues»: pedir el archivo, ver cómo va y descargarlo. El trabajo y sus reglas están en internal/issueexport.

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issueexport"
	"jighub/internal/jobs"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		b := "/{org}/{proj}/issues/exportar"
		p.HandleFunc("GET "+b, s.project(s.issueExportPage))
		p.HandleFunc("GET "+b+"/estado", s.project(s.issueExportStatus))
		p.HandleFunc("POST "+b, s.project(s.issueExportRequest))
		p.HandleFunc("GET "+b+"/run/{id}", s.project(s.issueExportDownload))
	})
	issuesImportarAudit(audit.IssueExportRequested, textos.IssuesIExpAudPidio)
	issuesImportarAudit(audit.IssueExportReady, textos.IssuesIExpAudLista)
	issuesImportarAudit(audit.IssueExportFailed, textos.IssuesIExpAudFallo)
	issuesImportarAudit(audit.IssueExportDownloaded, textos.IssuesIExpAudDescargo)
}

// IssueExports es el servicio de exportaciones de este servidor (lo usan las páginas y la cola).
func (s *Server) IssueExports() *issueexport.Service {
	return &issueexport.Service{
		Pool: s.pool, Q: s.q, Authz: s.authz, Conv: s.conv, Issues: s.issues, Space: s.space, Audit: s.audit,
		Dir: s.cfg.DataDir, BaseURL: strings.TrimRight(s.cfg.BaseURL, "/"), Images: s.cfg.IssueImages,
		Enqueue: func(ctx context.Context, id uuid.UUID) error {
			if s.jobs == nil {
				return errors.New("sin cola de trabajos")
			}
			return jobs.EnqueueIssueExport(ctx, s.jobs, id)
		},
	}
}

// exportGate es la puerta de las páginas de exportación: una persona que mantiene el proyecto y que acaba de confirmar que es ella
// (el archivo se lleva todo el texto de los issues).
func (s *Server) exportGate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if u.Kind == "agent" || !s.authz.Can(r.Context(), authz.ActorOf(*u), authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		s.deny(w, r, ref)
		return false
	}
	noStore(w)
	return true
}

func (s *Server) exportRows(ctx context.Context, p store.Project, u store.User) ([]vtrabajo.IssueExportRow, error) {
	rows, err := s.q.ListIssueExports(ctx, store.ListIssueExportsParams{ProjectID: p.ID, RequestedBy: u.ID})
	if err != nil {
		return nil, err
	}
	out := make([]vtrabajo.IssueExportRow, len(rows))
	for i, x := range rows {
		out[i] = vtrabajo.IssueExportRow{ID: x.ID.String(), State: issueexport.ShownState(x, time.Now()), Error: x.Error, Issues: int(x.Issues), Comments: int(x.Comments),
			Bytes: x.Bytes, Asked: x.CreatedAt.Time, Expires: x.ExpiresAt.Time, Images: int(x.Images), ImagesLeft: int(x.ImagesLeft)}
	}
	return out, nil
}

func (s *Server) issueExportPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.exportGate(w, r, ref, u) {
		return
	}
	pg, err := s.issuePage0(r.Context(), ref, u, textos.IssuesIExpTitulo.T(r.Context()), vbase.Crumb{Label: textos.IssuesIExpMiga.T(r.Context())})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	runs, err := s.exportRows(r.Context(), ref.Project, *u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIExpNoLeer.T(r.Context()), textos.IssuesIExpRegistro.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vtrabajo.IssueExportView(vtrabajo.IssueExportVM{Page: pg, Base: ref.Base() + "/issues", Runs: runs}))
}

func (s *Server) issueExportStatus(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.exportGate(w, r, ref, u) {
		return
	}
	runs, err := s.exportRows(r.Context(), ref.Project, *u)
	if err != nil {
		http.Error(w, textos.IssuesIExpNoLeerPunto.T(r.Context()), http.StatusInternalServerError)
		return
	}
	s.render(w, r, http.StatusOK, vtrabajo.IssueExportList(vtrabajo.IssueExportVM{Base: ref.Base() + "/issues", Runs: runs}))
}

func (s *Server) issueExportRequest(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	back := ref.Base() + "/issues/exportar"
	if !s.exportGate(w, r, ref, u) {
		return
	}
	if s.refuseFull(w, r, u) || !s.formOrFail(w, r) {
		return
	}
	_, err := s.IssueExports().Request(r.Context(), ref.Project, *u, r.PostFormValue("sin_imagenes") != "", clientIP(r))
	switch {
	case err == nil:
		s.avisoSet(w, "ok", textos.IssuesIExpEnMarcha.T(r.Context()))
	case errors.Is(err, issueexport.ErrBusy), errors.Is(err, issueexport.ErrNotAllowed):
		s.avisoSet(w, "aviso", idioma.Mensaje(r.Context(), err))
	default:
		s.avisoSet(w, "peligro", messageFor(r.Context(), err, textos.IssuesIExpNoPedir.T(r.Context())))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (s *Server) issueExportDownload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	back := ref.Base() + "/issues/exportar"
	if !s.exportGate(w, r, ref, u) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	f, row, err := s.IssueExports().Open(r.Context(), ref.Project, *u, id, clientIP(r))
	switch {
	case errors.Is(err, issueexport.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, issueexport.ErrNotReady), errors.Is(err, issueexport.ErrLostAccess), errors.Is(err, issueexport.ErrNotAllowed):
		s.avisoSet(w, "aviso", idioma.Mensaje(r.Context(), err))
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIExpNoAbrir.T(r.Context()), textos.IssuesIExpRegistro.T(r.Context()))
		return
	}
	defer f.Close()
	name := issueexport.FileName(ref.Org.Slug, ref.Project.Slug, row)
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, row.FinishedAt.Time, f)
}
