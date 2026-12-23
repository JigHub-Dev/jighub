package terminal

// Con qué se actúa sobre cada cosa de «jh enjambre» y «jh enjambre parte»: la orden entera, con su id. Lo que solo se hace
// en la web no lleva orden: queda la dirección que ya se enseña.

import (
	"regexp"
	"strings"

	"jighub/internal/terminalid"
)

// argSeguro es lo que puede ir en una orden propuesta: quien la copia en su shell no debe ejecutar nada más.
var argSeguro = regexp.MustCompile(`^[A-Za-z0-9_@#][A-Za-z0-9_@#:./-]*$`)

// siguientePaso es la orden para actuar sobre una cosa del vistazo, o vacío si no hay ninguna.
func siguientePaso(clase, proyecto, id, agente string) string {
	seguro := func(s string) string {
		if argSeguro.MatchString(s) {
			return s
		}
		return ""
	}
	proyecto, id = seguro(proyecto), seguro(id)
	agente, _, _ = strings.Cut(agente, "/") // un subagente se frena por su agente
	agente = seguro(agente)
	orden := func(partesDeOrden ...string) string {
		for _, x := range partesDeOrden {
			if x == "" {
				return ""
			}
		}
		return terminalid.Nombre + " " + strings.Join(partesDeOrden, " ")
	}
	switch clase {
	case "question":
		o := orden("pregunta ver", proyecto, id)
		if o != "" {
			o += "  (se contesta en la web)"
		}
		return o
	case "approval", "approval_blocked":
		cual := []string{proyecto, id}
		if tronco, num, hay := strings.Cut(id, ":"); hay {
			cual = []string{proyecto, num, "--tronco", tronco}
		}
		o := orden(append([]string{"aprobacion ver"}, cual...)...)
		if o != "" && clase == "approval" {
			o += "  (después, una persona: " + orden(append([]string{"aprobar"}, cual...)...) +
				" o " + orden(append([]string{"rechazar"}, cual...)...) + " --motivo T)"
		}
		return o
	case "held_change":
		return orden("cambio ver", proyecto, id, "--diff")
	case "deployment":
		o := orden("despliegue ver", proyecto, id)
		if o != "" {
			o += "  (el visto bueno se da en la web)"
		}
		return o
	case "task":
		return orden("tareas", proyecto)
	case "limit", "stalled", "no_signal":
		o := orden("agente actividad", agente)
		if o != "" && clase != "limit" {
			o += "  (para frenarlo: " + orden("agente pausar", agente) + ")"
		}
		return o
	case "agent_stuck": // lo dice él: una persona le contesta con un recado
		o := orden("recado mandar", proyecto, "--agente", agente, "--texto T")
		if o != "" {
			o += "  (una persona)"
		}
		return o
	case "budget":
		return orden("gasto presupuesto", proyecto)
	case "red":
		return orden("verificacion", proyecto)
	case "conflict", "check_failed", "refused", "queue_stuck":
		return orden("cola-de-land", proyecto)
	case "cut":
		return orden("tropiezos", proyecto)
	case "queue_needs_person":
		return orden("issue ver", proyecto, strings.TrimPrefix(id, "#"))
	}
	return ""
}
