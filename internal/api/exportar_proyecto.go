package api

// Exportar el proyecto entero por la API (y `jh`). El trabajo, sus reglas y lo que nunca entra en el archivo son los de la web:
// internal/projectexport. Aquí se decide la credencial: authz.ProjectExport con el token, que lo lleva si la persona lo marcó
// al aprobar `jh` o al crear un token personal o de su agente. La historia del código (correos de las firmas y todo lo que alguna vez entró, claves
// incluidas) se pide solo en la web.

import (
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/projectexport"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// ProjectExportTools conecta las exportaciones. Se conecta con SetProjectExports porque el servicio nace después que la API.
type ProjectExportTools struct {
	Exports func() *projectexport.Service
}

type projectExportJSON struct {
	ID    string   `json:"id"`
	State string   `json:"state"`           // queued | running | ready | failed | expired
	Error string   `json:"error,omitempty"` // por qué falló
	Notes []string `json:"notes"`           // lo que no cupo o no se pudo incluir
	// Bytes es cero hasta que está listo.
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	URL       string    `json:"url,omitempty"` // la página web; va al pedirla
}

func projectExportView(x store.ProjectExport) projectExportJSON {
	return projectExportJSON{ID: x.ID.String(), State: projectexport.ShownState(x, time.Now()), Error: x.Error,
		Notes: append([]string{}, x.Notes...), Bytes: x.Bytes, CreatedAt: x.CreatedAt.Time, ExpiresAt: x.ExpiresAt.Time}
}

func init() {
	e := projectGroup + "/exports"
	const who = " Pide `project.export`, que la persona marca al aprobar `jh` o al crear un token personal o de su agente, y que ella sea hoy " +
		"dueña del proyecto; un agente además tiene que contribuir en él."
	docs["POST "+e] = opDoc{Tag: tProys, Summary: "Pedir la exportación del proyecto entero", Perm: authz.ProjectExport, Resp: projectExportJSON{}, Status: 201,
		Desc: "Se prepara en segundo plano: pregunta por ella hasta que `state` sea `ready`. Sin la historia del código, que se pide en la web. Vale en un proyecto archivado." + who}
	docs["GET "+e] = opDoc{Tag: tProys, Summary: "Tus exportaciones del proyecto", Perm: authz.ProjectExport, List: true, Resp: projectExportJSON{}, Query: paged(),
		Desc: "Las diez últimas que pediste tú." + who}
	docs["GET "+e+"/{id}"] = opDoc{Tag: tProys, Summary: "Una exportación tuya del proyecto", Perm: authz.ProjectExport, Resp: projectExportJSON{},
		Desc: "La de otra persona responde 404." + who}
	docs["GET "+e+"/{id}/file"] = opDoc{Tag: tProys, Summary: "Descargar la exportación del proyecto", Perm: authz.ProjectExport, Download: "application/zip",
		Desc: "El zip. Caduca a las 24 horas, y antes si se borra u oculta algo de lo que lleva. 409 `not_ready`; 403 `lost_access` si ya no ves todo lo que nombra." + who}
}

// SetProjectExports registra las rutas de exportar el proyecto.
func (a *API) SetProjectExports(t ProjectExportTools) {
	a.whole = t
	e := projectGroup + "/exports"
	a.handle("GET "+e, a.need(a.projectExportList))
	a.handle("POST "+e, a.need(a.projectExportCreate))
	a.handle("GET "+e+"/{id}", a.need(a.projectExportGet))
	a.handle("GET "+e+"/{id}/file", a.need(a.projectExportFile))
}

// wholeExport es la puerta de estas rutas. Con false ya respondió. El token tiene que llevar el permiso y la persona, ser hoy
// quien puede exportar: ni una cosa sustituye a la otra.
func (a *API) wholeExport(w http.ResponseWriter, r *http.Request, c caller) (*projectexport.Service, store.Organization, store.Project, store.User, bool) {
	var u store.User
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return nil, org, p, u, false
	}
	if a.whole.Exports == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no ofrece esta operación por la API.")
		return nil, org, p, u, false
	}
	if c.token == nil || !a.can(r.Context(), c, authz.ProjectExport, p) {
		a.deny(w, r, c, authz.ProjectExport, "project", p.ID.String())
		return nil, org, p, u, false
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return nil, org, p, u, false
	}
	svc := a.whole.Exports()
	if !svc.Allowed(r.Context(), p, u) {
		a.deny(w, r, c, authz.ProjectExport, "project", p.ID.String())
		return nil, org, p, u, false
	}
	return svc, org, p, u, true
}

func failProjectExport(w http.ResponseWriter, err error) {
	var full *quota.Exceeded
	switch {
	case errors.Is(err, projectexport.ErrNotAllowed):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, projectexport.ErrLostAccess):
		fail(w, http.StatusForbidden, "lost_access", err.Error())
	case errors.Is(err, projectexport.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, projectexport.ErrBusy):
		failConflict(w, "busy", err)
	case errors.Is(err, projectexport.ErrNotReady):
		failConflict(w, "not_ready", err)
	case errors.Is(err, authz.ErrDiskFull):
		fail(w, http.StatusServiceUnavailable, "disk_full", authz.DiskFullMessage)
	case errors.As(err, &full):
		failQuota(w, full, full.Error())
	default:
		slog.Error("api: exportar el proyecto", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) projectExportCreate(w http.ResponseWriter, r *http.Request, c caller) {
	svc, _, p, u, good := a.wholeExport(w, r, c)
	if !good {
		return
	}
	row, err := svc.Request(r.Context(), p, u, false, c.ip)
	if err != nil {
		failProjectExport(w, err)
		return
	}
	view := projectExportView(row)
	view.URL = a.projectBase(r.PathValue("org"), p.Slug) + "/ajustes/exportar"
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(view)
}

func (a *API) projectExportList(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, p, u, good := a.wholeExport(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Q.ListProjectExports(r.Context(), store.ListProjectExportsParams{ProjectID: p.ID, RequestedBy: u.ID})
	if err != nil {
		failProjectExport(w, err)
		return
	}
	out := make([]projectExportJSON, len(rows))
	for i, x := range rows {
		out[i] = projectExportView(x)
	}
	if page, good := paginate(w, r, out, func(x projectExportJSON) string { return x.ID }, seqKey); good {
		ok(w, page)
	}
}

// ownWholeExport es la exportación {id} que pidió u en p; la de otra persona no existe.
func (a *API) ownWholeExport(w http.ResponseWriter, r *http.Request, p store.Project, u store.User) (store.ProjectExport, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failProjectExport(w, projectexport.ErrNotFound)
		return store.ProjectExport{}, false
	}
	row, err := a.d.Q.GetProjectExport(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (row.ProjectID != p.ID || row.RequestedBy != u.ID) {
		err = projectexport.ErrNotFound
	}
	if err != nil {
		failProjectExport(w, err)
		return store.ProjectExport{}, false
	}
	return row, true
}

func (a *API) projectExportGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, p, u, good := a.wholeExport(w, r, c)
	if !good {
		return
	}
	if row, good := a.ownWholeExport(w, r, p, u); good {
		ok(w, projectExportView(row))
	}
}

func (a *API) projectExportFile(w http.ResponseWriter, r *http.Request, c caller) {
	svc, org, p, u, good := a.wholeExport(w, r, c)
	if !good {
		return
	}
	asked, good := a.ownWholeExport(w, r, p, u)
	if !good {
		return
	}
	// El servicio mira lo que el archivo nombra con la cuenta; aquí, además, con el token que lo pide.
	for _, ref := range asked.Refs {
		other, err := a.d.Q.ProjectByID(r.Context(), ref)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			failProjectExport(w, err)
			return
		}
		if err != nil || !a.can(rls.WithOrg(r.Context(), other.OrgID), c, authz.ProjectRead, other) {
			failProjectExport(w, projectexport.ErrLostAccess)
			return
		}
	}
	// El servicio vuelve a mirar el dueño y el permiso, y anota la descarga.
	f, row, err := svc.Open(r.Context(), p, u, asked.ID, c.ip)
	if err != nil {
		failProjectExport(w, err)
		return
	}
	defer f.Close()
	name := projectexport.FileName(org.Slug, p.Slug, row)
	out := w.(*bufWriter).direct() // no cabe en memoria: sale según se lee
	h := out.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "private, no-store")
	http.ServeContent(out, r, name, row.FinishedAt.Time, f)
}
