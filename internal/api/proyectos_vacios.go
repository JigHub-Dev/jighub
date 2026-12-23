package api

import (
	"encoding/json"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
)

// Crear un proyecto vacío, listo para `jig git upload`. El trabajo, con sus nombres, cupos, auditoría y dueños, es
// onboarding.Create: el mismo de la web.

type emptyProjectIn struct {
	Slug        string `json:"slug"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty"`
}

type emptyProjectJSON struct {
	Project projectJSON `json:"project"`
	// UploadCommand es la orden que sube el repositorio de la carpeta donde se ejecuta; no sale si ahora no se puede.
	UploadCommand string `json:"upload_command,omitempty"`
	UploadNote    string `json:"upload_note"`
}

const emptyProjectRoute = "POST /api/v1/orgs/{org}/projects/empty"

func init() {
	docs[emptyProjectRoute] = opDoc{Tag: tProys, Summary: "Crear un proyecto vacío", Perm: authz.ProjectCreate, Body: emptyProjectIn{}, Resp: emptyProjectJSON{}, Status: 201,
		Desc: "Crea en jig un proyecto sin archivos, listo para subirle un repositorio con `upload_command`. `slug` es el nombre del proyecto; `name`, el que se muestra. " +
			"Pide `project.create` en un token sin límite de proyectos y ser mantenedor de la organización; un agente crea donde puede quien responde por él, sin ser de ella, " +
			"cuenta en su cupo, y el proyecto queda a nombre de esa persona (el agente, como contribuidor de ese proyecto y de nada más). " +
			"Nace privado si no se manda `visibility` (private o internal); publicar pide confirmar identidad y se hace en la web. " +
			"Para subirle la historia con el mismo token hacen falta además `project.read` y `project.land`."}
}

func (a *API) projectEmpty(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	may := func(act authz.Action) bool { return a.d.Authz.Can(ctx, c.actor, act, authz.OrgRes(org.ID)) }
	// A quien no la ve ni puede crear en ella no se le dice si existe.
	if err != nil || !may(authz.OrgRead) && !may(authz.ProjectCreate) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	if !a.templatesReady(w) {
		return
	}
	var in emptyProjectIn
	if !readStrict(w, r, &in) {
		return
	}
	p, err := a.onb.Create(ctx, accounts.Caller{Actor: c.actor, IP: c.ip}, onboarding.NewProject{Org: org, Name: in.Slug, Title: in.Name,
		Description: in.Description, Visibility: in.Visibility, Initial: onboarding.Initial{Template: onboarding.TemplateEmpty}}) // jig solo admite una historia en un proyecto sin archivos
	if err != nil {
		a.failTemplate(w, err)
		return
	}
	command, note := a.onb.Upload(ctx, c.actor, p)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(emptyProjectJSON{Project: a.projectView(ctx, c, org, p, true), UploadCommand: command, UploadNote: note})
}
