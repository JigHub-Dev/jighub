package terminal

// Lo enviado a proyectos ajenos. Todo lo decide /api/v1.

import (
	"net/url"
	"strconv"
	"time"

	"jighub/internal/terminalid"
)

func ordenesEnviado() []orden {
	return []orden{
		{ruta: "enviado", opts: "[--turno mio|suyo|terminado]", valores: []string{"turno"}, hacer: (*peticion).enviado,
			ayuda: "En qué quedó lo que tú y tus agentes mandasteis a proyectos donde no sois miembros: propuestas, issues, discusiones, texto en espera,\nofrecimientos y tareas apartadas. Con --turno mio, solo lo que te toca hacer."},
	}
}

func (p *peticion) enviado() error {
	q := url.Values{}
	if v := p.valores["turno"]; v != "" {
		turn := map[string]string{"mio": "yours", "suyo": "theirs", "terminado": "done"}[v]
		if turn == "" {
			return uso("--turno es mio, suyo o terminado.")
		}
		q.Set("turn", turn)
	}
	return leer(p, "/api/v1/user/contributions", q, func(v struct {
		Yours  int `json:"yours"`
		Theirs int `json:"theirs"`
		Done   int `json:"done"`
		Items  []struct {
			Org       string    `json:"org"`
			Project   string    `json:"project"`
			Kind      string    `json:"kind"`
			Number    int       `json:"number"`
			Title     string    `json:"title"`
			By        string    `json:"by"`
			Turn      string    `json:"turn"`
			Summary   string    `json:"summary"`
			UpdatedAt time.Time `json:"updated_at"`
		} `json:"items"`
	}) {
		p.di("Te toca: %d. Esperan respuesta: %d. Terminado: %d.", v.Yours, v.Theirs, v.Done)
		heads := map[string]string{"yours": "Te toca", "theirs": "Esperan respuesta", "done": "Terminado"}
		kinds := map[string]string{"proposal": "propuesta", "issue": "issue", "discussion": p.tr("discusión"), "held": "en espera", "offer": "ofrecimiento", "claim": "apartada"}
		last := ""
		for _, it := range v.Items {
			if it.Turn != last {
				last = it.Turn
				p.di("")
				p.di("%s:", heads[it.Turn])
			}
			ref := linea(it.Org) + "/" + linea(it.Project)
			if it.Number > 0 {
				ref += "#" + strconv.Itoa(it.Number)
			}
			p.di("%s  %s  %s", ref, kinds[it.Kind], linea(it.Title))
			p.di("  %s (@%s, %s)", linea(it.Summary), linea(it.By), it.UpdatedAt.UTC().Format("2006-01-02"))
		}
		if len(v.Items) == 0 {
			p.di("Nada que enseñar. Para encontrar dónde ayudar: %s para-empezar.", terminalid.Nombre)
		}
	})
}
