package web

// «Exportar el proyecto» (Ajustes): pedir el zip con todo, ver cómo va y descargarlo. El trabajo y sus reglas están en
// internal/projectexport; aquí van las páginas y el código, que reutiliza el recorrido de la descarga zip/tar.gz.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/projectexport"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		b := "/{org}/{proj}/ajustes/exportar"
		p.HandleFunc("GET "+b, s.project(s.projectExportPage))
		p.HandleFunc("GET "+b+"/estado", s.project(s.projectExportStatus))
		p.HandleFunc("POST "+b, s.project(s.projectExportRequest))
		p.HandleFunc("GET "+b+"/run/{id}", s.project(s.projectExportDownload))
	})
	auditLabels[audit.ProjectExportRequested] = "Pidió exportar el proyecto"
	auditLabels[audit.ProjectExportReady] = "Se preparó una exportación del proyecto"
	auditLabels[audit.ProjectExportFailed] = "No se preparó una exportación del proyecto"
	auditLabels[audit.ProjectExportDownloaded] = "Descargó una exportación del proyecto"
}

// ProjectExports es el servicio de exportaciones de proyecto de este servidor (lo usan las páginas y la cola).
func (s *Server) ProjectExports() *projectexport.Service {
	return &projectexport.Service{
		Pool: s.pool, Q: s.q, Authz: s.authz, Audit: s.audit, Space: s.space, Wiki: s.wiki, Releases: s.rels, Issues: s.IssueExports(), Boards: s.boards.svc,
		Code: s.exportCode, History: s.exportHistory, Markers: s.exportMarkers, Dir: s.cfg.DataDir, Remote: s.cfg.JigdRemoteURL(),
		Enqueue: func(ctx context.Context, id uuid.UUID) error {
			if s.jobs == nil {
				return errors.New("sin cola de trabajos")
			}
			return jobs.EnqueueProjectExport(ctx, s.jobs, id)
		},
	}
}

// salidaExportada adapta el destino de la exportación a lo que pide escribeDescarga.
type salidaExportada struct{ projectexport.CodeSink }

// Close no cierra nada: el zip del proyecto sigue con lo demás.
func (salidaExportada) Close() error { return nil }

// exportCode escribe los archivos de la punta de principal, con los topes de la descarga zip/tar.gz: entero o nada.
func (s *Server) exportCode(ctx context.Context, p store.Project, prefix string, out projectexport.CodeSink) (uint64, error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || accounts.Replaced(p.JigdProject) {
		return 0, &projectexport.Skipped{Why: "jighub no puede asegurar cuál es el código de este registro."}
	}
	root, err := s.jd.Tree(ctx, p.JigdProject, 0, "")
	if jigd.IsNotFound(err) {
		return 0, &projectexport.Skipped{Why: "el proyecto no está en jig."}
	}
	if err != nil {
		return 0, err
	}
	maxBytes, maxFiles, _ := s.descargas.topes()
	big := &projectexport.Skipped{Why: fmt.Sprintf("pasa del tope de %d archivos o %s.", maxFiles, humanSize(maxBytes))}
	walk := &descargaCaminante{jd: s.jd, project: p.JigdProject, tx: root.Tx, sem: make(chan struct{}, descargaListaPar), maxFiles: int64(maxFiles), maxBytes: maxBytes}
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
		return nil, &projectexport.Skipped{Why: "jighub no puede asegurar cuáles son los de este registro."}
	}
	res, err := s.jd.Markers(ctx, p.JigdProject)
	if jigd.IsNotFound(err) {
		return nil, &projectexport.Skipped{Why: "el proyecto no está en jig."}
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
		return 0, &projectexport.Skipped{Why: "jighub no puede asegurar cuál es el código de este registro."}
	}
	ok, err := s.jd.AcceptsGitBundle(ctx)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, &projectexport.Skipped{Why: "el jigd de este jighub todavía no sabe entregarla."}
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
		return 0, &projectexport.Skipped{Why: fmt.Sprintf("pasa de %s, lo más que cabe en este archivo.", humanSize(max))}
	case d.Reason == "private_paths":
		return 0, &projectexport.Skipped{Why: "algún cambio llevó una ruta que jig.toml marca [export] private, y jig no deja salir esa historia así."}
	case d.Reason == "private_content":
		return 0, &projectexport.Skipped{Why: "las reglas de exportación del servidor de jig encontraron contenido que no puede salir; la orden se negará igual hasta que quien administra el servidor las revise."}
	case jigd.IsNotFound(err):
		return 0, &projectexport.Skipped{Why: "el proyecto no está en jig."}
	case err != nil:
		return 0, err
	}
	return bundle.Tip, nil
}

// projectExportGate es la puerta de las páginas: el dueño del proyecto, y una persona.
func (s *Server) projectExportGate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) bool {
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

// ProjectExportVM es la página de exportar el proyecto.
type ProjectExportVM struct {
	ProjectSettingsVM
	Runs        []ProjectExportRow
	HistoryGoes bool // jigd sabe entregar la historia (puede negarse al preparar el archivo)
}

// ProjectExportRow es una exportación pedida por quien mira.
type ProjectExportRow struct {
	ID      string
	State   string
	Error   string
	Notes   []string // lo que se recortó
	History bool     // se pidió con la historia del código
	Bytes   int64
	Asked   time.Time
	Expires time.Time
}

// Pending dice si hay alguna preparándose: la página se vuelve a pedir mientras tanto.
func (vm ProjectExportVM) Pending() bool {
	for _, x := range vm.Runs {
		if x.State == "queued" || x.State == "running" {
			return true
		}
	}
	return false
}

func (s *Server) projectExportRows(ctx context.Context, p store.Project, u store.User) ([]ProjectExportRow, error) {
	rows, err := s.q.ListProjectExports(ctx, store.ListProjectExportsParams{ProjectID: p.ID, RequestedBy: u.ID})
	if err != nil {
		return nil, err
	}
	out := make([]ProjectExportRow, len(rows))
	for i, x := range rows {
		out[i] = ProjectExportRow{ID: x.ID.String(), State: projectexport.ShownState(x, time.Now()), Error: x.Error, Notes: x.Notes, History: x.WithHistory,
			Bytes: x.Bytes, Asked: x.CreatedAt.Time, Expires: x.ExpiresAt.Time}
	}
	return out, nil
}

func (s *Server) projectExportPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.projectExportGate(w, r, ref, u) {
		return
	}
	base, _, ok := s.settingsBase(w, r, ref, u, "avanzado", "Exportar el proyecto")
	if !ok {
		return
	}
	runs, err := s.projectExportRows(r.Context(), ref.Project, *u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las exportaciones", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	// Si no se puede preguntar, se anuncia: al preparar el archivo se dice si faltó.
	takes, err := s.jd.AcceptsGitBundle(r.Context())
	s.render(w, r, http.StatusOK, projectExportView(ProjectExportVM{ProjectSettingsVM: base, Runs: runs, HistoryGoes: err != nil || takes}))
}

func (s *Server) projectExportStatus(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.projectExportGate(w, r, ref, u) {
		return
	}
	runs, err := s.projectExportRows(r.Context(), ref.Project, *u)
	if err != nil {
		http.Error(w, "No pudimos leer las exportaciones.", http.StatusInternalServerError)
		return
	}
	s.render(w, r, http.StatusOK, projectExportList(ProjectExportVM{ProjectSettingsVM: ProjectSettingsVM{Ref: ref}, Runs: runs}))
}

func (s *Server) projectExportRequest(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.avisoSet(w, "ok", "Se está preparando el archivo. Puedes cerrar esta página y volver luego.")
	case errors.Is(err, projectexport.ErrBusy), errors.Is(err, projectexport.ErrNotAllowed):
		s.avisoSet(w, "aviso", err.Error())
	default:
		s.avisoSet(w, "peligro", messageFor(r.Context(), err, "No pudimos pedir la exportación."))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (s *Server) projectExportDownload(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.avisoSet(w, "aviso", err.Error())
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir el archivo", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	defer f.Close()
	name := projectexport.FileName(ref.Org.Slug, ref.Project.Slug, row)
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, row.FinishedAt.Time, f)
}
