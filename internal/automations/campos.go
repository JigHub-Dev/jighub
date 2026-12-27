package automations

// Los «no» que valen para más de un campo llevan colgado cuál es (campoerr); los de un solo sentido los dice la tabla de la API.

import (
	"errors"

	"jighub/internal/campoerr"
	"jighub/internal/issues"
)

var (
	badLabel      = campoerr.Dato{Field: "label", Expected: "el nombre de una etiqueta del proyecto"}                    // idioma: no
	badAddLabel   = campoerr.Dato{Field: "add_label", Expected: "el nombre de una etiqueta del proyecto"}                // idioma: no
	badAssignee   = campoerr.Dato{Field: "assignee", Expected: "un handle sin @ de GET …/assignees"}                     // idioma: no
	badLabels     = campoerr.Dato{Field: "labels", Expected: "etiquetas del proyecto", Max: maxRecurLabels}              // idioma: no
	badAssignees  = campoerr.Dato{Field: "assignees", Expected: "handles sin @ de GET …/assignees", Max: maxRecurAssign} // idioma: no
	badPlanLabels = campoerr.Dato{Field: "plan[].labels", Expected: "etiquetas del proyecto"}                            // idioma: no
	badPlan       = campoerr.Dato{Field: "plan", Expected: "las tareas de un plan, como en POST …/issues/plan"}          // idioma: no
)

// scheduleField dice qué parte del horario no vale, cuando validSchedule dijo que no.
func scheduleField(in RecurringInput) campoerr.Dato {
	switch {
	case in.Hour < 0 || in.Hour > 23:
		return campoerr.Dato{Field: "hour", Expected: "de 0 a 23, en UTC"} // idioma: no
	case in.Every == EveryWeek && (in.EveryWeeks < 0 || in.EveryWeeks > 2):
		return campoerr.Dato{Field: "every_weeks", Min: 1, Max: 2}
	case in.Every == EveryWeek:
		return campoerr.Dato{Field: "weekdays", Expected: "uno o varios días, de 0 (domingo) a 6 (sábado)"} // idioma: no
	case in.Every == EveryMonth:
		return campoerr.Dato{Field: "day", Min: 1, Max: 31}
	}
	return campoerr.Dato{Field: "every", Allowed: []string{EveryDay, EveryWeek, EveryMonth}}
}

// assigneeField cuelga d del «no» a un responsable; el resto de fallos pasa tal cual.
func assigneeField(err error, d campoerr.Dato) error {
	if errors.Is(err, issues.ErrAssignee) || errors.Is(err, issues.ErrAgentName) {
		return campoerr.Con(err, d)
	}
	return err
}
