package web

// «Exportar el proyecto» (Ajustes): pedir el zip con todo, ver cómo va y descargarlo. El trabajo y sus reglas están en
// internal/projectexport; aquí van las páginas y el código, que reutiliza el recorrido de la descarga zip/tar.gz.

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/projectexport"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		b := "/{org}/{proj}/ajustes/exportar"
		p.HandleFunc("GET "+b, s.project(s.projectExportPage))
		p.HandleFunc("GET "+b+"/estado", s.project(s.projectExportStatus))
		p.HandleFunc("POST "+b, s.project(s.projectExportRequest))
		p.HandleFunc("GET "+b+"/run/{id}", s.project(s.projectExportDownload))
	})
	vbase.AuditText(audit.ProjectExportRequested, textos.EntregaDAuditExportAsked)
	vbase.AuditText(audit.ProjectExportReady, textos.EntregaDAuditExportReady)
	vbase.AuditText(audit.ProjectExportFailed, textos.EntregaDAuditExportFailed)
	vbase.AuditText(audit.ProjectExportDownloaded, textos.EntregaDAuditExportDownloaded)
}

// ProjectExports es el servicio de exportaciones de proyecto de este servidor (lo usan las páginas y la cola).
func (s *Server) ProjectExports() *projectexport.Service {
	return &projectexport.Service{
		Pool: s.pool, Q: s.q, Authz: s.authz, Audit: s.audit, Space: s.space, Wiki: s.wiki, Releases: s.rels, Issues: s.IssueExports(),
		Code: s.exportCode, History: s.exportHistory, Markers: s.exportMarkers, Dir: s.cfg.DataDir, Remote: s.cfg.JigdRemoteURL(),
		Enqueue: func(ctx context.Context, id uuid.UUID) error {
			if s.jobs == nil {
				return errors.New("sin cola de trabajos") // idioma: no, registro
			}
			return jobs.EnqueueProjectExport(ctx, s.jobs, id)
		},
	}
}

// salidaExportada adapta el destino de la exportación a lo que pide escribeDescarga.
// exportSkipped es el porqué de algo que no va: en español para el índice y traducible para el LEEME.
func exportSkipped(say textos.EntregaAFrase) *projectexport.Skipped {
	return &projectexport.Skipped{Why: say.ES(), Say: say}
}

type salidaExportada struct{ projectexport.CodeSink }

// Close no cierra nada: el zip del proyecto sigue con lo demás.
func (salidaExportada) Close() error { return nil }

// exportCode escribe los archivos de la punta de principal, con los topes de la descarga zip/tar.gz: entero o nada.
func (s *Server) exportCode(ctx context.Context, p store.Project, prefix string, out projectexport.CodeSink) (uint64, error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || accounts.Replaced(p.JigdProject) {
		return 0, exportSkipped(textos.EntregaDCodeUnsure.T)
	}
	root, err := s.jd.Tree(ctx, p.JigdProject, 0, "")
	if jigd.IsNotFound(err) {
		return 0, exportSkipped(textos.EntregaDNotInJig.T)
	}
	if err != nil {
		return 0, err
	}
	maxBytes, maxFiles, _ := s.descargas.topes()
	big := exportSkipped(func(ctx context.Context) string {
		return textos.EntregaDOverLimit.T(ctx, maxFiles, idioma.Tamano(ctx, maxBytes))
	})
	walk := &descargaCaminante{jd: s.jd, ProjectV: p.JigdProject, tx: root.Tx, sem: make(chan struct{}, descargaListaPar), vuelo: &s.descargas.vuelo, maxFiles: int64(maxFiles), maxBytes: maxBytes}
	items, err := walk.recorre(ctx, "", "", root.Entries)
	var tooBig *errDescargaGrande
	if errors.As(err, &tooBig) {
		return 0, big
	}
	if err != nil {
		return 0, err
	}
	return root.Tx, s.escribeDescarga(ctx, p.JigdProject, root.Tx, "", prefix, items, salidaExportada{out})
}

var _ escritorDescarga = salidaExportada{}

// exportMarkers lee de jig los marcadores vivos del proyecto.
func (s *Server) exportMarkers(ctx context.Context, p store.Project) ([]projectexport.Marker, error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || accounts.Replaced(p.JigdProject) {
		return nil, exportSkipped(textos.EntregaDMarkersUnsure.T)
	}
	res, err := s.jd.Markers(ctx, p.JigdProject)
	if jigd.IsNotFound(err) {
		return nil, exportSkipped(textos.EntregaDNotInJig.T)
	}
	if err != nil {
		return nil, err
	}
	out := make([]projectexport.Marker, len(res.Markers))
	for i, m := range res.Markers {
		out[i] = projectexport.Marker{Name: m.Name, Kind: m.Kind, Tx: m.Tx, Reason: m.Reason, CreatedBy: m.CreatedBy, CreatedAt: time.UnixMilli(m.CreatedMs).UTC()}
	}
	return out, nil
}

// exportHistory trae la historia de principal como `git bundle` (jig la niega si no puede salir).
func (s *Server) exportHistory(ctx context.Context, p store.Project, path string, max int64) (uint64, error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || accounts.Replaced(p.JigdProject) {
		return 0, exportSkipped(textos.EntregaDCodeUnsure.T)
	}
	ok, err := s.jd.AcceptsGitBundle(ctx)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, exportSkipped(textos.EntregaDNoBundle.T)
	}
	bundle, err := s.jd.GitBundle(ctx, p.JigdProject, 0, path, max)
	var refused *jigd.Error
	var d struct {
		Reason string `json:"reason"`
	}
	if errors.As(err, &refused) {
		_ = json.Unmarshal(refused.Details, &d)
	}
	switch {
	case errors.Is(err, jigd.ErrBundleTooLarge):
		return 0, exportSkipped(func(ctx context.Context) string { return textos.EntregaDOverBundle.T(ctx, idioma.Tamano(ctx, max)) })
	case d.Reason == "private_paths":
		return 0, exportSkipped(textos.EntregaDPrivatePaths.T)
	case d.Reason == "private_content":
		return 0, exportSkipped(textos.EntregaDPrivateContent.T)
	case jigd.IsNotFound(err):
		return 0, exportSkipped(textos.EntregaDNotInJig.T)
	case err != nil:
		return 0, err
	}
	return bundle.Tip, nil
}

// projectExportGate es la puerta de las páginas: el dueño del proyecto, y una persona.
func (s *Server) projectExportGate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if !s.ProjectExports().Allowed(r.Context(), ref.Project, *u) {
		s.deny(w, r, ref)
		return false
	}
	noStore(w)
	return true
}

func (s *Server) projectExportRows(ctx context.Context, p store.Project, u store.User) ([]vcuentas.ProjectExportRow, error) {
	rows, err := s.q.ListProjectExports(ctx, store.ListProjectExportsParams{ProjectID: p.ID, RequestedBy: u.ID})
	if err != nil {
		return nil, err
	}
	out := make([]vcuentas.ProjectExportRow, len(rows))
	for i, x := range rows {
		why := x.Error
		if why == textos.EntregaDExportFailed.En(idioma.ES) { // lo guarda jobs en español
			why = textos.EntregaDExportFailed.T(ctx)
		}
		why = textos.EntregaEGuardado(ctx, why)
		out[i] = vcuentas.ProjectExportRow{ID: x.ID.String(), State: projectexport.ShownState(x, time.Now()), Error: why, Notes: textos.EntregaEGuardados(ctx, x.Notes), History: x.WithHistory,
			Bytes: x.Bytes, Asked: x.CreatedAt.Time, Expires: x.ExpiresAt.Time}
	}
	return out, nil
}

func (s *Server) projectExportPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.projectExportGate(w, r, ref, u) {
		return
	}
	base, _, ok := s.settingsBase(w, r, ref, u, "avanzado", textos.EntregaDExportTitle.T(r.Context()))
	if !ok {
		return
	}
	runs, err := s.projectExportRows(r.Context(), ref.Project, *u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaDNoExports.T(r.Context()), textos.EntregaDOurFaultLog.T(r.Context()))
		return
	}
	// Si no se puede preguntar, se anuncia: al preparar el archivo se dice si faltó.
	takes, err := s.jd.AcceptsGitBundle(r.Context())
	s.render(w, r, http.StatusOK, vcuentas.ProjectExportView(vcuentas.ProjectExportVM{ProjectSettingsVM: base, Runs: runs, HistoryGoes: err != nil || takes}))
}

func (s *Server) projectExportStatus(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.projectExportGate(w, r, ref, u) {
		return
	}
	runs, err := s.projectExportRows(r.Context(), ref.Project, *u)
	if err != nil {
		http.Error(w, textos.EntregaDNoExportsDot.T(r.Context()), http.StatusInternalServerError)
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.ProjectExportList(vcuentas.ProjectExportVM{ProjectSettingsVM: vbase.ProjectSettingsVM{Ref: ref}, Runs: runs}))
}

func (s *Server) projectExportRequest(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	back := ref.Base() + "/ajustes/exportar"
	if !s.projectExportGate(w, r, ref, u) {
		return
	}
	if s.refuseFull(w, r, u) || !s.formOrFail(w, r) {
		return
	}
	_, err := s.ProjectExports().Request(r.Context(), ref.Project, *u, r.PostFormValue("historia") == "1", clientIP(r))
	switch {
	case err == nil:
		s.avisoSet(w, "ok", textos.EntregaDPreparing.T(r.Context()))
	case errors.Is(err, projectexport.ErrBusy), errors.Is(err, projectexport.ErrNotAllowed):
		s.avisoSet(w, "aviso", idioma.Mensaje(r.Context(), err))
	default:
		s.avisoSet(w, "peligro", messageFor(r.Context(), err, textos.EntregaDNoRequest.T(r.Context())))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (s *Server) projectExportDownload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	back := ref.Base() + "/ajustes/exportar"
	if !s.projectExportGate(w, r, ref, u) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	f, row, err := s.ProjectExports().Open(r.Context(), ref.Project, *u, id, clientIP(r))
	switch {
	case errors.Is(err, projectexport.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, projectexport.ErrNotReady), errors.Is(err, projectexport.ErrLostAccess), errors.Is(err, projectexport.ErrNotAllowed):
		s.avisoSet(w, "aviso", idioma.Mensaje(r.Context(), err))
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaDNoOpen.T(r.Context()), textos.EntregaDOurFaultLog.T(r.Context()))
		return
	}
	defer f.Close()
	name := projectexport.FileName(ref.Org.Slug, ref.Project.Slug, row)
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, row.FinishedAt.Time, f)
}
