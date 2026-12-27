package vbase

import (
	"context"
	"net/url"

	"jighub/internal/textos"
)

// Filtro «Ocultar agentes»: `?agentes=ocultar` (una sola forma) quita las cuentas de agentes de las listas de personas (búsqueda de
// personas, seguidores y seguidos, personas de una organización, estrellas y observadores de un proyecto) y los autores agentes de la
// lista de discusiones. Es una vista: no cambia permisos ni lo que otras páginas muestran. La página lo dibuja como un botón
// conmutador (`aria-pressed`) dentro de un formulario GET, así que funciona sin JavaScript y conserva los demás filtros.
const (
	AgentsParam = "agentes"
	AgentsHide  = "ocultar"
)

// hasAgent dice si la lista incluye alguna cuenta de agente (para ofrecer el chip solo donde sirve).
func HasAgent(refs []PersonRef) bool {
	for _, p := range refs {
		if p.Kind == "agent" {
			return true
		}
	}
	return false
}

// emptyPeople es la frase de una lista de personas vacía: no dice «nadie» si la cifra de al lado cuenta a alguien.
func EmptyPeople(ctx context.Context, total int, agentsHidden bool, none string) string {
	switch {
	case total == 0:
		return none
	case agentsHidden:
		return textos.EnjambreAgentesNadieOcultos.T(ctx)
	}
	return textos.EnjambreAgentesNingunaCuenta.T(ctx)
}

// withAgentsParam añade `agentes=ocultar` a un enlace de la misma página si el filtro está puesto, para que seguirlo no lo pierda.
func WithAgentsParam(href string, on bool) string {
	if !on {
		return href
	}
	u, err := url.Parse(href)
	if err != nil {
		return href
	}
	q := u.Query()
	q.Set(AgentsParam, AgentsHide)
	u.RawQuery = q.Encode()
	return u.String()
}

// AgentFilterVM es el dato del chip «Ocultar agentes».
type AgentFilterVM struct {
	Action string        // la página donde está (el formulario vuelve a ella)
	Keep   []HiddenField // el resto de filtros de la petición, para no perderlos
	On     bool
}

// HiddenField es un campo oculto del formulario del chip.
type HiddenField struct{ Name, Value string }
