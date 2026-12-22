package terminal

// El resumen del día de la persona y las preguntas de los agentes de un proyecto. Solo lectura: a una pregunta se responde en
// la web, a propósito, para que ningún token conteste a su propio agente (docs/diseno/PREGUNTAS-DE-AGENTES.md).

import (
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

type resumenHoy struct {
	Changes int `json:"changes"`
	Agents  []struct {
		Agent    string   `json:"agent"`
		Changes  int      `json:"changes"`
		Reverted int      `json:"reverted"`
		Projects []string `json:"projects"`
	} `json:"agents"`
	Reverts []struct {
		Project    string `json:"project"`
		Tx         int64  `json:"tx"`
		RevertedTx int64  `json:"reverted_tx"`
		Agent      string `json:"agent"`
	} `json:"reverts"`
	Questions []preguntaDeAgente `json:"questions"`
	Proposals []struct {
		Project string `json:"project"`
		Number  int    `json:"number"`
		Title   string `json:"title"`
		Author  string `json:"author"`
	} `json:"proposals"`
	Pending []struct {
		Count int `json:"count"`
	} `json:"pending"`
	Truncated     bool `json:"truncated"`
	MoreQuestions bool `json:"more_questions"`
	MoreProposals bool `json:"more_proposals"`
}

type preguntaDeAgente struct {
	Project   string    `json:"project"`
	Agent     string    `json:"agent"`
	Question  string    `json:"question"`
	Options   []string  `json:"options"`
	Blocked   bool      `json:"blocked"`
	State     string    `json:"state"`
	Answer    string    `json:"answer"`
	CreatedAt time.Time `json:"created_at"`
	AskedAt   time.Time `json:"asked_at"` // así la llama el resumen del día
	URL       string    `json:"url"`
}

func (p *peticion) preguntaLinea(x preguntaDeAgente) {
	parada := ""
	if x.Blocked {
		parada = "(el agente está parado)"
	}
	cuando := x.CreatedAt
	if cuando.IsZero() {
		cuando = x.AskedAt
	}
	p.di("%s", partes(linea(x.Project), arroba(x.Agent), fecha(cuando), linea(x.State), parada))
	p.cuerpo(x.Question)
}

func (p *peticion) hoy() error {
	return leer(p, "/api/v1/user/today", nil, func(x resumenHoy) {
		p.di("Cambios de tus agentes en 24 horas: %d", x.Changes)
		for _, a := range x.Agents {
			revertidos := ""
			if a.Reverted > 0 {
				revertidos = strconv.Itoa(a.Reverted) + " revertidos"
			}
			p.di("  %s", partes(arroba(a.Agent), strconv.Itoa(a.Changes)+" cambios", revertidos, linea(strings.Join(a.Projects, ", "))))
		}
		if len(x.Reverts) > 0 {
			p.di("\nRevertido:")
			for _, r := range x.Reverts {
				p.di("  %s @%d deshizo @%d (%s)", linea(r.Project), r.Tx, r.RevertedTx, arroba(r.Agent))
			}
		}
		if len(x.Questions) > 0 {
			p.di("\nTe preguntan (se responde en la web):")
			for _, q := range x.Questions {
				p.preguntaLinea(q)
			}
			if x.MoreQuestions {
				p.di("  Hay más.")
			}
		}
		if len(x.Proposals) > 0 {
			p.di("\nPropuestas que te esperan:")
			for _, pr := range x.Proposals {
				p.di("  %s", partes(linea(pr.Project)+" #"+strconv.Itoa(pr.Number), linea(pr.Title), "de "+linea(pr.Author)))
			}
			if x.MoreProposals {
				p.di("  Hay más.")
			}
		}
		total := 0
		for _, a := range x.Pending {
			total += a.Count
		}
		if total > 0 {
			p.di("\nAvisos sin ver: %d (míralos con «%s avisos»).", total, terminalid.Nombre)
		}
		if x.Truncated {
			p.di("\nHubo demasiado para contarlo todo: las cifras son de una parte.")
		}
	})
}

func (p *peticion) preguntas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["agente"]; v != "" {
		q.Set("agent", v)
	}
	return lista(p, base+"/questions", q, "Ningún agente ha preguntado nada.", func(x preguntaDeAgente) {
		p.preguntaLinea(x)
		if len(x.Options) > 0 {
			p.di("  Opciones: %s", linea(strings.Join(x.Options, " | ")))
		}
		switch {
		case x.Answer != "":
			p.di("  Respuesta:")
			p.cuerpo(x.Answer)
		case x.State == "waiting":
			p.di("  Responde en %s", linea(x.URL))
		}
	})
}
