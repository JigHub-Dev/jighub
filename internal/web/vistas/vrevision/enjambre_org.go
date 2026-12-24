package vrevision

import (
	"jighub/internal/panorama"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// OrgSwarmVM es la pantalla.
type OrgSwarmVM struct {
	vbase.Page
	Org store.Organization
	R   panorama.Report
}

// orgSwarmCount dice «1 cosa» o «N cosas»; nada si es cero.
func orgSwarmCount(n int, one, many string) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func orgSwarmJoin(parts ...string) string {
	var out []string
	for _, x := range parts {
		if x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, " · ")
}

func orgSwarmSummary(r panorama.Report) string {
	out := "No hay proyectos tuyos en esta organización."
	if n := len(r.Projects); n > 0 {
		need := r.Attention()
		switch {
		case need == 0:
			out = "Nada pide atención en " + orgSwarmCount(n, "proyecto", "proyectos") + "."
		case need == 1:
			out = "1 de " + strconv.Itoa(n) + " proyectos pide atención; va arriba."
		default:
			out = strconv.Itoa(need) + " de " + strconv.Itoa(n) + " proyectos piden atención; van arriba."
		}
	}
	if r.Others > 0 {
		out += " De " + orgSwarmCount(r.Others, "proyecto que ves y no es tuyo", "proyectos que ves y no son tuyos") + " no sale nada: el enjambre es de sus miembros."
	}
	return out
}

// orgSwarmTrunk es la marca del tronco: color y texto.
func orgSwarmTrunkKind(p panorama.Project) string {
	switch p.Trunk {
	case panorama.Red:
		return "peligro"
	case panorama.Green:
		return "ok"
	}
	return "neutro"
}

func orgSwarmTrunkText(p panorama.Project) string {
	switch p.Trunk {
	case panorama.Red:
		return "Tronco en rojo"
	case panorama.Green:
		return "Verde"
	case panorama.Unverified:
		return "Sin verificar"
	}
	return "Sin datos recientes"
}

// orgSwarmOwner dice quién tiene el incidente abierto.
func orgSwarmOwner(p panorama.Project) string {
	switch {
	case p.Owner == "":
		return "Incidente sin nadie que lo lleve"
	case p.OwnerQuiet:
		return "Incidente de " + p.Owner + ", sin señales: se puede relevar"
	}
	return "Incidente en manos de " + p.Owner
}

// orgSwarmWaiting es lo que espera a una persona; vacío si nada.
func orgSwarmWaiting(p panorama.Project) string {
	questions := orgSwarmCount(p.Questions, "pregunta", "preguntas")
	if p.Blocked > 0 {
		questions += " (" + orgSwarmCount(p.Blocked, "con el agente parado", "con agentes parados") + ")"
	}
	out := orgSwarmJoin(questions,
		orgSwarmCount(p.Approvals, "aprobación", "aprobaciones"),
		orgSwarmCount(p.Held, "cambio en rojo retenido", "cambios en rojo retenidos"),
		orgSwarmCount(p.Deployments, "despliegue por aprobar", "despliegues por aprobar"),
		orgSwarmCount(p.Budgets, "presupuesto agotado", "presupuestos agotados"),
		orgSwarmCount(p.Scripts, "tarea por aprobar", "tareas por aprobar"),
		orgSwarmCount(p.Posts, "aportación retenida", "aportaciones retenidas"),
		orgSwarmCount(p.Exhausted, "tarea de la cola sin intentos", "tareas de la cola sin intentos"),
		orgSwarmCount(p.Changed, "tarea de la cola por volver a poner", "tareas de la cola por volver a poner"))
	if out == "" {
		return ""
	}
	return "Espera a una persona: " + out
}

// orgSwarmWorking es lo que está en marcha: agentes, atascos, cola y gasto declarado.
func orgSwarmWorking(p panorama.Project) string {
	var said, halted, queue, paused, spend string
	if p.SaysStuck > 0 {
		said = "dicen estar atascados: " + strings.Join(p.StuckAgents, ", ")
		if p.SaysStuck > len(p.StuckAgents) {
			said += " y " + strconv.Itoa(p.SaysStuck-len(p.StuckAgents)) + " más"
		}
	}
	if p.Halted {
		halted = "enjambre parado"
	}
	if p.Taken+p.Free > 0 {
		queue = "cola: " + vbase.Plural(p.Taken, "tomada", "tomadas") + ", " + strconv.Itoa(p.Free) + " esperando"
	}
	if p.Paused {
		paused = "reparto pausado"
	}
	if p.TokensWeek > 0 {
		spend = "gasto declarado: " + presupuesto.Count(p.TokensToday) + " tokens hoy, " + presupuesto.Count(p.TokensWeek) + " en 7 días"
	}
	out := orgSwarmJoin(halted,
		orgSwarmCount(p.Agents, "agente trabajando", "agentes trabajando"),
		orgSwarmCount(p.Idle, "parado o sin latido", "parados o sin latido"),
		said, queue, paused, spend)
	if out == "" {
		return "Sin actividad"
	}
	return out
}
