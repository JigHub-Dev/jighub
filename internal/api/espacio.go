package api

// Qué ocupa un proyecto, desglosado, para quien lo administra (internal/espacio/desglose.go), y cuánto saldría al borrar lo
// antiguo de las ejecuciones (internal/tasks/liberar.go). Solo lectura: borrar para siempre es de una persona, en la web.

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/store"
)

// ProjectSizes mide lo que ocupa un proyecto (*espacio.Service).
type ProjectSizes interface {
	Breakdown(ctx context.Context, p store.Project) (espacio.Breakdown, error)
}

type spacePartJSON struct {
	// Key es code, git_copy, uploads, releases, packages, run_files, run_logs, proposals, issue_images, covers_wiki, checks o texts.
	Key   string `json:"key"`
	Name  string `json:"name"`
	Note  string `json:"note"`
	Bytes int64  `json:"bytes"`
}

type projectSpaceJSON struct {
	TotalBytes int64 `json:"total_bytes"`
	// Parts van de mayor a menor, sin las vacías.
	Parts []spacePartJSON `json:"parts"`
	// Stale: jig no contestó y el código es el de la última medida. CodeNotMeasured: el código no va en el total.
	Stale           bool   `json:"stale"`
	CodeNotMeasured bool   `json:"code_not_measured"`
	URL             string `json:"url"`
}

type spaceCleanupJSON struct {
	Days      int  `json:"days"`
	FilesOnly bool `json:"files_only"`
	// Runs son las ejecuciones terminadas que entran; con FilesOnly, las que tienen archivos.
	Runs      int   `json:"runs"`
	Files     int   `json:"files"`
	FileBytes int64 `json:"file_bytes"`
	LogBytes  int64 `json:"log_bytes"`
	// FreesBytes es lo que se liberaría; Batch, cuántas ejecuciones se borran cada vez.
	FreesBytes int64 `json:"frees_bytes"`
	Batch      int   `json:"batch"`
	// ConfirmURL es la página donde una persona que administra lo borra, ya con lo elegido.
	ConfirmURL string `json:"confirm_url"`
}

func (a *API) registerSpace(b string) {
	a.handle("GET "+b+"/space", a.need(a.projectSpace))
	a.handle("GET "+b+"/space/cleanup", a.need(a.spaceCleanup))
}

func init() {
	docs["GET "+projectGroup+"/space"] = opDoc{Tag: tProys, Summary: "Qué ocupa el proyecto, desglosado", Perm: authz.ProjectSettings, Resp: projectSpaceJSON{},
		Desc: "Código e historial, subidas sin entrar, versiones, paquetes, archivos y registros de ejecuciones, propuestas, imágenes, comprobaciones y conversación, en bytes. Para quien administra el proyecto."}
	docs["GET "+projectGroup+"/space/cleanup"] = opDoc{Tag: tProys, Summary: "Cuánto liberaría borrar lo antiguo de las ejecuciones", Perm: authz.ProjectSettings, Resp: spaceCleanupJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Las pedidas hace más de estos días, de 0 a 365 (por omisión, 30)."},
			{Name: "files_only", In: "query", Type: "boolean", Desc: "Solo sus archivos; el registro se queda."}},
		Desc: "No borra nada: borrar para siempre no va por token. `confirm_url` lleva a una persona que administra a la página donde hacerlo."}
}

// spaceAdmin resuelve el proyecto de la ruta para quien lo administra. Con falso ya contestó.
func (a *API) spaceAdmin(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.Slug)
		return org, p, false
	}
	if a.t.Sizes == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "El espacio no se puede medir en este servidor.")
		return org, p, false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return org, p, true
}

func (a *API) projectSpace(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.spaceAdmin(w, r, c)
	if !good {
		return
	}
	b, err := a.t.Sizes.Breakdown(r.Context(), p)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: espacio", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo medir el espacio.")
		return
	}
	out := projectSpaceJSON{TotalBytes: b.Total, Parts: []spacePartJSON{}, Stale: b.Stale, CodeNotMeasured: b.Unmeasured,
		URL: a.webURL("/" + org.Slug + "/" + p.Slug + "/ajustes/espacio")}
	for _, x := range b.Parts {
		out.Parts = append(out.Parts, spacePartJSON{Key: x.Key, Name: x.Name, Note: x.Note, Bytes: x.Bytes})
	}
	ok(w, out)
}

func (a *API) spaceCleanup(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.spaceAdmin(w, r, c)
	if !good {
		return
	}
	if a.t.TaskRuns == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las tareas en runners no están disponibles en este servidor.")
		return
	}
	q := r.URL.Query()
	days := 30
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", "days es un número de 0 a 365.")
			return
		}
		days = n
	}
	filesOnly := q.Get("files_only") == "true"
	x, err := a.t.TaskRuns.CleanupPreview(r.Context(), p, days, filesOnly)
	if err != nil {
		a.failTask(w, r, err)
		return
	}
	choice := url.Values{"dias": {strconv.Itoa(days)}, "que": {"ejecuciones"}}
	if filesOnly {
		choice.Set("que", "archivos")
	}
	ok(w, spaceCleanupJSON{Days: days, FilesOnly: filesOnly, Runs: x.Runs, Files: x.Files, FileBytes: x.FileBytes, LogBytes: x.LogBytes,
		FreesBytes: x.Bytes(), Batch: x.Batch(), ConfirmURL: a.webURL("/" + org.Slug + "/" + p.Slug + "/ajustes/espacio?" + choice.Encode())})
}
