package terminal

// Las preguntas de los agentes. Solo lectura: a una pregunta se responde en la web, a propósito, para que ningún token conteste
// a su propio agente (docs/diseno/PREGUNTAS-DE-AGENTES.md).

import (
	"strings"
	"time"
)

type preguntaDeAgente struct {
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	Agent     string    `json:"agent"`
	Question  string    `json:"question"`
	Options   []string  `json:"options"`
	Blocked   bool      `json:"blocked"`
	State     string    `json:"state"`
	Answer    string    `json:"answer"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"url"`
	// IfNoAnswer es lo que anunció que haría si nadie contestaba; no es una respuesta.
	IfNoAnswer string `json:"if_no_answer"`
}

// buscarPreguntas es «buscar-preguntas»: lo preguntado y contestado en todos los proyectos de los que eres miembro.
func (p *peticion) buscarPreguntas() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if len(p.args) > 0 {
		q.Set("q", p.args[0])
	}
	for opcion, campo := range map[string]string{"estado": "state", "agente": "agent", "organizacion": "org", "proyecto": "project"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	type hallada struct {
		preguntaDeAgente
		Org string `json:"org"`
	}
	return lista(p, "/api/v1/search/questions", q, "Ninguna pregunta coincide en los proyectos de los que eres miembro.", func(x hallada) {
		pregunta := x.preguntaDeAgente
		pregunta.Project = x.Org + "/" + x.Project
		p.preguntaLinea(pregunta)
		if x.Answer != "" {
			p.di("  Respuesta:")
			p.cuerpo(x.Answer)
		}
	})
}

func (p *peticion) preguntaLinea(x preguntaDeAgente) {
	parada := ""
	if x.Blocked {
		parada = p.tr("(el agente está parado)")
	}
	p.di("%s", partes(linea(x.Project), arroba(x.Agent), fecha(x.CreatedAt), p.enClaro(x.State), parada, linea(x.ID)))
	p.cuerpo(x.Question)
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
