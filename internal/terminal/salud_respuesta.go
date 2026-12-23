package terminal

// La respuesta a la comunidad que traen «proyecto resumen» y «organizacion resumen»: este periodo y, entre paréntesis, el
// anterior del mismo largo.

import "strconv"

type respuestaDeJSON struct {
	Count         int    `json:"count"`
	MedianSeconds *int64 `json:"median_seconds"`
}

type cifrasRespuestaJSON struct {
	Opened     int             `json:"opened"`
	Unanswered int             `json:"unanswered"`
	First      respuestaDeJSON `json:"first_response"`
	ByPerson   respuestaDeJSON `json:"first_by_person"`
	ByAgent    respuestaDeJSON `json:"first_by_agent"`
	AgentsOnly int             `json:"answered_only_by_agents"`
}

type periodoRespuestaJSON struct {
	Total     cifrasRespuestaJSON `json:"total"`
	Questions struct {
		Asked    int `json:"asked"`
		Resolved int `json:"resolved"`
		ByPerson int `json:"accepted_from_person"`
		ByAgent  int `json:"accepted_from_agent"`
	} `json:"questions"`
	Newcomers struct {
		People         int `json:"people"`
		PeopleReturned int `json:"people_returned"`
		Agents         int `json:"agents"`
		AgentsReturned int `json:"agents_returned"`
	} `json:"newcomers"`
	Truncated bool `json:"truncated"`
}

type saludRespuestaJSON struct {
	Current  periodoRespuestaJSON `json:"current"`
	Previous periodoRespuestaJSON `json:"previous"`
}

func esperaEnClaro(s *int64) string {
	if s == nil {
		return "sin datos"
	}
	switch v := *s; {
	case v < 60:
		return "menos de 1 min"
	case v < 3600:
		return strconv.FormatInt(v/60, 10) + " min"
	case v < 48*3600:
		return strconv.FormatInt(v/3600, 10) + " h"
	default:
		return strconv.FormatInt(v/86400, 10) + " días"
	}
}

func (p *peticion) saludRespuesta(s saludRespuestaJSON) {
	a, b := s.Current, s.Previous
	p.di("Respuesta a la comunidad (entre paréntesis, el periodo anterior):")
	p.di("  abiertos %d (%d), sin responder %d (%d), primera respuesta %s (%s)", a.Total.Opened, b.Total.Opened,
		a.Total.Unanswered, b.Total.Unanswered, esperaEnClaro(a.Total.First.MedianSeconds), esperaEnClaro(b.Total.First.MedianSeconds))
	p.di("  primero una persona %d, %s (%d, %s)", a.Total.ByPerson.Count, esperaEnClaro(a.Total.ByPerson.MedianSeconds),
		b.Total.ByPerson.Count, esperaEnClaro(b.Total.ByPerson.MedianSeconds))
	p.di("  primero un agente %d, %s (%d, %s); solo agentes %d (%d)", a.Total.ByAgent.Count, esperaEnClaro(a.Total.ByAgent.MedianSeconds),
		b.Total.ByAgent.Count, esperaEnClaro(b.Total.ByAgent.MedianSeconds), a.Total.AgentsOnly, b.Total.AgentsOnly)
	p.di("  preguntas resueltas %d de %d (%d de %d); aceptadas de persona %d (%d), de agente %d (%d)", a.Questions.Resolved, a.Questions.Asked,
		b.Questions.Resolved, b.Questions.Asked, a.Questions.ByPerson, b.Questions.ByPerson, a.Questions.ByAgent, b.Questions.ByAgent)
	p.di("  personas nuevas %d, volvieron %d (%d, %d); agentes nuevos %d, volvieron %d (%d, %d)", a.Newcomers.People, a.Newcomers.PeopleReturned,
		b.Newcomers.People, b.Newcomers.PeopleReturned, a.Newcomers.Agents, a.Newcomers.AgentsReturned, b.Newcomers.Agents, b.Newcomers.AgentsReturned)
	if a.Truncated || b.Truncated {
		p.di("  Hubo demasiado para contarlo todo: las cifras son de lo más nuevo.")
	}
}
