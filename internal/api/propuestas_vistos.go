package api

// GET y PUT …/proposals/{number}/viewed: los archivos que quien pregunta marcó como vistos al revisar. Es personal: pide
// identificarse y nunca enseña lo de otra cuenta.

import (
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

type viewedFileJSON struct {
	Path   string `json:"path"`
	Viewed bool   `json:"viewed"`
}

type viewedFilesJSON struct {
	Number  int              `json:"number"`
	Version int              `json:"version"` // la versión de la que son los archivos
	Viewed  int              `json:"viewed"`
	Total   int              `json:"total"`
	Files   []viewedFileJSON `json:"files"`
}

type viewedFilesIn struct {
	Paths   []string `json:"paths,omitempty"`
	All     bool     `json:"all,omitempty"`     // todos los de la versión, sin nombrarlos
	Viewed  *bool    `json:"viewed,omitempty"`  // sin mandarlo, se marcan; false los desmarca
	Version int      `json:"version,omitempty"` // la que se revisó; 0, la actual
}

func (a *API) writeViewed(w http.ResponseWriter, r *http.Request, c caller, p store.Project, pr proposals.Proposal, rev int) {
	files, version, err := a.prop.Props.ViewedFiles(r.Context(), p, pr, rev, c.actor.ID)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out := viewedFilesJSON{Number: pr.Number, Version: version, Total: len(files), Files: make([]viewedFileJSON, 0, len(files))}
	for _, f := range files {
		if f.Viewed {
			out.Viewed++
		}
		out.Files = append(out.Files, viewedFileJSON{Path: f.Path, Viewed: f.Viewed})
	}
	ok(w, out)
}

func (a *API) propViewedGet(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, pr, good := a.reviewerProp(w, r, c, false)
	if !good {
		return
	}
	rev := 0
	if raw := r.URL.Query().Get("version"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			failDetails(w, http.StatusBadRequest, "invalid_request", "version es el número de una versión.", versionRequired)
			return
		}
		rev = n
	}
	a.writeViewed(w, r, c, p, pr, rev)
}

func (a *API) propViewedPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		a.failProp(w, proposals.ErrNotFound)
		return
	}
	pr, err := a.prop.Props.Get(r.Context(), p, n)
	if err != nil {
		a.failProp(w, err)
		return
	}
	var in viewedFilesIn
	if !readJSON(w, r, &in) {
		return
	}
	viewed := in.Viewed == nil || *in.Viewed
	if err := a.prop.Props.MarkViewed(r.Context(), p, pr, in.Version, c.actor.ID, in.Paths, in.All, viewed); err != nil {
		a.failProp(w, err)
		return
	}
	a.writeViewed(w, r, c, p, pr, in.Version)
}
