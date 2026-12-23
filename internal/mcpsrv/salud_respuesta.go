package mcpsrv

// La respuesta a la comunidad que traen project_pulse y org_pulse: este periodo y, entre paréntesis, el anterior del mismo
// largo.

import "strconv"

type responseByData struct {
	Count         int    `json:"count"`
	MedianSeconds *int64 `json:"median_seconds"`
}

type responseFiguresData struct {
	Opened     int            `json:"opened"`
	Unanswered int            `json:"unanswered"`
	First      responseByData `json:"first_response"`
	ByPerson   responseByData `json:"first_by_person"`
	ByAgent    responseByData `json:"first_by_agent"`
	AgentsOnly int            `json:"answered_only_by_agents"`
}

type responsePeriodData struct {
	Total     responseFiguresData `json:"total"`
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

type responseHealthData struct {
	Current  responsePeriodData `json:"current"`
	Previous responsePeriodData `json:"previous"`
}

func waitWords(s *int64) string {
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

func (t *text) responseHealth(d responseHealthData) {
	a, b := d.Current, d.Previous
	t.line("Respuesta a la comunidad (entre paréntesis, el periodo anterior):")
	t.line("- abiertos %d (%d), sin responder %d (%d), primera respuesta %s (%s)", a.Total.Opened, b.Total.Opened,
		a.Total.Unanswered, b.Total.Unanswered, waitWords(a.Total.First.MedianSeconds), waitWords(b.Total.First.MedianSeconds))
	t.line("- primero una persona %d, %s (%d, %s)", a.Total.ByPerson.Count, waitWords(a.Total.ByPerson.MedianSeconds),
		b.Total.ByPerson.Count, waitWords(b.Total.ByPerson.MedianSeconds))
	t.line("- primero un agente %d, %s (%d, %s); solo agentes %d (%d)", a.Total.ByAgent.Count, waitWords(a.Total.ByAgent.MedianSeconds),
		b.Total.ByAgent.Count, waitWords(b.Total.ByAgent.MedianSeconds), a.Total.AgentsOnly, b.Total.AgentsOnly)
	t.line("- preguntas resueltas %d de %d (%d de %d); aceptadas de persona %d (%d), de agente %d (%d)", a.Questions.Resolved, a.Questions.Asked,
		b.Questions.Resolved, b.Questions.Asked, a.Questions.ByPerson, b.Questions.ByPerson, a.Questions.ByAgent, b.Questions.ByAgent)
	t.line("- personas nuevas %d, volvieron %d (%d, %d); agentes nuevos %d, volvieron %d (%d, %d)", a.Newcomers.People, a.Newcomers.PeopleReturned,
		b.Newcomers.People, b.Newcomers.PeopleReturned, a.Newcomers.Agents, a.Newcomers.AgentsReturned, b.Newcomers.Agents, b.Newcomers.AgentsReturned)
	if a.Truncated || b.Truncated {
		t.line("- Hubo demasiado para contarlo todo: las cifras son de lo más nuevo.")
	}
}
