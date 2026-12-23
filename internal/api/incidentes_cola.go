package api

// El incidente del tronco a la cola de agentes (internal/issues/incidente.go). En la cola manda una persona que pueda
// ordenarla: un agente no manda un incidente ni enciende que vayan solos.

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

type incidentQueuedJSON struct {
	// Issue es el número del issue del incidente; Created, si se abrió ahora (false: ya se había mandado).
	Issue   int    `json:"issue"`
	Created bool   `json:"created"`
	URL     string `json:"url"`
}

type incidentAutoJSON struct {
	// On: cada incidente va solo a la cola al abrirse, a nombre de quien lo encendió.
	On bool `json:"on"`
}

// incidentCommander deja pasar a una persona que puede ordenar la cola y no está bloqueada.
func (a *API) incidentCommander(w http.ResponseWriter, r *http.Request, c caller, p store.Project) bool {
	if !a.needLand(w, r, c, p, "project", p.ID.String()) {
		return false
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "En la cola manda una persona: un agente no manda un incidente a la cola ni enciende que vayan solos.")
		return false
	}
	return a.gateBlocked(w, r, c, p)
}

func (a *API) incidentEnqueue(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good || !a.incidentCommander(w, r, c, p) {
		return
	}
	id, good := incidentParam(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	onTrunk := readTrunk(r).Context()
	trunk := jigd.TrunkOf(onTrunk)
	broken := func() {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo mandar el incidente a la cola.")
	}
	sent := func(n int, created bool) {
		ok(w, incidentQueuedJSON{Issue: n, Created: created, URL: a.base(org, p) + "/issues/" + strconv.Itoa(n)})
	}
	n, err := a.iss.Issues.IncidentIssue(onTrunk, cp, id)
	switch {
	case err != nil:
		broken()
		return
	case n != 0:
		sent(n, false)
		return
	}
	// Solo de los troncos que se conservan se sigue el verificador: en otro, el issue no se cerraría nunca.
	if trunk != "" {
		kept, err := a.keptTrunk(ctx, p, trunk)
		if err != nil {
			a.failJD(w, err)
			return
		}
		if !kept {
			fail(w, http.StatusUnprocessableEntity, "invalid", "A la cola solo va el incidente de principal o de un tronco de versión abierto.")
			return
		}
	}
	v, err := a.t.JD.VerifyFull(onTrunk, p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	if v.Incident == nil || v.Incident.ID != id {
		fail(w, http.StatusConflict, "conflict", "Ese incidente no está abierto: a la cola solo se manda el que tiene el tronco en rojo.")
		return
	}
	n, created, err := a.iss.Issues.QueueIncident(ctx, cp, c.convActor(), issues.IncidentTaskOf(cp, *v.Incident).OnTrunk(trunk))
	if err != nil {
		a.failQueue(w, err)
		return
	}
	if created {
		a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: "incident.queue", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), IP: c.ip,
			Detail: incidentOnTrunk(map[string]any{"proyecto": p.Slug, "incidente": id, "issue": n, "origen": "api"}, trunk)}.By(c.actor))
	}
	sent(n, created)
}

// keptTrunk dice si es un tronco de versión: abierto, que se conserva y que no es de una propuesta.
func (a *API) keptTrunk(ctx context.Context, p store.Project, name string) (bool, error) {
	list, err := a.t.JD.Trunks(ctx, p.JigdProject)
	if err != nil {
		return false, err
	}
	for _, t := range list.Trunks {
		if t.Name == name {
			return t.Keep && !t.IsClosed() && !strings.HasPrefix(t.Name, "propuesta/"), nil
		}
	}
	return false, nil
}

func (a *API) incidentAutoQueue(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good || !a.incidentCommander(w, r, c, p) {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	var in incidentAutoJSON
	if !decodeBody(w, r, &in) {
		return
	}
	ctx := r.Context()
	if err := a.iss.Issues.SetIncidentAuto(ctx, cp, c.actor.ID, in.On); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar el ajuste.")
		return
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: "incident.queue_auto", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"proyecto": p.Slug, "encendido": in.On, "origen": "api"}}.By(c.actor))
	ok(w, in)
}

// keepClosingNote deja la nota de cierre en las notas para agentes, si quien la escribe puede escribirlas (miembro; que puede
// entrar cambios ya se comprobó). Firmada con el agente que diga, si vale; no poder guardarla no hace fallar la del incidente.
func (a *API) keepClosingNote(ctx context.Context, c caller, p store.Project, id int64, agent, body string) bool {
	if a.iss.Issues == nil || !a.member(ctx, c, p) {
		return false
	}
	who, err := a.swarmAuthor(ctx, c, agent)
	if err != nil {
		who = issues.SwarmWriter{User: c.actor.ID, Name: c.actor.Handle, Owner: c.payer}
	}
	kept, err := a.iss.Issues.KeepIncidentClosingNote(ctx, conv.Project{ID: p.ID}, who, id, body)
	if err != nil {
		slog.WarnContext(ctx, "incidente: la nota de cierre no pasó a las notas del proyecto", "proyecto", p.Slug, "error", err)
	}
	return kept
}
