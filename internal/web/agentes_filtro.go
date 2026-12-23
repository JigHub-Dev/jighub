package web

import (
	"jighub/internal/web/vistas/vbase"
	"net/http"
	"sort"
)

func hideAgents(r *http.Request) bool {
	return r.URL.Query().Get(vbase.AgentsParam) == vbase.AgentsHide
}

// dropAgents quita las cuentas de agentes de una lista de personas.
func dropAgents(refs []vbase.PersonRef) []vbase.PersonRef {
	out := refs[:0:0]
	for _, p := range refs {
		if p.Kind != "agent" {
			out = append(out, p)
		}
	}
	return out
}

// agentFilterOf arma el chip a partir de la petición: conserva los parámetros que ya hay salvo la paginación, que se reinicia.
func agentFilterOf(r *http.Request) vbase.AgentFilterVM {
	f := vbase.AgentFilterVM{Action: r.URL.Path, On: hideAgents(r)}
	q := r.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		if k != vbase.AgentsParam && k != "pagina" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range q[k] {
			f.Keep = append(f.Keep, vbase.HiddenField{Name: k, Value: v})
		}
	}
	return f
}
