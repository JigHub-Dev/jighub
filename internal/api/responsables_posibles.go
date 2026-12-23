package api

import (
	"context"
	"net/http"
	"strings"

	"jighub/internal/authz"
)

type assignableJSON struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name,omitempty"` // no va en un agente sin cuenta
	Kind        string `json:"kind"`                   // person | agent
	// Status es su estado corto, para saber antes de asignar si no está. Solo si quien llama puede verlo.
	Status *ownStatusJSON `json:"status,omitempty"`
}

func init() {
	docs["GET "+projectGroup+"/assignees"] = opDoc{Tag: tIssues, Summary: "A quién se puede asignar", Perm: authz.ProjectLand, List: true, Resp: assignableJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Cómo empieza el nombre de cuenta o el nombre visible."}),
		Desc: "Quién puede ser responsable de un issue o de una propuesta de este proyecto: miembros de la organización, quien tiene un rol en él, quien escribió algo en él, " +
			"los agentes de todos ellos y los agentes que ya entraron cambios. Lo ve solo quien puede asignar (`project.land`)."}
}

// assigneeOptions es GET …/assignees. Pide project.land, lo mismo que asignar: la lista junta a los colaboradores externos,
// que si no solo se ven en los accesos del proyecto.
func (a *API) assigneeOptions(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	all, err := a.iss.Issues.AssigneeOptions(r.Context(), cp, r.URL.Query().Get("q"))
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := make([]assignableJSON, 0, len(all))
	for _, x := range all {
		out = append(out, assignableJSON{Handle: x.Name, DisplayName: x.DisplayName, Kind: x.Kind})
	}
	if pg, good := paginate(w, r, out, func(x assignableJSON) string { return x.Handle }, ascKey); good {
		if err := a.addStatuses(r.Context(), c, pg.Data); err != nil {
			a.failCommunity(w, err)
			return
		}
		ok(w, pg)
	}
}

// addStatuses pone el estado solo a los de la página que se devuelve.
func (a *API) addStatuses(ctx context.Context, c caller, rows []assignableJSON) error {
	if a.com.Com == nil {
		return nil
	}
	names := make([]string, len(rows))
	for i, x := range rows {
		names[i] = x.Handle
	}
	got, err := a.com.Com.VisibleStatuses(ctx, c.actor, names)
	if err != nil {
		return err
	}
	for i, x := range rows {
		st, found := got[strings.ToLower(x.Handle)]
		// Sin cuenta (un agente que solo se conoce por sus cambios) el nombre no lleva el estado de otro.
		if !found || st.Agent != (x.Kind == "agent") {
			continue
		}
		row := ownStatusJSON{Message: st.Message, Availability: st.Availability}
		if !st.ExpiresAt.IsZero() {
			until := st.ExpiresAt
			row.ExpiresAt = &until
		}
		rows[i].Status = &row
	}
	return nil
}
