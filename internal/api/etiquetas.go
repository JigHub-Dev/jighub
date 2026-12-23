package api

// Fusionar etiquetas y añadir las que falten del juego de la organización (docs/diseno/etiquetas-de-organizacion-y-fusion.md).
// Las reglas están en internal/labels/merge.go y defaults.go.

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/labels"
)

type labelMergeIn struct {
	Into        string `json:"into"`
	ConfirmUses *int   `json:"confirm_uses,omitempty"` // el `uses` de la etiqueta que se fusiona
}

type labelMergeJSON struct {
	From         string `json:"from"`
	Into         string `json:"into"`
	Uses         int    `json:"uses"` // issues, propuestas, cambios y demás que llevaban la de origen
	Issues       int    `json:"issues"`
	Proposals    int    `json:"proposals"`
	Changes      int    `json:"changes"`
	Discussed    int    `json:"discussions"`
	AlreadyHad   int    `json:"already_had"`
	GroupDoubled int    `json:"group_doubled"`         // issues que quedan con dos etiquetas del grupo de la de destino; no se les quita ninguna
	GroupQuery   string `json:"group_query,omitempty"` // búsqueda que los lista
	Rules        int    `json:"rules"`
	Webhooks     int    `json:"webhooks"`
	Filters      int    `json:"filters"`
	LongFilter   int    `json:"filters_too_long"`
	Reappears    bool   `json:"inherited_reappears"` // el proyecto vuelve a heredar una de la organización con el nombre viejo
}

func mergeJSON(m labels.Merge) labelMergeJSON {
	return labelMergeJSON{From: m.From.Name, Into: m.Into.Name, Uses: m.Uses(), Issues: m.Issues, Proposals: m.Proposals, Changes: m.Changes, Discussed: m.Discussed,
		AlreadyHad: m.Already, GroupDoubled: m.Doubles.Issues, GroupQuery: m.Doubles.Query, Rules: m.Rules, Webhooks: m.Webhooks, Filters: m.Filters, LongFilter: m.LongFilter, Reappears: m.Reappears}
}

func (a *API) labelMerge(w http.ResponseWriter, r *http.Request, c caller) {
	_, lc, good := a.settingsGate(w, r, c)
	if !good {
		return
	}
	if !c.actor.IsHuman() { // también sin confirm_uses: no se le ofrece un recuento que confirmar
		a.failMerge(w, labels.Merge{}, labels.ErrMergePeople)
		return
	}
	var in labelMergeIn
	if !readJSON(w, r, &in) {
		return
	}
	list, err := a.t.Labels.Effective(r.Context(), lc.cp)
	if err != nil {
		a.failLabel(w, err)
		return
	}
	var from, into labels.Label
	for _, l := range list {
		if strings.EqualFold(l.Name, r.PathValue("label")) {
			from = l
		}
		if strings.EqualFold(l.Name, strings.TrimSpace(in.Into)) {
			into = l
		}
	}
	if from.Name == "" || into.Name == "" {
		fail(w, http.StatusNotFound, "not_found", "No existe esa etiqueta en el proyecto.")
		return
	}
	if in.ConfirmUses == nil {
		plan, err := a.t.Labels.PlanMerge(r.Context(), lc.cp, from.ID, into.ID)
		if err != nil {
			a.failMerge(w, plan, err)
			return
		}
		uses := plan.Uses()
		failDetails(w, http.StatusUnprocessableEntity, "invalid",
			fmt.Sprintf("Fusionar no se deshace y borra la etiqueta de origen: repite con `confirm_uses` igual a sus usos, %d (en `jh`, `--usos %d`).", uses, uses),
			withSet(mergeJSON(plan), "confirm_uses", uses))
		return
	}
	m, err := a.t.Labels.Merge(r.Context(), lc.cp, from.ID, into.ID, *in.ConfirmUses, c.actor, c.ip)
	if err != nil {
		a.failMerge(w, m, err)
		return
	}
	ok(w, mergeJSON(m))
}

func (a *API) failMerge(w http.ResponseWriter, m labels.Merge, err error) {
	switch {
	case errors.Is(err, labels.ErrMergePeople):
		fail(w, http.StatusForbidden, "people_only", err.Error())
	case errors.Is(err, labels.ErrMergeConfirm):
		uses := m.Uses()
		failDetails(w, http.StatusConflict, "conflict",
			fmt.Sprintf("%s. Ahora son %d usos: si sigues queriendo fusionar, repite con `confirm_uses` igual a %d (en `jh`, `--usos %d`).", err.Error(), uses, uses, uses),
			withSet(mergeJSON(m), "confirm_uses", uses))
	case errors.Is(err, labels.ErrMergeSame), errors.Is(err, labels.ErrMergeInherited):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		a.failLabel(w, err)
	}
}

type labelsAddedJSON struct {
	Added []string `json:"added"`
}

func (a *API) labelAddDefaults(w http.ResponseWriter, r *http.Request, c caller) {
	p, lc, good := a.settingsGate(w, r, c)
	if !good {
		return
	}
	d, err := accounts.NewProjectDefaultsOfOrg(r.Context(), a.d.Q, lc.cp.OrgID)
	if err != nil {
		a.failLabel(w, err)
		return
	}
	added, err := a.t.Labels.AddMissing(r.Context(), lc.cp, d.Labels)
	if err != nil {
		a.failLabel(w, err)
		return
	}
	if len(added) > 0 {
		a.auditProject(r, c, p, audit.LabelDefaultsAdded, "project", lc.cp.Slug)
	}
	ok(w, labelsAddedJSON{Added: added})
}
