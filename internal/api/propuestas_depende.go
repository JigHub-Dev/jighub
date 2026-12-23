package api

import (
	"context"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Dependencias entre propuestas («depende de #N», proposals/depende.go). Las cambia quien la propuso o quien puede unir.

type propDependencyJSON struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"` // open | draft | merged | closed | reverted (entró y se revirtió)
}

type propDependenciesJSON struct {
	// DependsOn son las que tienen que entrar antes (también las que ya entraron); Blocks, las abiertas que esperan a esta.
	DependsOn []propDependencyJSON `json:"depends_on"`
	Blocks    []propDependencyJSON `json:"blocks"`
	// Blocked: alguna de DependsOn no está dentro (no entró, o se revirtió), así que esta no se puede unir.
	Blocked bool `json:"blocked"`
}

func dependencyViews(list []proposals.Dependency) []propDependencyJSON {
	out := []propDependencyJSON{}
	for _, d := range list {
		out = append(out, propDependencyJSON{Number: d.Number, Title: d.Title, State: d.State})
	}
	return out
}

// dependenciesOf es la vista de las dependencias de pr.
func (a *API) dependenciesOf(ctx context.Context, pr proposals.Proposal) (propDependenciesJSON, error) {
	d, err := a.prop.Props.Dependencies(ctx, pr)
	if err != nil {
		return propDependenciesJSON{}, err
	}
	return propDependenciesJSON{DependsOn: dependencyViews(d.DependsOn), Blocks: dependencyViews(d.Blocks), Blocked: len(d.Unmet()) > 0}, nil
}

func (a *API) writeDependencies(w http.ResponseWriter, r *http.Request, pr proposals.Proposal) {
	out, err := a.dependenciesOf(r.Context(), pr)
	if err != nil {
		a.failProp(w, err)
		return
	}
	ok(w, out)
}

func (a *API) propDependencies(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, pr, good := a.reviewerProp(w, r, c, false)
	if !good {
		return
	}
	a.writeDependencies(w, r, pr)
}

// propDependency es PUT y DELETE …/proposals/{number}/dependencies/{on}.
func (a *API) propDependency(add bool) func(http.ResponseWriter, *http.Request, caller) {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		r, p, pr, good := a.reviewerProp(w, r, c, true)
		if !good {
			return
		}
		ctx := r.Context()
		// El alcance del token se mira aquí: el servicio solo sabe de la cuenta.
		if !a.can(ctx, c, authz.ProjectLand, p) && !a.prop.Props.ActsForAuthor(ctx, c.actor.ID, pr) {
			a.deny(w, r, c, authz.ProjectLand, "proposal", pr.ID.String())
			return
		}
		on, err := strconv.Atoi(r.PathValue("on"))
		if err != nil || on < 1 {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "La propuesta de la que depende se dice por su número.", campoerr.Dato{Field: "on", Expected: "el número de una propuesta de este proyecto"})
			return
		}
		u, err := a.d.Q.GetUser(ctx, c.actor.ID)
		if err != nil {
			a.failProp(w, err)
			return
		}
		if err := a.changeDependency(ctx, p, u, pr.Number, on, add); err != nil {
			a.failProp(w, err)
			return
		}
		a.writeDependencies(w, r, pr)
	}
}

func (a *API) changeDependency(ctx context.Context, p store.Project, u store.User, number, on int, add bool) error {
	if add {
		return a.prop.Props.AddDependency(ctx, p, u, number, on)
	}
	return a.prop.Props.RemoveDependency(ctx, p, u, number, on)
}
