package api

// Los plazos del cierre de discusiones sin actividad de un proyecto (community/inactivas.go). Los lee quien mantiene; los
// cambia una persona.

import (
	"context"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
)

const inactivityPath = "/api/v1/projects/{org}/{project}/discussion-inactivity"

type inactivityIn struct {
	Days      int `json:"days"`                 // días sin actividad antes del aviso (7 a 365); 0 lo apaga
	CloseDays int `json:"close_days,omitempty"` // días más, tras el aviso, antes de cerrar (1 a 365); sin decirlo, 14
}

type inactivityJSON struct {
	Enabled   bool `json:"enabled"`
	Days      int  `json:"days"`
	CloseDays int  `json:"close_days"`
}

func (a *API) registerDiscussionInactivity() {
	a.handle("GET "+inactivityPath, a.need(a.inactivityGet))
	a.handle("PUT "+inactivityPath, a.need(a.inactivityPut))
}

func init() {
	docs["GET "+projectGroup+"/discussion-inactivity"] = opDoc{Tag: tDiscs, Summary: "Plazos del cierre de discusiones sin actividad", Perm: authz.ProjectSettings, Resp: inactivityJSON{},
		Desc: "`enabled` false: apagado, como viene. `days` sin actividad antes del aviso y `close_days` más antes de cerrar."}
	docs["PUT "+projectGroup+"/discussion-inactivity"] = opDoc{Tag: tDiscs, Summary: "Cambiar el cierre de discusiones sin actividad", Perm: authz.ProjectSettings, Body: inactivityIn{}, Resp: inactivityJSON{},
		Desc: "A los `days` (7 a 365; 0 lo apaga) sin actividad se avisa en la discusión y a quien la abrió, sin correo; pasados `close_days` más (1 a 365, 14 sin decirlo) sin que nadie escriba, se cierra como desactualizada (`outdated`) y quien la abrió puede reabrirla. No toca las fijadas, las bloqueadas, los anuncios ni las ocultas. Solo lo cambia una persona que mantiene el proyecto."}
}

func inactivityOf(st community.Inactivity) inactivityJSON {
	return inactivityJSON{Enabled: st.Days > 0, Days: st.Days, CloseDays: st.CloseDays}
}

func (a *API) inactivityGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.categoryGate(w, r, c)
	if !good {
		return
	}
	st, err := a.com.Com.Inactivity(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los plazos.")
		return
	}
	ok(w, inactivityOf(st))
}

func (a *API) inactivityPut(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.categoryGate(w, r, c)
	if !good {
		return
	}
	if !a.discussionModerator(r.Context(), c, p) {
		fail(w, http.StatusForbidden, "forbidden", "El cierre por falta de actividad lo cambia una persona que mantiene el proyecto.")
		return
	}
	var in inactivityIn
	if !readJSON(w, r, &in) {
		return
	}
	st, err := a.com.Com.SaveInactivity(r.Context(), p.ID, community.Inactivity{Days: in.Days, CloseDays: in.CloseDays})
	if community.IsUser(err) {
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron guardar los plazos.")
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: "project.discussion.inactivity", ResourceKind: "project", ResourceID: p.ID.String(),
		IP: c.ip, Detail: map[string]any{"dias": st.Days, "cierre": st.CloseDays}}.By(c.actor))
	ok(w, inactivityOf(st))
}
