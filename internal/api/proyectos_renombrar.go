package api

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Cambiar la dirección de un proyecto. El trabajo, con su permiso, frenos, redirecciones y auditoría, es
// accounts.RenameProject: el mismo de la web, que además pide a la persona confirmar identidad y escribir el nombre de ahora.
// Aquí el nombre de ahora va en la ruta, y la identidad la sustituye haber marcado `project.rename` al crear el token o al aprobar `jh`.

type renameIn struct {
	Slug string `json:"slug"`
}

const renameRoute = "PUT /api/v1/projects/{org}/{project}/slug"

func init() {
	docs[renameRoute] = opDoc{Tag: tProys, Summary: "Cambiar la dirección de un proyecto", Perm: authz.ProjectRename, Body: renameIn{}, Resp: projectJSON{},
		Desc: "`slug` es el nombre nuevo en la dirección; en jig conserva el suyo. La dirección de antes redirige a quien puede verlo. Pide `project.rename`, que la persona " +
			"marca al crear el token (personal o de su agente) o al aprobar `jh`, además de `project.read`, y que pueda hoy (dueña de la " +
			"organización); un agente además tiene que contribuir en el proyecto."}
}

func (a *API) projectRename(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	var in renameIn
	if !readStrict(w, r, &in) {
		return
	}
	out, err := a.d.Accounts.RenameProject(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, in.Slug, p.Slug)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, a.projectView(r.Context(), c, org, out, true))
}
