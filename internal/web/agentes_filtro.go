package web

import (
	"net/http"
	"net/url"
	"sort"
)

// Filtro «Ocultar agentes»: `?agentes=ocultar` (una sola forma) quita las cuentas de agentes de las listas de personas (búsqueda de
// personas, seguidores y seguidos, personas de una organización, estrellas y observadores de un proyecto) y los autores agentes de la
// lista de discusiones. Es una vista: no cambia permisos ni lo que otras páginas muestran. La página lo dibuja como un botón
// conmutador (`aria-pressed`) dentro de un formulario GET, así que funciona sin JavaScript y conserva los demás filtros.
const (
	agentsParam = "agentes"
	agentsHide  = "ocultar"
)

func hideAgents(r *http.Request) bool { return r.URL.Query().Get(agentsParam) == agentsHide }

// dropAgents quita las cuentas de agentes de una lista de personas.
func dropAgents(refs []PersonRef) []PersonRef {
	out := refs[:0:0]
	for _, p := range refs {
		if p.Kind != "agent" {
			out = append(out, p)
		}
	}
	return out
}

// hasAgent dice si la lista incluye alguna cuenta de agente (para ofrecer el chip solo donde sirve).
func hasAgent(refs []PersonRef) bool {
	for _, p := range refs {
		if p.Kind == "agent" {
			return true
		}
	}
	return false
}

// emptyPeople es la frase de una lista de personas vacía: no dice «nadie» si la cifra de al lado cuenta a alguien.
func emptyPeople(total int, agentsHidden bool, none string) string {
	switch {
	case total == 0:
		return none
	case agentsHidden:
		return "Con los agentes ocultos no queda nadie que mostrar."
	}
	return "Ninguna de esas cuentas se puede mostrar aquí."
}

// withAgentsParam añade `agentes=ocultar` a un enlace de la misma página si el filtro está puesto, para que seguirlo no lo pierda.
func withAgentsParam(href string, on bool) string {
	if !on {
		return href
	}
	u, err := url.Parse(href)
	if err != nil {
		return href
	}
	q := u.Query()
	q.Set(agentsParam, agentsHide)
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

// agentFilterOf arma el chip a partir de la petición: conserva los parámetros que ya hay salvo la paginación, que se reinicia.
func agentFilterOf(r *http.Request) AgentFilterVM {
	f := AgentFilterVM{Action: r.URL.Path, On: hideAgents(r)}
	q := r.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		if k != agentsParam && k != "pagina" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range q[k] {
			f.Keep = append(f.Keep, HiddenField{k, v})
		}
	}
	return f
}
