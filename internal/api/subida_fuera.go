package api

// Lo que la subida del código dejó fuera: `jh subir` lo manda para que lo enseñe la pantalla de la migración. Con el mismo
// permiso que pedir la migración: una persona que pueda cambiar los ajustes del proyecto.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/rls"
)

const uploadExcludedPath = "/upload-excluded"

type uploadExcludedIn struct {
	ExcludedCount int                   `json:"excluded_count"`
	Excluded      []migrate.LeftOutFile `json:"excluded"`
}

func init() {
	docs["POST "+projectGroup+uploadExcludedPath] = opDoc{Tag: tProys, Summary: "Anotar lo que la subida del código dejó fuera", Perm: authz.ProjectSettings,
		Body: uploadExcludedIn{}, NoContent: true,
		Desc: "`jh subir` manda aquí `excluded_count` y `excluded` (ruta y motivo) de `jig git upload`, para que se vean en la pantalla de la migración del proyecto. " +
			"Se suma a lo ya anotado. Se guardan hasta 1000 archivos; las rutas y los motivos largos se recortan. " +
			"La cuenta tiene que poder cambiar los ajustes del proyecto (`project.settings`) y ser una persona: a un agente se le contesta 403 `needs_person`."}
}

func (a *API) uploadExcluded(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "needs_person", "Lo anota una persona, con su token: es parte de la migración.")
		return
	}
	var in uploadExcludedIn
	if !readBody(w, r, &in, bodyRules{max: 2 << 20}) {
		return
	}
	if err := migrate.SaveLeftOut(rls.WithOrg(r.Context(), p.OrgID), a.d.Q, p.ID, in.ExcludedCount, in.Excluded); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar la lista.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
