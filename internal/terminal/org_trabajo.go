package terminal

// jh organizacion trabajo: qué hace cada agente y qué está parado y por qué, en todos los proyectos de una organización
// (GET /api/v1/orgs/{org}/swarm/work). Lo que escribió otro sale en una sola línea.

import (
	"strconv"
	"strings"
	"time"
)

func ordenesOrgTrabajo() []orden {
	return []orden{{ruta: "organizacion trabajo", args: "<organización>", n: 1, hacer: (*peticion).organizacionTrabajo,
		ayuda: "Quién hace qué en toda una organización: cada proyecto con algo en marcha, qué hace cada agente (lo atascado primero) y qué está parado y por qué\n(primero lo que no se mueve sin una persona). Solo los proyectos de los que eres miembro. La fila por proyecto, «organizacion enjambre»; uno solo, «enjambre <org/proyecto>»."}}
}

type orgTrabajoVista struct {
	Agents []struct {
		Agent string `json:"agent"`
		Stuck bool   `json:"stuck"`
		Says  []struct {
			Project string `json:"project"`
			Line    string `json:"line"`
		} `json:"says"`
		Doing []struct {
			Project  string     `json:"project"`
			Number   int        `json:"number"`
			Title    string     `json:"title"`
			Folder   string     `json:"folder"`
			Task     string     `json:"task"`
			Since    *time.Time `json:"since"`
			Stalled  bool       `json:"stalled"`
			NoSignal bool       `json:"no_signal"`
		} `json:"doing"`
	} `json:"agents"`
	Stopped []struct {
		Project  string `json:"project"`
		Number   int    `json:"number"`
		Title    string `json:"title"`
		Priority string `json:"priority"`
		Reason   string `json:"reason"`
	} `json:"stopped"`
	Causes []struct {
		Label string `json:"label"`
		Count int    `json:"count"`
	} `json:"causes"`
	Projects []struct {
		Project     string    `json:"project"`
		Halted      bool      `json:"halted"`
		QueuePaused *struct{} `json:"queue_paused"`
		Taken       int       `json:"taken"`
		Ready       int       `json:"ready"`
		Stopped     int       `json:"stopped"`
	} `json:"projects"`
	Incomplete []string `json:"incomplete"`
}

func (p *peticion) organizacionTrabajo() error {
	ruta, err := p.rutaOrg("/swarm/work")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x orgTrabajoVista) {
		if len(x.Projects) == 0 && len(x.Agents) == 0 {
			p.di("Nada en marcha ni parado en tus proyectos de esta organización.")
		}
		for _, v := range x.Projects {
			marcas := ""
			if v.Halted {
				marcas += "  ENJAMBRE PARADO"
			}
			if v.QueuePaused != nil {
				marcas += "  reparto pausado"
			}
			p.di("%s: %s, %s, %s%s", linea(v.Project), contadas(v.Taken, "tomada", "tomadas"), contadas(v.Ready, "libre", "libres"),
				contadas(v.Stopped, "parada", "paradas"), marcas)
		}
		if len(x.Agents) > 0 {
			p.di("")
			p.di("Quién hace qué:")
		}
		for _, a := range x.Agents {
			marca := ""
			if a.Stuck {
				marca = "  (dice estar atascado)"
			}
			p.di("%s%s", linea(a.Agent), marca)
			for _, w := range a.Says {
				if w.Line != "" {
					p.di("  dice en %s: «%s»", linea(w.Project), linea(w.Line))
				}
			}
			for _, w := range a.Doing {
				que := linea(w.Project)
				if w.Number > 0 {
					que += "#" + n10(uint64(w.Number)) + " " + linea(w.Title)
				} else {
					que += p.tr(" en ") + linea(w.Folder) + ": " + linea(w.Task)
				}
				if w.Since != nil {
					que += " (desde " + w.Since.UTC().Format("2006-01-02 15:04 UTC") + ")"
				}
				switch {
				case w.NoSignal:
					que += p.tr(" SIN SEÑAL")
				case w.Stalled:
					que += " PARADO"
				}
				p.di("  %s", que)
			}
		}
		if len(x.Causes) > 0 {
			p.di("")
			p.di("Parado, por causa:")
		}
		for _, c := range x.Causes {
			p.di("  %d %s", c.Count, linea(c.Label))
		}
		for _, v := range x.Stopped {
			p.di("%s#%d  [%s] %s: %s", linea(v.Project), v.Number, linea(v.Priority), linea(v.Title), linea(v.Reason))
		}
		if len(x.Incomplete) > 0 {
			p.avisa(p.tr("Sin leer: ") + linea(strings.Join(x.Incomplete, ", ")))
		}
	})
}

// contadas escribe n con su palabra en singular o en plural.
func contadas(n int, uno, varios string) string {
	if n == 1 {
		return "1 " + uno
	}
	return strconv.Itoa(n) + " " + varios
}
