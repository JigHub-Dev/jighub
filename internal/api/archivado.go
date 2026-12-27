package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un proyecto archivado es de solo lectura, igual que en la web (web/proyectos_nuevos.go). La regla vive aquí, una sola vez: `need`,
// la puerta de toda ruta que escribe, la aplica a las rutas de un proyecto, y la especificación OpenAPI la anuncia con la misma
// función. Las rutas nuevas quedan cubiertas sin hacer nada.

const (
	codeArchived = "project_archived"
	msgArchived  = "El proyecto está archivado: es de solo lectura. Quien es dueño puede reabrirlo en la web, en Ajustes → Espacio y borrado → Archivar, traspasar o borrar."
)

// personalWrites son las escrituras de un proyecto que son de quien llama y no lo cambian: valen también archivado. Se comparan con
// el patrón de la ruta, no con la dirección pedida (una etiqueta llamada «watch» no abre ninguna puerta).
var personalWrites = []string{"/{project}/star", "/{project}/watch", "/issues/{number}/subscription", "/proposals/{number}/subscription", "/{project}/issue-exports", "/{project}/exports", "/discussions/visit-all"}

// blockedWhenArchived dice si la ruta (método y patrón) se rechaza en un proyecto archivado.
func blockedWhenArchived(method, pattern string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if !strings.Contains(pattern, "/{org}/{project}") {
		return false
	}
	// Apagar el sitio web de un proyecto archivado vale: deja de publicar, no lo cambia.
	if method == http.MethodDelete && strings.HasSuffix(pattern, "/{project}/site") {
		return false
	}
	// Retirar el ofrecimiento de ayuda propio tampoco lo cambia.
	if method == http.MethodDelete && strings.HasSuffix(pattern, "/{project}/help-offers") {
		return false
	}
	// Quitarse de los reconocimientos tampoco lo cambia (quitar lo de otra cuenta sí, y la ruta no deja).
	if method == http.MethodDelete && strings.HasSuffix(pattern, "/{project}/help-credits/{user}") {
		return false
	}
	// Salir del proyecto es de quien llama: quita su propio acceso.
	if method == http.MethodDelete && strings.HasSuffix(pattern, "/{project}/membership") {
		return false
	}
	// Cancelar un borrado programado: el proyecto está archivado por él.
	if method == http.MethodDelete && strings.HasSuffix(pattern, "/{project}/deletion") {
		return false
	}
	if strings.HasSuffix(pattern, "/{project}/archive") { // reabrir es la salida; archivar otra vez lo contesta la ruta
		return false
	}
	for _, s := range personalWrites {
		if strings.HasSuffix(pattern, s) {
			return false
		}
	}
	return true
}

// writable responde 403 `project_archived` a lo que escribe en un proyecto archivado. A quien no puede leerlo no le dice nada: la
// ruta contesta su 404 de siempre.
func (a *API) writable(w http.ResponseWriter, r *http.Request, c caller) bool {
	if !blockedWhenArchived(r.Method, r.Pattern) {
		return true
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	var p store.Project
	if err == nil {
		p, err = a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return true
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el proyecto.")
		return false
	case !p.ArchivedAt.Valid || !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)):
		return true
	}
	fail(w, http.StatusForbidden, codeArchived, msgArchived)
	return false
}
