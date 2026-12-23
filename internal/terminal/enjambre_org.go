package terminal

// «jh organizacion enjambre»: cómo va cada proyecto de una organización (GET …/orgs/{org}/swarm).

import (
	"strconv"
	"strings"
)

type proyectoEnjambreJSON struct {
	Project     string   `json:"project"`
	Trunk       string   `json:"trunk"`
	Green       uint64   `json:"green"`
	Incident    int64    `json:"incident"`
	Owner       string   `json:"incident_owner"`
	OwnerQuiet  bool     `json:"incident_owner_quiet"`
	Agents      int      `json:"agents_working"`
	Idle        int      `json:"agents_stalled"`
	SaysStuck   int      `json:"agents_say_stuck"`
	StuckAgents []string `json:"stuck_agents"`
	Halted      bool     `json:"halted"`
	Queue       struct {
		Taken     int  `json:"taken"`
		Waiting   int  `json:"waiting"`
		Exhausted int  `json:"exhausted"`
		Changed   int  `json:"changed"`
		Paused    bool `json:"paused"`
	} `json:"queue"`
	Needs struct {
		Total         int `json:"total"`
		Questions     int `json:"questions"`
		Approvals     int `json:"approvals"`
		Held          int `json:"held_changes"`
		Deployments   int `json:"deployments"`
		Budgets       int `json:"budgets"`
		Tasks         int `json:"tasks_to_approve"`
		Contributions int `json:"held_contributions"`
	} `json:"needs_person"`
	Attention   bool  `json:"attention"`
	TokensToday int64 `json:"tokens_today"`
	TokensWeek  int64 `json:"tokens_7_days"`
}

// cifraDe dice «nombre N»; nada si es cero.
func cifraDe(nombre string, n int) string {
	if n == 0 {
		return ""
	}
	return nombre + " " + strconv.Itoa(n)
}

// lineas son las de un proyecto: el tronco siempre y, debajo, lo que haya.
func (x proyectoEnjambreJSON) lineas() []string {
	tronco := map[string]string{"red": "ROJO", "green": "verde", "unverified": "sin verificar", "unknown": "sin datos recientes"}[x.Trunk]
	if x.Trunk == "red" {
		switch {
		case x.Owner == "":
			tronco += ", nadie lo lleva"
		case x.OwnerQuiet:
			tronco += ", lo lleva " + linea(x.Owner) + " (sin señales)"
		default:
			tronco += ", lo lleva " + linea(x.Owner)
		}
		if x.Incident != 0 {
			tronco += " (incidente " + strconv.FormatInt(x.Incident, 10) + ")"
		}
	}
	out := []string{linea(x.Project) + ": " + tronco}
	add := func(titulo string, cosas ...string) {
		if s := partes(cosas...); s != "" {
			out = append(out, "    "+titulo+": "+s)
		}
	}
	n := x.Needs
	add("espera a una persona", cifraDe("preguntas", n.Questions), cifraDe("aprobaciones", n.Approvals), cifraDe("retenidos", n.Held),
		cifraDe("despliegues", n.Deployments), cifraDe("presupuestos", n.Budgets), cifraDe("tareas por aprobar", n.Tasks),
		cifraDe("aportaciones retenidas", n.Contributions), cifraDe("cola sin intentos", x.Queue.Exhausted),
		cifraDe("cola por volver a poner", x.Queue.Changed))
	dicen := ""
	if x.SaysStuck > 0 {
		dicen = "dicen estar atascados " + strconv.Itoa(x.SaysStuck) + " (" + linea(strings.Join(x.StuckAgents, ", ")) + ")"
	}
	parado := ""
	if x.Halted {
		parado = "enjambre PARADO"
	}
	add("agentes", parado, cifraDe("trabajando", x.Agents), cifraDe("parados o sin latido", x.Idle), dicen)
	pausa := ""
	if x.Queue.Paused {
		pausa = "reparto pausado"
	}
	add("cola", cifraDe("tomadas", x.Queue.Taken), cifraDe("esperando", x.Queue.Waiting), pausa)
	if x.TokensWeek > 0 {
		add("gasto declarado", strconv.FormatInt(x.TokensToday, 10)+" tokens hoy", strconv.FormatInt(x.TokensWeek, 10)+" en 7 días")
	}
	return out
}

func (p *peticion) organizacionEnjambre() error {
	ruta, err := p.rutaOrg("/swarm")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		Projects  []proyectoEnjambreJSON `json:"projects"`
		Attention int                    `json:"attention"`
		Others    int                    `json:"others"`
	}) {
		p.di("Proyectos tuyos: %d; piden atención: %d.", len(x.Projects), x.Attention)
		for _, pr := range x.Projects {
			for _, l := range pr.lineas() {
				p.di("%s", l)
			}
		}
		if x.Others > 0 {
			p.di("De %d proyectos que ves y no son tuyos no sale nada: el enjambre es de sus miembros.", x.Others)
		}
	})
}
