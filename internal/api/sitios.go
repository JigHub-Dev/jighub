package api

// El sitio web de un proyecto por la API (docs/diseno/SITIOS.md): leerlo, encenderlo, cambiarlo y apagarlo, personas y agentes
// Leerlo pide ajustes o publicar; encender, cambiar y apagar, el permiso de publicar (project.visibility). Las rutas las registra SetSites, que solo se llama con JIGHUB_SITES_DOMAIN: sin él no existen.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/sites"
	"jighub/internal/store"
)

// SiteTools es lo que la API de sitios toma de la web, que es quien sabe servirlos.
type SiteTools struct {
	URL       func(label string) string
	Withdrawn func(ctx context.Context, p store.Project) (bool, error)
	// FolderCheck dice si en la punta del tronco folder no es una carpeta, y en qué @N miró.
	FolderCheck func(ctx context.Context, p store.Project, folder string) (at uint64, missing bool, err error)
	// Serving dice qué sirve ahora un sitio encendido con esa carpeta y ese modo.
	Serving func(ctx context.Context, p store.Project, folder, mode string) (SiteServing, error)
}

// SiteServing es lo que sirve un sitio encendido y lo que hace falta para explicar por qué.
type SiteServing struct {
	Tip       uint64
	Published uint64 // el @N que se sirve; 0, ninguno
	VerifyOn  bool
	Verifying bool
	// LoginRequired: solo se abre con la sesión de un navegador; un token no la tiene.
	LoginRequired bool
	FolderMissing bool // en Published la carpeta no está
	NoIndex       bool // en Published la carpeta no tiene index.html
}

// siteProblem explica lo que impide ver el sitio, o lo que lo deja atrás del tronco, y cómo se arregla. Vacío: nada.
func siteProblem(folder, mode string, v SiteServing) (code, detail string) {
	behind := ""
	if mode == sites.ModeGreen && v.Published < v.Tip {
		why := "lo posterior no está en verde (mira por qué en el estado de la verificación)"
		switch {
		case !v.VerifyOn:
			why = "la verificación está apagada, así que no avanzará hasta que se encienda"
		case v.Verifying:
			why = "lo posterior se está probando"
		}
		behind = fmt.Sprintf("El tronco va en @%d y %s. Se publica solo al ponerse en verde: no hay que volver a publicar.", v.Tip, why)
	}
	switch {
	case v.Published == 0 && v.Tip == 0:
		return "empty", "El tronco todavía no tiene ningún cambio: se publica solo cuando entre uno."
	case v.Published == 0 && !v.VerifyOn:
		return "verification_off", "No hay nada publicado: la verificación del proyecto está apagada y no habrá verde. Enciende la verificación; publicar `tronco` sin exigir verde lo decide una persona."
	case v.Published == 0:
		return "not_green", fmt.Sprintf("No hay nada publicado: ningún cambio ha pasado todavía las pruebas (el tronco va en @%d).", v.Tip)
	case v.FolderMissing:
		return "folder_missing", strings.TrimSpace(fmt.Sprintf("En @%d no existe la carpeta «%s»: todo responde 404. Entra un cambio que la traiga o cambia `folder`. %s", v.Published, folder, behind))
	case v.NoIndex:
		return "no_index", strings.TrimSpace(fmt.Sprintf("En @%d la carpeta no tiene index.html: la portada responde 404. jighub no construye nada: tiene que entrar el HTML ya generado. %s", v.Published, behind))
	case behind != "":
		return "behind", behind
	}
	return "", ""
}

// SetNoSites contesta las rutas del sitio en una instalación que no sirve sitios. No van en Routes: no salen en la
// especificación.
func (a *API) SetNoSites() {
	// Con o sin credencial se contesta lo mismo: la ruta no existe aquí, y solo se dice algo de la instalación.
	off := func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "not_found", "Esta instalación no tiene sitios web activados: los activa quien la administra, dándoles un dominio aparte en JIGHUB_SITES_DOMAIN.")
	}
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		a.mux.HandleFunc(m+" /api/v1/projects/{org}/{project}/site", off)
	}
}

// SetSites registra las rutas de sitios.
func (a *API) SetSites(t SiteTools) {
	a.sites = t
	b := "/api/v1/projects/{org}/{project}/site"
	a.handle("GET "+b, a.need(a.siteGet))
	a.handle("PUT "+b, a.need(a.sitePut))
	a.handle("DELETE "+b, a.need(a.siteDelete))
}

type siteJSON struct {
	Enabled       bool       `json:"enabled"`
	URL           string     `json:"url"`
	Folder        string     `json:"folder"`
	Publish       string     `json:"publish"` // tronco | verde
	EnabledAt     *time.Time `json:"enabled_at"`
	Blocked       bool       `json:"blocked"` // lo apagó la administración de la instalación
	BlockedReason string     `json:"blocked_reason,omitempty"`
	Withdrawn     bool       `json:"withdrawn"` // el proyecto está retirado y no se sirve
	// Lo que sigue solo se rellena con el sitio encendido y servible.
	Published     uint64 `json:"published"` // el @N que sirve ahora; 0, nada
	Tip           uint64 `json:"tip"`
	LoginRequired bool   `json:"login_required"`        // solo se abre con la sesión de un navegador
	Problem       string `json:"problem,omitempty"`     // empty | verification_off | not_green | folder_missing | no_index | behind | no_status
	Detail        string `json:"detail,omitempty"`      // el problema en una frase, con cómo arreglarlo
	PreviewURL    string `json:"preview_url,omitempty"` // la vista previa del @N pedido con `?at=`
}

type siteIn struct {
	Folder  *string `json:"folder,omitempty"`
	Publish *string `json:"publish,omitempty"` // tronco | verde
}

// siteProject resuelve el proyecto y pide quien mantiene, con el permiso de publicar en el token (authz.ProjectSite). Para
// leer vale también el de ajustes.
func (a *API) siteProject(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, found := a.projectFor(w, r, c)
	if !found {
		return org, p, false
	}
	read := r.Method == http.MethodGet && a.can(r.Context(), c, authz.ProjectSettings, p)
	if !read && !a.can(r.Context(), c, authz.ProjectSite, p) {
		a.deny(w, r, c, authz.ProjectSite, "project", p.ID.String())
		return org, p, false
	}
	return org, p, true
}

// siteRow lee la fila; sin ella, la de un sitio que nunca se encendió.
func (a *API) siteRow(w http.ResponseWriter, r *http.Request, p store.Project) (store.ProjectSite, bool) {
	row, err := a.d.Q.GetProjectSite(r.Context(), p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ProjectSite{ProjectID: p.ID, Mode: sites.ModeGreen}, true
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el sitio.")
		return row, false
	}
	return row, true
}

func (a *API) siteOut(w http.ResponseWriter, r *http.Request, org store.Organization, p store.Project, row store.ProjectSite) {
	withdrawn, err := a.sites.Withdrawn(r.Context(), p)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar el estado del proyecto.")
		return
	}
	out := siteJSON{Enabled: row.Enabled, URL: a.sites.URL(sites.Label(org.Slug, p.Slug, p.ID)), Folder: row.Folder, Publish: row.Mode,
		Blocked: row.BlockedAt.Valid, BlockedReason: row.BlockedReason, Withdrawn: withdrawn}
	if row.Enabled && row.EnabledAt.Valid {
		out.EnabledAt = &row.EnabledAt.Time
	}
	if row.Enabled && !row.BlockedAt.Valid && !withdrawn && a.sites.Serving != nil {
		// Que jig no responda no esconde la dirección ni lo guardado.
		v, err := a.sites.Serving(r.Context(), p, row.Folder, row.Mode)
		out.LoginRequired = v.LoginRequired
		if err != nil {
			slog.WarnContext(r.Context(), "sitios: no se pudo ver qué se sirve", "proyecto", p.Slug, "error", err)
			out.Problem, out.Detail = "no_status", "No se pudo leer el proyecto en jig: ahora no se sabe qué @N se sirve. Vuelve a probar en unos segundos."
		} else {
			out.Published, out.Tip = v.Published, v.Tip
			out.Problem, out.Detail = siteProblem(row.Folder, row.Mode, v)
		}
	}
	if raw := r.URL.Query().Get("at"); raw != "" && r.Method == http.MethodGet {
		n, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 64)
		if err != nil || n == 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "`at` es el número de un cambio, por ejemplo 12.")
			return
		}
		if !row.Enabled || row.BlockedAt.Valid || withdrawn {
			fail(w, http.StatusConflict, "conflict", "La vista previa existe con el sitio encendido y sirviéndose: enciéndelo antes.")
			return
		}
		// Tip 0 es que no se pudo leer: la vista previa de un @N que no existe contesta 404 ella sola.
		if out.Tip > 0 && n > out.Tip {
			fail(w, http.StatusUnprocessableEntity, "invalid", fmt.Sprintf("El tronco va en @%d.", out.Tip))
			return
		}
		host, fits := sites.PreviewLabel(sites.Label(org.Slug, p.Slug, p.ID), n)
		if !fits {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Ese número es demasiado grande.")
			return
		}
		out.PreviewURL = a.sites.URL(host)
	}
	ok(w, out)
}

func (a *API) siteGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, allowed := a.siteProject(w, r, c)
	if !allowed {
		return
	}
	if row, read := a.siteRow(w, r, p); read {
		a.siteOut(w, r, org, p, row)
	}
}

// sitePut enciende el sitio, o cambia la carpeta y el modo del que ya lo está. Vale una persona o un agente que mantenga, con
// project.visibility en el token (un agente, nunca más que quien responde por él). El sitio lo ve quien ve el proyecto, así que encenderlo no
// enseña al público nada que no pudiera leer ya: si un día un sitio tuviera su propia visibilidad, abrir el de un proyecto
// que no es público sería solo de una persona en la web.
func (a *API) sitePut(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, allowed := a.siteProject(w, r, c)
	if !allowed {
		return
	}
	var in siteIn
	// Estricto: un `{"enabled":false}` no puede acabar encendiendo.
	if !readStrict(w, r, &in) {
		return
	}
	row, read := a.siteRow(w, r, p)
	if !read {
		return
	}
	if row.BlockedAt.Valid {
		fail(w, http.StatusForbidden, "site_blocked", "La administración de la instalación apagó este sitio.")
		return
	}
	mode, folder := row.Mode, row.Folder
	if in.Publish != nil {
		mode = *in.Publish
	}
	if mode != sites.ModeTrunk && mode != sites.ModeGreen {
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "publish", []string{sites.ModeTrunk, sites.ModeGreen})
		return
	}
	if in.Folder != nil {
		clean, err := sites.CleanFolder(*in.Folder)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		folder = clean
	}
	// Al encender se mira también la carpeta guardada de antes: pudo desaparecer del tronco.
	if folder != "" && (folder != row.Folder || !row.Enabled) {
		at, missing, err := a.sites.FolderCheck(r.Context(), p, folder)
		if err != nil {
			a.failJD(w, err)
			return
		}
		if missing {
			fail(w, http.StatusUnprocessableEntity, "invalid", fmt.Sprintf("No hay ninguna carpeta así en la punta del tronco (@%d).", at))
			return
		}
	}
	// Un agente no deja de exigir verde (una fila guardada tiene nombre, también la de un sitio apagado): ese es el rodeo.
	if !c.actor.IsHuman() && row.Label != "" && row.Mode == sites.ModeGreen && mode == sites.ModeTrunk {
		fail(w, http.StatusForbidden, "people_only", "Publicar la punta sin exigir verde afloja lo que puso el sitio: lo hace una persona. Tú puedes pasarlo a `verde`.")
		return
	}
	label := sites.Label(org.Slug, p.Slug, p.ID)
	action := "site.update"
	var saved store.ProjectSite
	var err error
	if row.Enabled {
		// Cambiar nunca enciende: un apagado hecho a la vez no se deshace.
		saved, err = a.d.Q.UpdateProjectSite(r.Context(), store.UpdateProjectSiteParams{ProjectID: p.ID, Label: label, Folder: folder, Mode: mode})
	} else {
		action = "site.enable"
		saved, err = a.d.Q.SaveProjectSite(r.Context(), store.SaveProjectSiteParams{ProjectID: p.ID, Label: label, Folder: folder, Mode: mode,
			EnabledBy: &c.actor.ID})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if row.Enabled {
			fail(w, http.StatusConflict, "conflict", "El sitio se apagó mientras se cambiaba y no se volvió a encender. Si lo quieres encendido, mándalo otra vez.")
		} else {
			fail(w, http.StatusForbidden, "site_blocked", "La administración de la instalación apagó este sitio.")
		}
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar el sitio.")
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "project",
		ResourceID: p.ID.String(), IP: c.ip, Detail: map[string]any{"carpeta": folder, "publicar": mode, "origen": "api"}}.By(c.actor))
	if !row.Enabled {
		hechos.Anotar(r.Context(), a.d.Q, p, hechos.SiteEnabled, c.actor, nil)
		hechos.AvisarSitio(r.Context(), a.d.Q, p, c.actor, true)
	}
	a.siteOut(w, r, org, p, saved)
}

func (a *API) siteDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, allowed := a.siteProject(w, r, c)
	if !allowed {
		return
	}
	n, err := a.d.Q.DisableProjectSite(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo apagar el sitio.")
		return
	}
	if n > 0 {
		a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: "site.disable", ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.ip, Detail: map[string]any{"origen": "api"}}.By(c.actor))
		hechos.Anotar(r.Context(), a.d.Q, p, hechos.SiteDisabled, c.actor, nil)
		hechos.AvisarSitio(r.Context(), a.d.Q, p, c.actor, false)
	}
	w.WriteHeader(http.StatusNoContent)
}
