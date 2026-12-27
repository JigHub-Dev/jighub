package api

import (
	"encoding/json"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
)

// Crear un proyecto vacío, listo para `jig push`, o con sus primeros archivos (README, licencia y código de un lenguaje).
// El trabajo, con sus nombres, cupos, auditoría y dueños, es onboarding.Create: el mismo de la web.

type emptyProjectIn struct {
	Slug        string `json:"slug"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty"`
	// Con alguno de estos el proyecto nace con archivos en @1 y ya no admite la historia de otro repositorio.
	Language string `json:"language,omitempty"` // go, rust, node o python: código mínimo, README, .gitignore y jig.toml
	Readme   bool   `json:"readme,omitempty"`
	License  string `json:"license,omitempty"` // mit, apache-2.0, bsd-3-clause o isc
	Holder   string `json:"license_holder,omitempty"`
}

// filledNote es la nota de un proyecto que nació con archivos.
const filledNote = "Nació con sus primeros archivos en @1, así que no admite que le subas la historia de otro repositorio: eso pide un proyecto vacío."

// initial son los primeros archivos pedidos; con falso ya contestó que lo pedido no vale.
func (in emptyProjectIn) initial(w http.ResponseWriter) (onboarding.Initial, bool) {
	out := onboarding.Initial{Template: onboarding.TemplateEmpty, Readme: in.Readme, License: in.License, Holder: in.Holder}
	if !onboarding.ValidLicense(in.License) {
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "license", onboarding.LicenseIDs())
		return out, false
	}
	if in.Language != "" {
		tpl, ok := onboarding.ParseTemplate(in.Language)
		if !ok || tpl.ID == onboarding.TemplateEmpty {
			failChoice(w, http.StatusUnprocessableEntity, "invalid", "language", onboarding.LanguageIDs())
			return out, false
		}
		out.Template, out.Readme, out.Gitignore, out.JigToml = tpl.ID, true, true, true
	}
	return out, true
}

type emptyProjectJSON struct {
	Project projectJSON `json:"project"`
	// UploadCommand es la orden que mira qué subiría `jig push`; no sale si ahora no se puede.
	UploadCommand string `json:"upload_command,omitempty"`
	UploadNote    string `json:"upload_note"`
}

const emptyProjectRoute = "POST /api/v1/orgs/{org}/projects/empty"

func init() {
	docs[emptyProjectRoute] = opDoc{Tag: tProys, Summary: "Crear un proyecto, vacío o con sus primeros archivos", Perm: authz.ProjectCreate, Body: emptyProjectIn{}, Resp: emptyProjectJSON{}, Status: 201,
		Desc: "Crea en jig un proyecto sin archivos, listo para subirle tu proyecto de jig con `upload_command` (`jig push`; `upload_note` dice cómo seguir, también si vienes de Git). `slug` es el nombre del proyecto; `name`, el que se muestra. " +
			"Con `language` (`go`, `rust`, `node`, `python`) nace con código mínimo que compila y se prueba, README, .gitignore y jig.toml; `readme` y `license` (`mit`, `apache-2.0`, `bsd-3-clause`, `isc`, con `license_holder`) añaden solo eso. Con archivos no hay `upload_command`. " +
			"Pide `project.create` en un token sin límite de proyectos y ser mantenedor de la organización; un agente crea donde puede quien responde por él, sin ser de ella, " +
			"cuenta en su cupo, y el proyecto queda a nombre de esa persona (el agente, como contribuidor de ese proyecto y de nada más). " +
			"Nace privado si no se manda `visibility` (private, internal o public); `public` pide además `project.visibility`, marcado al crear el token o al aprobar `jh` (un agente de organización, además, que quien emitió el token sea su dueño). " +
			"Para subirle la historia con el mismo token hacen falta además `project.read` y `project.land`."}
}

func (a *API) projectEmpty(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	// Sin el permiso en el token (la sesión de «jh» no lo lleva de fábrica) se dice qué falta antes de mirar la organización:
	// la respuesta es la misma exista o no, así que no cuenta nada de ella.
	if !c.actor.Token.Carries(authz.ProjectCreate) {
		a.deny(w, r, c, authz.ProjectCreate, "org", r.PathValue("org"))
		return
	}
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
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
	initial, good := in.initial(w)
	if !good {
		return
	}
	p, err := a.onb.Create(ctx, accounts.Caller{Actor: c.actor, IP: c.ip}, onboarding.NewProject{Org: org, Name: in.Slug, Title: in.Name,
		Description: in.Description, Visibility: in.Visibility, Initial: initial})
	if err != nil {
		a.failTemplate(w, err)
		return
	}
	command, note := "", filledNote
	if len(initial.Files(onboarding.Names{Slug: p.Slug}, "")) == 0 { // jig solo admite una historia en un proyecto sin archivos
		command, note = a.onb.Upload(ctx, c.actor, p)
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(emptyProjectJSON{Project: a.projectView(ctx, c, org, p, true), UploadCommand: command, UploadNote: said(w, note)})
}
