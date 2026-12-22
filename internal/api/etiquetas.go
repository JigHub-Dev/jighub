package api

// Fusionar etiquetas y añadir las que falten del juego de la organización (docs/diseno/etiquetas-de-organizacion-y-fusion.md).
// Las reglas están en internal/labels/merge.go y defaults.go.

import (
	"errors"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/labels"
)

type labelMergeIn struct {
	Into        string `json:"into"`
	ConfirmUses *int   `json:"confirm_uses,omitempty"` // el `uses` de la etiqueta que se fusiona
}

type labelMergeJSON struct {
	From       string `json:"from"`
	Into       string `json:"into"`
	Uses       int    `json:"uses"` // issues, propuestas, cambios y demás que llevaban la de origen
	Issues     int    `json:"issues"`
	Proposals  int    `json:"proposals"`
	Changes    int    `json:"changes"`
	Discussed  int    `json:"discussions"`
	AlreadyHad int    `json:"already_had"`
	Rules      int    `json:"rules"`
	Webhooks   int    `json:"webhooks"`
	Filters    int    `json:"filters"`
	LongFilter int    `json:"filters_too_long"`
	Reappears  bool   `json:"inherited_reappears"` // el proyecto vuelve a heredar una de la organización con el nombre viejo
}

func mergeJSON(m labels.Merge) labelMergeJSON {
	return labelMergeJSON{From: m.From.Name, Into: m.Into.Name, Uses: m.Uses(), Issues: m.Issues, Proposals: m.Proposals, Changes: m.Changes, Discussed: m.Discussed,
		AlreadyHad: m.Already, Rules: m.Rules, Webhooks: m.Webhooks, Filters: m.Filters, LongFilter: m.LongFilter, Reappears: m.Reappears}
}

func (a *API) labelMerge(w http.ResponseWriter, r *http.Request, c caller) {
	_, lc, good := a.settingsGate(w, r, c)
	if !good {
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
		failDetails(w, http.StatusUnprocessableEntity, "invalid",
			"Fusionar no se deshace y borra la etiqueta de origen: repite con `confirm_uses` igual a sus usos.", mergeJSON(plan))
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
	case errors.Is(err, labels.ErrMergeConfirm):
		failDetails(w, http.StatusConflict, "conflict", err.Error(), mergeJSON(m))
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
	_, lc, good := a.settingsGate(w, r, c)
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
	ok(w, labelsAddedJSON{Added: added})
}
