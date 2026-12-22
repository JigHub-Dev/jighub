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
	"jighub/internal/issueexport"
	"jighub/internal/jobs"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		b := "/{org}/{proj}/issues/exportar"
		p.HandleFunc("GET "+b, s.project(s.issueExportPage))
		p.HandleFunc("GET "+b+"/estado", s.project(s.issueExportStatus))
		p.HandleFunc("POST "+b, s.project(s.issueExportRequest))
		p.HandleFunc("GET "+b+"/run/{id}", s.project(s.issueExportDownload))
	})
	auditLabels[audit.IssueExportRequested] = "Pidió exportar los issues"
	auditLabels[audit.IssueExportReady] = "Se preparó una exportación de issues"
	auditLabels[audit.IssueExportFailed] = "No se preparó una exportación de issues"
	auditLabels[audit.IssueExportDownloaded] = "Descargó una exportación de issues"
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
func (s *Server) exportGate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) bool {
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

// IssueExportVM es la página de exportar.
type IssueExportVM struct {
	Page Page
	Base string // /org/proyecto/issues
	Runs []IssueExportRow
}

// IssueExportRow es una exportación pedida por quien mira.
type IssueExportRow struct {
	ID       string
	State    string
	Error    string
	Issues   int
	Comments int
	Bytes    int64
	Asked    time.Time
	Expires  time.Time
	// Images van en el archivo; ImagesLeft son las de los textos que no van.
	Images     int
	ImagesLeft int
}

// Pending dice si hay alguna preparándose: la página se vuelve a pedir mientras tanto.
func (vm IssueExportVM) Pending() bool {
	for _, x := range vm.Runs {
		if x.State == "queued" || x.State == "running" {
			return true
		}
	}
	return false
}

func (s *Server) exportRows(ctx context.Context, p store.Project, u store.User) ([]IssueExportRow, error) {
	rows, err := s.q.ListIssueExports(ctx, store.ListIssueExportsParams{ProjectID: p.ID, RequestedBy: u.ID})
	if err != nil {
		return nil, err
	}
	out := make([]IssueExportRow, len(rows))
	for i, x := range rows {
		out[i] = IssueExportRow{ID: x.ID.String(), State: issueexport.ShownState(x, time.Now()), Error: x.Error, Issues: int(x.Issues), Comments: int(x.Comments),
			Bytes: x.Bytes, Asked: x.CreatedAt.Time, Expires: x.ExpiresAt.Time, Images: int(x.Images), ImagesLeft: int(x.ImagesLeft)}
	}
	return out, nil
}

func (s *Server) issueExportPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.exportGate(w, r, ref, u) || !s.confirmedFor(w, r, *u, ref.Base()+"/issues/exportar") {
		return
	}
	pg, err := s.issuePage0(r.Context(), ref, u, "Exportar issues", Crumb{Label: "Exportar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	runs, err := s.exportRows(r.Context(), ref.Project, *u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las exportaciones", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	s.render(w, r, http.StatusOK, issueExportView(IssueExportVM{Page: pg, Base: ref.Base() + "/issues", Runs: runs}))
}

func (s *Server) issueExportStatus(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.exportGate(w, r, ref, u) {
		return
	}
	runs, err := s.exportRows(r.Context(), ref.Project, *u)
	if err != nil {
		http.Error(w, "No pudimos leer las exportaciones.", http.StatusInternalServerError)
		return
	}
	s.render(w, r, http.StatusOK, issueExportList(IssueExportVM{Base: ref.Base() + "/issues", Runs: runs}))
}

func (s *Server) issueExportRequest(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	back := ref.Base() + "/issues/exportar"
	if !s.exportGate(w, r, ref, u) || !s.confirmedFor(w, r, *u, back) {
		return
	}
	if s.refuseFull(w, r, u) || !s.formOrFail(w, r) {
		return
	}
	_, err := s.IssueExports().Request(r.Context(), ref.Project, *u, r.PostFormValue("sin_imagenes") != "", clientIP(r))
	switch {
	case err == nil:
		s.avisoSet(w, "ok", "Se está preparando el archivo. Puedes cerrar esta página y volver luego.")
	case errors.Is(err, issueexport.ErrBusy), errors.Is(err, issueexport.ErrNotAllowed):
		s.avisoSet(w, "aviso", err.Error())
	default:
		s.avisoSet(w, "peligro", messageFor(r.Context(), err, "No pudimos pedir la exportación."))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (s *Server) issueExportDownload(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	back := ref.Base() + "/issues/exportar"
	if !s.exportGate(w, r, ref, u) || !s.confirmedFor(w, r, *u, back) {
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
		s.avisoSet(w, "aviso", err.Error())
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir el archivo", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	defer f.Close()
	name := issueexport.FileName(ref.Org.Slug, ref.Project.Slug, row)
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, row.FinishedAt.Time, f)
}
