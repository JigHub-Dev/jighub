package mcpsrv

// Con qué herramienta se sigue cada clase de cosa del vistazo y del parte. Va una vez al final, solo con las clases que salieron.

import (
	"slices"
	"strings"
)

var swarmNext = []struct {
	kinds []string
	how   string
}{
	{[]string{"question"}, "preguntas: list_questions del proyecto; la contesta una persona en la web"},
	{[]string{"approval", "approval_blocked"}, "cambios retenidos: held_change con el proyecto y el id; aprueba una persona (si el id es «tronco:A3», trunk=tronco e id=A3)"},
	{[]string{"held_change"}, "cambios en rojo retenidos: get_review con el @N; deshacerlo lo decide una persona"},
	{[]string{"deployment"}, "despliegues: get_deployment con el id; el visto bueno es de una persona, en la web"},
	{[]string{"task"}, "tareas: list_tasks; las aprueba una persona en la web"},
	{[]string{"limit", "stalled", "no_signal"}, "agentes: agent_activity dice qué hizo y pause_agent lo frena, si respondes por él"},
	{[]string{"agent_stuck"}, "quien dice estar atascado: su palabra, no una señal de vida; le contesta una persona con un recado"},
	{[]string{"budget"}, "presupuestos: get_token_budget; el freno lo levanta una persona"},
	{[]string{"red"}, "tronco en rojo: trunk_status"},
	{[]string{"conflict", "check_failed", "refused", "queue_stuck"}, "lo que no entra: land_queue"},
	{[]string{"cut"}, "tropiezos: list_cuts"},
	{[]string{"queue_needs_person"}, "cola de agentes: get_issue con el número"},
}

// nextSteps son las líneas «con qué seguir» de las clases presentes.
func nextSteps(kinds []string) string {
	var out []string
	for _, n := range swarmNext {
		if slices.ContainsFunc(n.kinds, func(k string) bool { return slices.Contains(kinds, k) }) {
			out = append(out, "- "+n.how)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "Para seguir:\n" + strings.Join(out, "\n")
}
