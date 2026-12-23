package api

// Los ajustes del enjambre de un proyecto de una vez (`GET …/swarm/settings`): la cola, las preguntas y los umbrales de las
// alertas de atasco, para que un agente los vea. Solo se leen: los cambia, o los copia de otro proyecto, una persona en la web
// (docs/diseno/copiar-ajustes.md). `jh enjambre ajustes` lee de aquí.

import (
	"net/http"

	"jighub/internal/atasco"
	"jighub/internal/authz"
)

type swarmSettingsJSON struct {
	Queue     queueLimitsJSON     `json:"queue"`
	Questions questionLimitsJSON  `json:"questions"`
	Alerts    stallThresholdsJSON `json:"alerts"`
}

func (a *API) registerSwarmSettings(b string) {
	a.handle("GET "+b+"/swarm/settings", a.need(a.swarmSettings))
}

func init() {
	docs["GET "+projectGroup+"/swarm/settings"] = opDoc{Tag: tVivo, Summary: "Ajustes del enjambre", Perm: authz.ProjectRead, Resp: swarmSettingsJSON{},
		Desc: "De una vez, lo de `…/queue/limits`, `…/questions/limits` y los umbrales de `…/swarm/alerts`. Solo miembros. Los cambia, " +
			"o los copia de otro proyecto, una persona en la web."}
}

func (a *API) swarmSettings(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.queueFor(w, r, c) // son de los miembros
	if !good {
		return
	}
	ctx := r.Context()
	queue, err := a.iss.Issues.QueueLimits(ctx, cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	questions, err := a.iss.Issues.QuestionLimits(ctx, cp)
	if err != nil {
		a.failQuestion(w, err)
		return
	}
	set, custom, err := atasco.SettingsOf(ctx, a.d.Q, p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los umbrales.")
		return
	}
	ok(w, swarmSettingsJSON{Queue: queueLimitsOf(queue), Questions: questionLimitsOf(questions), Alerts: stallThresholdsOf(set, custom)})
}
