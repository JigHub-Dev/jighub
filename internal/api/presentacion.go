package api

// La presentación pública de un proyecto (web: Ajustes → Presentación): descripción, temas y dirección web. La cambia una
// persona que mantiene el proyecto; un agente la lee.

import (
	"net/http"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/store"
)

type presentationJSON struct {
	Project     string   `json:"project"`
	Description string   `json:"description"`
	Topics      []string `json:"topics"`
	Homepage    string   `json:"homepage"`
}

// presentationIn: lo que no se diga queda como está.
type presentationIn struct {
	Description *string   `json:"description,omitempty"`
	Topics      *[]string `json:"topics,omitempty"`
	Homepage    *string   `json:"homepage,omitempty"`
}

const presentationRoute = "/api/v1/projects/{org}/{project}/presentation"

func init() {
	docs["GET "+projectGroup+"/presentation"] = opDoc{Tag: tProys, Summary: "Presentación de un proyecto", Public: true, Perm: authz.ProjectRead, Resp: presentationJSON{},
		Desc: "Descripción, temas y dirección web."}
	docs["PATCH "+projectGroup+"/presentation"] = opDoc{Tag: tProys, Summary: "Cambiar la presentación de un proyecto", Perm: authz.ProjectSettings, Body: presentationIn{}, Resp: presentationJSON{},
		Desc: "Lo que no se diga queda como está. Los temas van en minúsculas sin acentos, de 2 a 30 caracteres, hasta 12."}
}

func (a *API) registerPresentation() {
	a.handle("GET "+presentationRoute, a.any(a.presentationGet))
	a.handle("PATCH "+presentationRoute, a.need(a.presentationPatch))
}

func presentationView(org store.Organization, p store.Project) presentationJSON {
	return presentationJSON{Project: org.Slug + "/" + p.Slug, Description: p.Description, Topics: append([]string{}, p.Topics...), Homepage: p.Homepage}
}

func (a *API) presentationGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ok(w, presentationView(org, p))
}

func (a *API) presentationPatch(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	var in presentationIn
	if !readStrict(w, r, &in) {
		return
	}
	set := store.SetProjectPresentationParams{ID: p.ID, Description: p.Description, Topics: append([]string{}, p.Topics...), Homepage: p.Homepage, DiscussionsOn: p.DiscussionsOn}
	if in.Description != nil {
		set.Description = strings.TrimSpace(*in.Description)
	}
	if in.Homepage != nil {
		set.Homepage = strings.TrimSpace(*in.Homepage)
	}
	if in.Topics != nil {
		topics, err := community.NormalizeTopics(strings.Join(*in.Topics, ","))
		if err != nil {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "Cada tema tiene de 2 a 30 letras minúsculas sin acentos, números o guiones; hasta 12.",
				campoerr.Dato{Field: "topics", Expected: "hasta 12 temas de minúsculas sin acentos, números o guiones", Min: 2, Max: 30})
			return
		}
		set.Topics = topics
	}
	// Lo que ya estaba guardado no se vuelve a juzgar: se puede cambiar un campo sin arreglar los demás.
	desc, home := "", ""
	if in.Description != nil {
		desc = set.Description
	}
	if in.Homepage != nil {
		home = set.Homepage
	}
	if fault := community.PresentationFault(desc, home); fault != "" {
		field := "homepage"
		if community.PresentationFault(desc, "") != "" {
			field = "description"
		}
		failDetails(w, http.StatusUnprocessableEntity, "invalid", fault, campoerr.Dato{Field: field})
		return
	}
	ctx := r.Context()
	if err := a.d.Q.SetProjectPresentation(ctx, set); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar la presentación.")
		return
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "project.presentation", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip}.By(c.actor))
	p.Description, p.Topics, p.Homepage = set.Description, set.Topics, set.Homepage
	ok(w, presentationView(org, p))
}
