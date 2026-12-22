package api

// Llevarse y traer los issues de un proyecto en un archivo (docs/diseno/EXPORTAR-ISSUES.md). El trabajo y sus reglas son los
// de la web: internal/issueexport e internal/issueload. Aquí solo se decide qué credencial vale: un token personal con el
// permiso propio (authz.IssuesExport o authz.IssuesImport) de una persona que además podría hacerlo en la web.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issueexport"
	"jighub/internal/issuefile"
	"jighub/internal/issueload"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tokens"
)

// IssueFileTools conecta los archivos de issues. Se conecta con SetIssueFiles porque los servicios nacen después que la API.
type IssueFileTools struct {
	Exports func() *issueexport.Service
	Loads   func() *issueload.Service
	// Slot toma un puesto de los de las subidas grandes, los mismos de la web (por cuenta, dirección y organización).
	Slot func(user, org uuid.UUID, ip string) (free func(), ok bool)
	// Body pone al cuerpo de la subida el ritmo mínimo y los plazos de las de la web.
	Body func(w http.ResponseWriter, body io.Reader) io.Reader
	// MaxBody es lo más que se lee de una subida.
	MaxBody int64
}

// issueUploadDeadline es el plazo de la petición que sube un archivo: el de una subida de la web más lo que tarda en guardarlo.
const issueUploadDeadline = 18 * time.Minute

// IsIssueArchiveUpload dice si es la ruta que sube un archivo de issues. path va partido como lo parte el enrutador (una barra
// escapada dentro de un segmento no separa).
func IsIssueArchiveUpload(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 7 && p[1] == "api" && p[2] == "v1" && p[3] == "projects" && p[6] == "issue-imports"
}

// SetIssueFiles registra las rutas de exportar e importar issues.
func (a *API) SetIssueFiles(t IssueFileTools) {
	a.files = t
	e := projectGroup + "/issue-exports"
	a.handle("GET "+e, a.need(a.issueExportList))
	a.handle("POST "+e, a.need(a.issueExportCreate))
	a.handle("GET "+e+"/{id}", a.need(a.issueExportGet))
	a.handle("GET "+e+"/{id}/file", a.need(a.issueExportFile))
	i := projectGroup + "/issue-imports"
	a.handle("GET "+i, a.need(a.issueImportList))
	a.handle("POST "+i, a.need(a.issueImportUpload))
	a.handle("GET "+i+"/{id}", a.need(a.issueImportGet))
	a.handle("POST "+i+"/{id}/confirm", a.need(a.issueImportConfirm))
	a.handle("DELETE "+i+"/{id}", a.need(a.issueImportDiscard))
}

type issueExportJSON struct {
	ID    string `json:"id"`
	State string `json:"state"`           // queued | running | ready | failed | expired
	Error string `json:"error,omitempty"` // por qué falló
	// Cuántos lleva y cuánto pesa; cero hasta que está listo.
	Issues    int       `json:"issues"`
	Comments  int       `json:"comments"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	// Se pidió sin imágenes; las que van y las de los textos que no van.
	WithoutImages bool `json:"without_images"`
	Images        int  `json:"images"`
	ImagesLeft    int  `json:"images_left"`
}

type issueImportJSON struct {
	ID    string `json:"id"`
	State string `json:"state"` // uploaded | checked | confirmed | done | failed | discarded | expired
	Error string `json:"error,omitempty"`
	// Lo que el archivo dice de sí mismo; vacío hasta que se comprueba.
	Source     string     `json:"source"`
	ExportedBy string     `json:"exported_by"`
	ExportedAt *time.Time `json:"exported_at,omitempty"`
	Issues     int        `json:"issues"`
	Comments   int        `json:"comments"`
	// Neutralised son las menciones, referencias y órdenes que entran escapadas.
	Neutralised int `json:"neutralised"`
	// UntypedIssues entran sin tipo porque la organización no tiene uno con ese nombre; UnknownTypes son esos nombres, como mucho 10.
	UntypedIssues int      `json:"untyped_issues"`
	UnknownTypes  []string `json:"unknown_types"`
	// Images son las imágenes que entran; ImagesLost, las referencias de los textos que se quedan sin ella.
	Images     int       `json:"images"`
	ImagesLost int       `json:"images_lost"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	// Own: lo subió quien pregunta, que es la única persona que puede confirmarlo.
	Own bool `json:"own"`
}

func issueExportView(x store.IssueExport) issueExportJSON {
	return issueExportJSON{ID: x.ID.String(), State: issueexport.ShownState(x, time.Now()), Error: x.Error, Issues: int(x.Issues),
		Comments: int(x.Comments), Bytes: x.Bytes, CreatedAt: x.CreatedAt.Time, ExpiresAt: x.ExpiresAt.Time,
		WithoutImages: x.WithoutImages, Images: int(x.Images), ImagesLeft: int(x.ImagesLeft)}
}

func issueImportView(x store.IssueFileImport, me uuid.UUID) issueImportJSON {
	j := issueImportJSON{ID: x.ID.String(), State: issueload.ShownState(x, time.Now()), Error: x.Error, Source: x.Source,
		ExportedBy: x.ExportedBy, Issues: int(x.Issues), Comments: int(x.Comments), Neutralised: int(x.Neutralised),
		UntypedIssues: int(x.Untyped), UnknownTypes: append([]string{}, x.UnknownTypes...),
		Images: int(x.Images), ImagesLost: int(x.ImagesLost),
		CreatedAt: x.CreatedAt.Time, ExpiresAt: x.ExpiresAt.Time, Own: x.RequestedBy == me}
	if x.ExportedAt.Valid {
		j.ExportedAt = &x.ExportedAt.Time
	}
	return j
}

// personalToken dice si la petición trae un token personal usado desde fuera: ni el de un agente, ni el de una aplicación
// OAuth, ni una llamada que /mcp hace por dentro.
func personalToken(r *http.Request, c caller) bool {
	if _, internal := r.Context().Value(internalKey{}).(internalCaller); internal {
		return false
	}
	return c.token != nil && c.token.Audience == "" && c.actor.IsHuman() && strings.HasPrefix(c.token.Token.Prefix, tokens.PrefixPerson)
}

// issueArchive es la puerta de estas rutas. Devuelve el proyecto y la persona; con false ya respondió. allowed es la regla de
// la web, la del servicio: el permiso del token no la sustituye.
func (a *API) issueArchive(w http.ResponseWriter, r *http.Request, c caller, act authz.Action,
	allowed func(context.Context, store.Project, store.User) bool) (store.Organization, store.Project, store.User, bool) {
	var org store.Organization
	var p store.Project
	var u store.User
	missing := func() {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
	}
	if !personalToken(r, c) {
		a.au.Log(r.Context(), audit.Event{Action: audit.AccessDenied, ResourceKind: "api", Result: audit.Denied, IP: c.ip,
			Detail: map[string]any{"acción": string(act), "origen": "api"}}.By(c.actor))
		fail(w, http.StatusForbidden, "forbidden", "Esto solo admite un token personal de quien mantiene el proyecto.")
		return org, p, u, false
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err == nil {
		p, err = a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		missing()
		return org, p, u, false
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el proyecto.")
		return org, p, u, false
	}
	// Exportar e importar no es de lo público: también en un proyecto público, a un token sin autorizar se le dice por qué.
	// Solo responde que sí para un miembro, así que no cuenta nada a quien no lo es.
	if shut, err := a.d.Authz.SSOShutsToken(r.Context(), c.actor, org.ID); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar la política de la organización.")
		return org, p, u, false
	} else if shut {
		a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.ID.String(), Result: audit.Denied, IP: c.ip,
			Detail: map[string]any{"acción": string(act), "origen": "api", "motivo": "sso"}}.By(c.actor))
		fail(w, http.StatusForbidden, "sso_required", ssoNeeded(a.d.BaseURL, org.Slug))
		return org, p, u, false
	}
	if !a.can(r.Context(), c, act, p) {
		// Con algún alcance sobre el proyecto es un 403; sin ninguno, como si no existiera.
		if a.can(r.Context(), c, authz.ProjectRead, p) || a.can(r.Context(), c, authz.IssuesExport, p) || a.can(r.Context(), c, authz.IssuesImport, p) {
			a.deny(w, r, c, act, "project", p.ID.String())
		} else {
			missing()
		}
		return org, p, u, false
	}
	if p.JigdDoubtMs != nil {
		fail(w, http.StatusConflict, "conflict", "En jig este proyecto se volvió a crear con el mismo nombre: un dueño tiene que decidir en la web si es el mismo o es otro.")
		return org, p, u, false
	}
	if u, err = a.d.Q.GetUser(r.Context(), c.actor.ID); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return org, p, u, false
	}
	if !allowed(r.Context(), p, u) {
		a.deny(w, r, c, act, "project", p.ID.String())
		return org, p, u, false
	}
	return org, p, u, true
}

// failIssueFile traduce lo que contestan los dos servicios.
func failIssueFile(w http.ResponseWriter, err error) {
	var full *quota.Exceeded
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, issueexport.ErrNotAllowed), errors.Is(err, issueload.ErrNotAllowed):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, issueexport.ErrLostAccess):
		fail(w, http.StatusForbidden, "lost_access", err.Error())
	case errors.Is(err, issueexport.ErrNotFound), errors.Is(err, issueload.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, issueexport.ErrBusy), errors.Is(err, issueload.ErrBusy):
		fail(w, http.StatusConflict, "busy", err.Error())
	case errors.Is(err, issueexport.ErrNotReady), errors.Is(err, issueload.ErrNotReady):
		fail(w, http.StatusConflict, "not_ready", err.Error())
	case errors.Is(err, issueload.ErrNotEmpty):
		fail(w, http.StatusConflict, "not_empty", err.Error())
	case errors.As(err, &tooBig):
		fail(w, http.StatusRequestEntityTooLarge, "too_large", "El archivo es demasiado grande.")
	case errors.Is(err, issuefile.ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, authz.ErrDiskFull):
		fail(w, http.StatusServiceUnavailable, "disk_full", authz.DiskFullMessage)
	case errors.As(err, &full):
		fail(w, http.StatusPaymentRequired, "quota_exceeded", full.Error())
	default:
		slog.Error("api: archivo de issues", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

// ---- exportar ----

func (a *API) exporting(w http.ResponseWriter, r *http.Request, c caller) (*issueexport.Service, store.Organization, store.Project, store.User, bool) {
	svc := a.files.Exports()
	org, p, u, good := a.issueArchive(w, r, c, authz.IssuesExport, svc.Allowed)
	return svc, org, p, u, good
}

func (a *API) issueExportCreate(w http.ResponseWriter, r *http.Request, c caller) {
	svc, _, p, u, good := a.exporting(w, r, c)
	if !good {
		return
	}
	images := r.URL.Query().Get("images")
	if images != "" && images != "true" && images != "false" {
		fail(w, http.StatusBadRequest, "invalid_request", "`images` es `true` o `false`.")
		return
	}
	row, err := svc.Request(r.Context(), p, u, images == "false", c.ip)
	if err != nil {
		failIssueFile(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(issueExportView(row))
}

func (a *API) issueExportList(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, p, u, good := a.exporting(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Q.ListIssueExports(r.Context(), store.ListIssueExportsParams{ProjectID: p.ID, RequestedBy: u.ID})
	if err != nil {
		failIssueFile(w, err)
		return
	}
	out := make([]issueExportJSON, len(rows))
	for i, x := range rows {
		out[i] = issueExportView(x)
	}
	if page, good := paginate(w, r, out, func(x issueExportJSON) string { return x.ID }, seqKey); good {
		ok(w, page)
	}
}

// ownExport es la exportación {id} que pidió u en p; la de otra persona no existe.
func (a *API) ownExport(w http.ResponseWriter, r *http.Request, p store.Project, u store.User) (store.IssueExport, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failIssueFile(w, issueexport.ErrNotFound)
		return store.IssueExport{}, false
	}
	row, err := a.d.Q.GetIssueExport(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (row.ProjectID != p.ID || row.RequestedBy != u.ID) {
		err = issueexport.ErrNotFound
	}
	if err != nil {
		failIssueFile(w, err)
		return store.IssueExport{}, false
	}
	return row, true
}

func (a *API) issueExportGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, p, u, good := a.exporting(w, r, c)
	if !good {
		return
	}
	if row, good := a.ownExport(w, r, p, u); good {
		ok(w, issueExportView(row))
	}
}

func (a *API) issueExportFile(w http.ResponseWriter, r *http.Request, c caller) {
	svc, org, p, u, good := a.exporting(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failIssueFile(w, issueexport.ErrNotFound)
		return
	}
	// El servicio vuelve a mirar el dueño, el permiso y lo que el archivo nombra, y anota la descarga.
	f, row, err := svc.Open(r.Context(), p, u, id, c.ip)
	if err != nil {
		failIssueFile(w, err)
		return
	}
	defer f.Close()
	name := issueexport.FileName(org.Slug, p.Slug, row)
	out := w.(*bufWriter).direct() // no cabe en memoria: sale según se lee
	h := out.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "private, no-store")
	http.ServeContent(out, r, name, row.FinishedAt.Time, f)
}

// ---- importar ----

func (a *API) importing(w http.ResponseWriter, r *http.Request, c caller) (*issueload.Service, store.Organization, store.Project, store.User, bool) {
	svc := a.files.Loads()
	org, p, u, good := a.issueArchive(w, r, c, authz.IssuesImport, svc.Allowed)
	return svc, org, p, u, good
}

// importWriting es importing para lo que escribe: un proyecto archivado no importa. `writable` ya lo frena a un token que lee
// el proyecto; este puede no llevar project.read.
func (a *API) importWriting(w http.ResponseWriter, r *http.Request, c caller) (*issueload.Service, store.Organization, store.Project, store.User, bool) {
	svc, org, p, u, good := a.importing(w, r, c)
	if good && p.ArchivedAt.Valid {
		fail(w, http.StatusForbidden, codeArchived, msgArchived)
		good = false
	}
	return svc, org, p, u, good
}

// sent recuerda el fallo de lectura del cuerpo, que es de quien sube y no nuestro.
type sent struct {
	r   io.Reader
	err error
}

func (s *sent) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

func (a *API) issueImportUpload(w http.ResponseWriter, r *http.Request, c caller) {
	// Lo que se rechaza sin leer el archivo cierra la conexión: no se traga 256 MiB para nada.
	stored := false
	defer func() {
		if !stored {
			w.Header().Set("Connection", "close")
		}
	}()
	svc, org, p, u, good := a.importWriting(w, r, c)
	if !good {
		return
	}
	if !subidas.OnlyType(r, "application/zip") {
		fail(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Envía el archivo como cuerpo, con Content-Type: application/zip.")
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	free, good := a.files.Slot(u.ID, org.ID, c.ip)
	if !good {
		w.Header().Set("Retry-After", "10")
		fail(w, http.StatusTooManyRequests, "too_many_uploads", subidas.Full)
		return
	}
	defer free()
	body := &sent{r: a.files.Body(w, http.MaxBytesReader(w, r.Body, a.files.MaxBody))}
	row, err := svc.Receive(r.Context(), p, u, body, c.ip)
	var tooBig *http.MaxBytesError
	switch {
	case err != nil && body.err != nil && !errors.As(body.err, &tooBig):
		fail(w, http.StatusRequestTimeout, "too_slow", "El archivo no llegó entero o llegaba demasiado despacio. Vuelve a enviarlo.")
	case err != nil:
		failIssueFile(w, err)
	default:
		stored = true
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(issueImportView(row, u.ID))
	}
}

func (a *API) issueImportList(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, p, u, good := a.importing(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Q.ListFileImports(r.Context(), p.ID)
	if err != nil {
		failIssueFile(w, err)
		return
	}
	out := make([]issueImportJSON, len(rows))
	for i, x := range rows {
		out[i] = issueImportView(x, u.ID)
	}
	if page, good := paginate(w, r, out, func(x issueImportJSON) string { return x.ID }, seqKey); good {
		ok(w, page)
	}
}

// writeImport contesta el archivo {id} del proyecto.
func (a *API) writeImport(w http.ResponseWriter, r *http.Request, p store.Project, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failIssueFile(w, issueload.ErrNotFound)
		return
	}
	row, err := a.d.Q.GetFileImport(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.ProjectID != p.ID {
		err = issueload.ErrNotFound
	}
	if err != nil {
		failIssueFile(w, err)
		return
	}
	ok(w, issueImportView(row, u.ID))
}

func (a *API) issueImportGet(w http.ResponseWriter, r *http.Request, c caller) {
	if _, _, p, u, good := a.importing(w, r, c); good {
		a.writeImport(w, r, p, u)
	}
}

func (a *API) issueImportConfirm(w http.ResponseWriter, r *http.Request, c caller) {
	svc, _, p, u, good := a.importWriting(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failIssueFile(w, issueload.ErrNotFound)
		return
	}
	if err := svc.Confirm(r.Context(), p, u, id, c.ip); err != nil {
		failIssueFile(w, err)
		return
	}
	a.writeImport(w, r, p, u)
}

func (a *API) issueImportDiscard(w http.ResponseWriter, r *http.Request, c caller) {
	svc, _, p, u, good := a.importWriting(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failIssueFile(w, issueload.ErrNotFound)
		return
	}
	if err := svc.Discard(r.Context(), p, u, id, c.ip); err != nil {
		failIssueFile(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
