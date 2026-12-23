package terminal

// El lado del agente de las preguntas: hacer una, mirarla y retirarla. «preguntas» las lista y «esperar respuesta»
// aguarda; contestar es de una persona.

import (
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/terminalid"
)

func ordenesPreguntas() []orden {
	return []orden{
		{ruta: "preguntar", args: "<org/proyecto>", opts: "(" + optTexto + ") [--opciones A,B] [--issue N] [--ruta R] [--parado] [--si-nadie TEXTO [--minutos N]] [--agente A]", n: 1,
			valores: append([]string{"opciones", "issue", "ruta", "agente", "si-nadie", "minutos"}, conTexto...), marcas: []string{"parado"}, hacer: (*peticion).preguntar,
			ayuda: "Un agente le pregunta algo a una persona. --parado dice que no puede seguir sin la respuesta; --issue y --ruta, sobre qué es.\nCon sesión de persona, --agente dice cuál de tus agentes pregunta. --si-nadie dice qué hará si nadie contesta en --minutos (o en el plazo\ndel proyecto): no vale como aprobación y una persona puede corregirlo. Después, «esperar respuesta»."},
		{ruta: "pregunta limites", args: "<org/proyecto>", n: 1, hacer: (*peticion).preguntaLimites,
			ayuda: "Cuánto espera una pregunta antes de caducar y cuántas caben en el proyecto. Los cambia una persona en la web."},
		{ruta: "pregunta ver", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).preguntaVer, ayuda: "Una pregunta y, si ya la tiene, su respuesta."},
		{ruta: "pregunta retirar", args: "<org/proyecto> <id>", opts: "[--agente A]", n: 2, valores: []string{"agente"}, hacer: (*peticion).preguntaRetirar,
			ayuda: "Retira una pregunta que ya no hace falta contestar. Un agente solo las suyas."},
	}
}

func (p *peticion) verPregunta(x preguntaDeAgente) {
	p.preguntaLinea(x)
	if len(x.Options) > 0 {
		p.di("  Opciones: %s", linea(strings.Join(x.Options, " | ")))
	}
	if x.IfNoAnswer != "" {
		p.di("  Si nadie contesta: %s", linea(x.IfNoAnswer))
		if x.State == "expired" {
			p.di("  Venció sin respuesta y siguió con eso. No es una aprobación.")
		}
	}
	if x.Answer != "" {
		p.di("  Respuesta:")
		p.cuerpo(x.Answer)
	}
}

func (p *peticion) preguntar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"question": texto}
	if v := p.valores["opciones"]; v != "" {
		cuerpo["options"] = strings.Split(v, ",")
	}
	if v, ok := p.valores["issue"]; ok {
		n, err := numero(strings.TrimPrefix(v, "#"), "--issue")
		if err != nil {
			return err
		}
		cuerpo["issue"] = n
	}
	if v := p.valores["ruta"]; v != "" {
		cuerpo["path"] = v
	}
	if p.marcas["parado"] {
		cuerpo["blocked"] = true
	}
	if v := p.valores["si-nadie"]; v != "" {
		cuerpo["if_no_answer"] = v
	}
	if v, ok := p.valores["minutos"]; ok {
		n, err := numero(v, "--minutos")
		if err != nil {
			return err
		}
		cuerpo["wait_minutes"] = n
	}
	if v := p.valores["agente"]; v != "" {
		cuerpo["agent"] = strings.TrimPrefix(v, "@")
	}
	return hecho(p, http.MethodPost, base+"/questions", nil, cuerpo, func(x preguntaDeAgente) {
		p.di("Preguntado. Para aguardar: %s esperar respuesta %s %s", terminalid.Nombre, p.args[0], linea(x.ID))
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
	})
}

func (p *peticion) preguntaRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	if err != nil {
		return "", err
	}
	return base + "/questions/" + id, nil
}

func (p *peticion) preguntaLimites() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, base+"/questions/limits", nil, nil, func(x struct {
		TTLHours    int `json:"ttl_hours"`
		PerAgent    int `json:"per_agent"`
		PerOwner    int `json:"per_owner"`
		PerProject  int `json:"per_project"`
		PerDayOwner int `json:"per_day_owner"`
	}) {
		p.di("Una pregunta caduca a las %d horas", x.TTLHours)
		p.di("Esperando a la vez: %d por agente, %d por responsable, %d en el proyecto", x.PerAgent, x.PerOwner, x.PerProject)
		p.di("En 24 horas, %d por responsable", x.PerDayOwner)
		p.cambiaUnaPersona("preguntas")
	})
}

func (p *peticion) preguntaVer() error {
	ruta, err := p.preguntaRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, p.verPregunta)
}

func (p *peticion) preguntaRetirar() error {
	ruta, err := p.preguntaRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["agente"]; v != "" {
		q.Set("agent", strings.TrimPrefix(v, "@"))
	}
	return hecho(p, http.MethodDelete, ruta, q, nil, func(struct{}) { p.di("Retirada.") })
}
