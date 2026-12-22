package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/labels"
)

// Etiquetas en las discusiones: las del proyecto, con el permiso de etiquetar issues (project.land).
//
//	PUT    /api/v1/projects/{org}/{project}/discussions/{number}/labels/{label}
//	DELETE /api/v1/projects/{org}/{project}/discussions/{number}/labels/{label}

const discussionLabelPath = discussionsBase + "/{number}/labels/{label}"

// discussionLabelsOf son las etiquetas puestas a esas discusiones, por número; las que no llevan ninguna traen una lista vacía.
func (a *API) discussionLabelsOf(ctx context.Context, cp conv.Project, numbers ...int32) (map[int32][]labelJSON, error) {
	out := make(map[int32][]labelJSON, len(numbers))
	keys := make([]string, len(numbers))
	for i, n := range numbers {
		out[n], keys[i] = []labelJSON{}, strconv.Itoa(int(n))
	}
	if a.iss.Labels == nil {
		return out, nil
	}
	byKey, err := a.iss.Labels.ForSubjects(ctx, cp, "discussion", keys)
	if err != nil {
		return out, err
	}
	for i, n := range numbers {
		for _, l := range byKey[keys[i]] {
			out[n] = append(out[n], labelJSON{Name: l.Name, Color: l.Color})
		}
	}
	return out, nil
}

// discussionLabelFilter es el nombre por el que filtrar la lista: el de hoy si el pedido es el de una que se fusionó en otra.
// Uno que ninguna lleva se deja como está y no encuentra nada.
func (a *API) discussionLabelFilter(ctx context.Context, cp conv.Project, name string) string {
	name = strings.TrimSpace(name)
	if name == "" || a.iss.Labels == nil {
		return name
	}
	all, err := a.iss.Labels.Effective(ctx, cp)
	if err != nil {
		return name
	}
	for _, l := range all {
		if strings.EqualFold(l.Name, name) {
			return l.Name
		}
	}
	for _, l := range all {
		if l.Is(name) {
			return l.Name
		}
	}
	return name
}

func (a *API) discussionLabelPut(w http.ResponseWriter, r *http.Request, c caller) {
	a.discussionLabel(w, r, c, true)
}

func (a *API) discussionLabelDelete(w http.ResponseWriter, r *http.Request, c caller) {
	a.discussionLabel(w, r, c, false)
}

func (a *API) discussionLabel(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	_, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	d, _, good := a.discussionOne(w, r, c, p)
	if !good {
		return
	}
	const missing = "No existe esa etiqueta en el proyecto."
	if a.iss.Labels == nil {
		fail(w, http.StatusNotFound, "not_found", missing)
		return
	}
	all, err := a.iss.Labels.Effective(r.Context(), cp)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las etiquetas.")
		return
	}
	var found labels.Label
	for _, l := range all {
		if strings.EqualFold(l.Name, r.PathValue("label")) {
			found = l
		}
	}
	if found.Name == "" {
		fail(w, http.StatusNotFound, "not_found", missing)
		return
	}
	sub := conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}
	if on {
		_, err = a.iss.Labels.Apply(r.Context(), sub, found.ID, c.convActor())
	} else {
		_, err = a.iss.Labels.Remove(r.Context(), sub, found.ID, c.convActor())
	}
	switch {
	case errors.Is(err, labels.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", missing)
	case err != nil:
		a.failConv(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
