package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// Plantillas de proyecto (docs/diseno/plantillas-de-proyecto.md). El trabajo está en internal/onboarding.

type templateJSON struct {
	Template    string `json:"template"` // organización/proyecto: lo que se manda al crear
	Name        string `json:"name"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
}

type fromTemplateIn struct {
	Template    string `json:"template"`
	Slug        string `json:"slug"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty"`
}

type fromTemplateJSON struct {
	Project      projectJSON `json:"project"`
	SkippedFiles []string    `json:"skipped_files"`
	NotCopied    []string    `json:"not_copied"`
}

// SetTemplates conecta el servicio de plantillas de proyecto.
func (a *API) SetTemplates(s *onboarding.Service) { a.onb = s }

func (a *API) registerProjectTemplates() {
	a.handle("GET /api/v1/orgs/{org}/templates", a.need(a.projectTemplates))
	a.handle("POST /api/v1/orgs/{org}/projects/from-template", a.need(a.projectFromTemplate))
	a.handle(emptyProjectRoute, a.need(a.projectEmpty))
	a.handle("PUT "+projectGroup+"/template", a.need(a.projectTemplateMark))
	a.handle("DELETE "+projectGroup+"/template", a.need(a.projectTemplateMark))
}

func init() {
	for k, v := range map[string]opDoc{
		"GET /api/v1/orgs/{org}/templates": {Tag: tProys, Summary: "Plantillas de proyecto que puedes usar", Perm: authz.OrgProjectCreate, List: true, Resp: templateJSON{}, Query: paged(),
			Desc: "Las de la organización y las públicas de cualquiera, solo las que puedes usar: una que no es pública pide poder escribir en ella."},
		"POST /api/v1/orgs/{org}/projects/from-template": {Tag: tProys, Summary: "Crear un proyecto desde una plantilla", Perm: authz.OrgProjectCreate, Body: fromTemplateIn{}, Resp: fromTemplateJSON{}, Status: 201,
			Desc: "Copia los archivos de la punta, las etiquetas, los ajustes (con las secciones apagadas) y la imagen; sin historia, issues, miembros, secretos ni webhooks. Pide además leer la plantilla y, si no es pública, escribir en ella. " +
				"Si la plantilla es de la misma organización, copia también los valores de propiedades (quien crea tiene que administrar el proyecto nuevo) y, a quien además la administra, las referencias automáticas; a un agente no se le copian, ni tampoco la imagen. `not_copied` dice en frases lo que no se pudo poner en el proyecto ya creado. " +
				"El proyecto nace como mucho igual de visible que ella, y una plantilla que no es pública solo sirve en su organización. Si no se manda `visibility`, vale la que la organización tiene por omisión (private si no tiene), nunca por encima de la plantilla. " +
				"`skipped_files` son los archivos que no se copiaron porque suelen llevar secretos."},
		"PUT " + projectGroup + "/template": {Tag: tProys, Summary: "Marcar el proyecto como plantilla", Perm: authz.ProjectSettings, NoContent: true,
			Desc: "No da acceso a nadie: una pública la usa cualquiera; una que no lo es, quien puede escribir en ella."},
		"DELETE " + projectGroup + "/template": {Tag: tProys, Summary: "Dejar de usar el proyecto como plantilla", Perm: authz.ProjectSettings, NoContent: true,
			Desc: "Los proyectos ya creados a partir de él no cambian."},
	} {
		docs[k] = v
	}
}

func (a *API) templatesReady(w http.ResponseWriter) bool {
	if a.onb == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las plantillas de proyecto no están disponibles en esta instalación.")
		return false
	}
	return true
}

// templateDest es la organización donde se va a crear, si quien pide puede crear en ella. Si no, ya respondió.
func (a *API) templateDest(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if sinLeer(w, r, err) {
		return org, false
	}
	if err != nil || !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) && !a.d.Authz.Can(ctx, c.actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return org, false
	}
	if !a.d.Authz.Can(ctx, c.actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		a.deny(w, r, c, authz.OrgProjectCreate, "org", org.Slug)
		return org, false
	}
	return org, a.templatesReady(w)
}

func (a *API) projectTemplates(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.templateDest(w, r, c)
	if !good {
		return
	}
	list, err := a.onb.ListProjectTemplates(r.Context(), c.actor, []uuid.UUID{org.ID})
	if err != nil {
		a.failTemplate(w, err)
		return
	}
	out := []templateJSON{}
	for _, t := range list {
		out = append(out, templateJSON{Template: t.OrgSlug + "/" + t.Project.Slug, Name: t.Project.Name, Description: t.Project.Description, Visibility: t.Project.Visibility})
	}
	if pg, good := paginate(w, r, out, func(j templateJSON) string { return j.Template }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) projectFromTemplate(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.templateDest(w, r, c)
	if !good {
		return
	}
	var in fromTemplateIn
	if !readStrict(w, r, &in) {
		return
	}
	from, slug, cut := strings.Cut(in.Template, "/")
	if !cut {
		failDetails(w, http.StatusBadRequest, "invalid_request", "`template` es organización/proyecto.",
			campoerr.Dato{Field: "template", Expected: "organización/proyecto"})
		return
	}
	res, err := a.onb.CreateFromTemplate(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, onboarding.NewFromTemplate{Org: org, TemplateOrg: from, TemplateSlug: slug,
		Name: in.Slug, Title: in.Name, Description: in.Description, Visibility: in.Visibility})
	if err != nil {
		a.failTemplate(w, err)
		return
	}
	skipped := res.Skipped
	if skipped == nil {
		skipped = []string{}
	}
	notCopied := res.NotCopied
	if notCopied == nil {
		notCopied = []string{}
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(fromTemplateJSON{Project: a.projectView(r.Context(), c, org, res.Project, true), SkippedFiles: skipped, NotCopied: notCopied})
}

func (a *API) projectTemplateMark(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	if !a.templatesReady(w) {
		return
	}
	if err := a.onb.SetProjectTemplate(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, r.Method == http.MethodPut); err != nil {
		a.failTemplate(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) failTemplate(w http.ResponseWriter, err error) {
	var f *onboarding.Failure
	switch {
	case errors.As(err, &f) && f.Permanent:
		fail(w, http.StatusBadRequest, "invalid_request", f.Msg)
	case errors.As(err, &f):
		fail(w, http.StatusServiceUnavailable, "unavailable", f.Msg)
	case jigd.MaybeDone(err):
		fail(w, http.StatusBadGateway, "unknown_outcome", jigd.Plain(err))
	case errors.Is(err, authz.ErrDiskFull):
		fail(w, http.StatusServiceUnavailable, "disk_full", authz.DiskFullMessage)
	case errors.Is(err, jigd.ErrUnavailable):
		fail(w, http.StatusServiceUnavailable, "unavailable", "jigd no responde ahora; reintenta en unos segundos.")
	default:
		a.failAccounts(w, err)
	}
}
