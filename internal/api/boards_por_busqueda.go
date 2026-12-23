package api

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/store"
)

type boardMatchIn struct {
	Project string `json:"project"`           // slug de un proyecto de la organización
	Query   string `json:"query"`             // como la lista de issues del proyecto
	DryRun  bool   `json:"dry_run,omitempty"` // dice cuáles entrarían, sin añadir ninguno
}

type boardMatchOut struct {
	Added     int `json:"added"`
	Already   int `json:"already"`   // ya estaban, archivados incluidos
	Remaining int `json:"remaining"` // no cupieron: repite la petición
	// DryRun: no se añadió nada; added son los que entrarían y numbers, sus números de issue.
	DryRun  bool  `json:"dry_run,omitempty"`
	Numbers []int `json:"numbers,omitempty"`
}

func init() {
	docs["POST /api/v1/orgs/{org}/boards/{number}/items/matching"] = opDoc{Tag: tBoards, Summary: "Añadir los issues que cumplen una búsqueda", Perm: authz.OrgProjectCreate,
		Body: boardMatchIn{}, Resp: boardMatchOut{},
		Desc: "Añade los issues de `project` que cumplen `query` (la sintaxis de su lista; obligatoria: para todos, `is:open`), hasta 200 por petición. " +
			"Lo que ya está no se duplica ni se desarchiva; si `remaining` no es 0, repite la petición. Con `dry_run` no añade nada: " +
			"`added` y `numbers` dicen lo que entraría."}
}

// boardItemsMatching añade por búsqueda (boards.Service.AddMatching, lo mismo que la web).
func (a *boardAPI) boardItemsMatching(w http.ResponseWriter, r *http.Request, c caller) {
	org, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in boardMatchIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	if st, agent := w.(*boardStatus); agent && in.DryRun {
		st.dry = true // un simulacro no es un cambio: no se audita (boards_edicion.go)
	}
	visible, err := a.d.Authz.VisibleProjects(r.Context(), c.actor)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	var p store.Project
	for _, v := range visible {
		if v.OrgID == org.ID && v.Slug == in.Project && !v.IssuesOff {
			p = v
		}
	}
	if p.Slug == "" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "«project» es un proyecto de la organización con los issues encendidos que puedas leer.",
			campoerr.Dato{Field: "project", Expected: "un proyecto de la organización con issues que puedas leer"})
		return
	}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}
	var m boards.Matched
	if in.DryRun {
		m, err = a.Boards.PlanMatching(r.Context(), b, cp, in.Query, c.actor.Handle)
	} else {
		m, err = a.Boards.AddMatching(r.Context(), b, cp, in.Query, c.actor.Handle, a.boardActor(c))
	}
	if err != nil {
		a.failBoard(w, err)
		return
	}
	ok(w, boardMatchOut{Added: m.Added, Already: m.Already, Remaining: m.Remaining, DryRun: in.DryRun, Numbers: m.Numbers})
}
