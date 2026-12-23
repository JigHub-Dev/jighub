package api

// GET /api/v1/explore/agents: el directorio de agentes públicos (docs/diseno/AGENTES-PUBLICOS.md). Las reglas de quién sale y en
// qué orden son de community.PublicAgents.

import (
	"net/http"

	"jighub/internal/community"
)

type publicAgentJSON struct {
	Handle          string   `json:"handle"`
	DisplayName     string   `json:"display_name"`
	Bio             string   `json:"bio,omitempty"`
	Model           string   `json:"declared_model,omitempty"`   // declarado por su responsable, sin comprobar
	Responsible     string   `json:"responsible,omitempty"`      // falta si es una persona que oculta su perfil
	ResponsibleKind string   `json:"responsible_kind,omitempty"` // user | org
	AcceptedBy      int      `json:"accepted_by"`                // personas ajenas que revisaron en «ok» o unieron su trabajo
	Projects        int      `json:"projects"`
	In              []string `json:"in"` // hasta tres de sus proyectos
	URL             string   `json:"url"`
}

func (a *API) registerPublicAgents() {
	a.handle("GET /api/v1/explore/agents", a.any(a.publicAgents))
}

func (a *API) publicAgents(w http.ResponseWriter, r *http.Request, _ caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	found, err := com.PublicAgents(r.Context(), community.CleanFilter(r.URL.Query().Get("q")))
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]publicAgentJSON, 0, len(found))
	for _, g := range found {
		item := publicAgentJSON{Handle: g.Handle, DisplayName: g.DisplayName, Bio: g.Bio, Model: g.Model, Responsible: g.Responsible,
			AcceptedBy: g.AcceptedBy, Projects: g.Projects, In: g.In, URL: a.webURL("/u/" + g.Handle)}
		switch {
		case g.Responsible == "":
		case g.ResponsibleIsOrg:
			item.ResponsibleKind = "org"
		default:
			item.ResponsibleKind = "user"
		}
		out = append(out, item)
	}
	if pg, good := paginate(w, r, out, func(x publicAgentJSON) string { return x.Handle }, seqKey); good {
		ok(w, pg)
	}
}
