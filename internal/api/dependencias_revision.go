package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/deps/lockfile"
	"jighub/internal/rls"
)

// GET …/dependencies/review: qué cambian una propuesta, un @N o un tramo (since..change) en las dependencias
// (internal/deps/review.go). Los paquetes los
// ve quien lee el código; los fallos que llegan o se arreglan, quien puede entrar cambios, como los avisos.

type depFaultJSON struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // critical | high | medium | low, o vacío sin clasificar
	Summary  string `json:"summary"`
	FixedIn  string `json:"fixed_in"`
	Version  string `json:"version"` // la versión que lo tiene
	URL      string `json:"url"`
}

type depBumpJSON struct {
	Path      string         `json:"path"`
	Ecosystem string         `json:"ecosystem"`
	Name      string         `json:"name"`
	From      []string       `json:"from"` // versiones que se van; vacío, el paquete es nuevo
	To        []string       `json:"to"`   // versiones que llegan; vacío, se quita
	Added     []depFaultJSON `json:"added"`
	Fixed     []depFaultJSON `json:"fixed"`
}

type depReviewJSON struct {
	Change   uint64        `json:"change,omitempty"`
	Since    uint64        `json:"since,omitempty"` // con change: desde ese @N, sin incluirlo
	Proposal int           `json:"proposal,omitempty"`
	Version  int           `json:"version,omitempty"` // de la propuesta
	Files    []string      `json:"files"`
	Changes  []depBumpJSON `json:"changes"`
	Faults   bool          `json:"faults"`  // se miraron fallos: falso si no puedes ver los avisos
	Unread   []string      `json:"unread"`  // archivos que no se leyeron, o solo en parte
	NoBase   []string      `json:"no_base"` // ecosistemas sin una base de fallos de menos de 48 h
	Omitted  int           `json:"omitted,omitempty"`
}

func depFaults(list []deps.Fault) []depFaultJSON {
	out := []depFaultJSON{}
	for _, f := range list {
		out = append(out, depFaultJSON{ID: f.ID, Severity: f.Severity, Summary: f.Summary, FixedIn: f.FixedIn, Version: f.Version, URL: f.URL})
	}
	return out
}

func (a *API) depsReview(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depsProject(w, r, c, authz.ProjectRead)
	if !good {
		return
	}
	q := r.URL.Query()
	var change uint64
	var number int
	if raw := strings.TrimPrefix(q.Get("change"), "@"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 63)
		if err != nil || n == 0 {
			fail(w, http.StatusBadRequest, "invalid_request", "change es un número de cambio (12 o @12).")
			return
		}
		change = n
	}
	var since uint64
	if raw := strings.TrimPrefix(q.Get("since"), "@"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 63)
		if err != nil || n == 0 || change == 0 || n >= change {
			fail(w, http.StatusBadRequest, "invalid_request", "since es un @N anterior a change.")
			return
		}
		since = n
	}
	if raw := q.Get("proposal"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "invalid_request", "proposal es el número de una propuesta.")
			return
		}
		number = n
	}
	if (change == 0) == (number == 0) {
		fail(w, http.StatusBadRequest, "invalid_request", "Di change o proposal, uno solo.")
		return
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	ctx := rls.WithOrg(r.Context(), p.OrgID)
	out := depReviewJSON{Change: change, Since: since, Proposal: number, Faults: a.can(ctx, c, authz.ProjectLand, p)}
	var sides []deps.ReviewSide
	var omitted int
	if number > 0 {
		if a.prop.Props == nil {
			fail(w, http.StatusNotFound, "not_found", "Esa propuesta no existe.")
			return
		}
		pr, err := a.prop.Props.Get(ctx, p, number)
		if err != nil {
			a.failProp(w, err)
			return
		}
		out.Version = pr.Rev
		_, list, left, err := a.prop.Props.Sides(ctx, p, pr, lockfile.Recognizes, deps.MaxReviewFiles, deps.MaxReviewBytes, deps.MaxReviewTotal)
		if err != nil {
			a.failProp(w, err)
			return
		}
		omitted = left
		for _, x := range list {
			sides = append(sides, deps.ReviewSide{Path: x.Path, Before: x.Before, After: x.After})
		}
	} else {
		if a.t.JD == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Las dependencias no están disponibles en este servidor.")
			return
		}
		var err error
		sides, omitted, err = a.t.Deps.ChangeSides(ctx, a.t.JD, p, since, change)
		if errors.Is(err, deps.ErrNoChange) {
			fail(w, http.StatusNotFound, "not_found", "Ese @N no está en el índice del proyecto.")
			return
		}
		if err != nil {
			failDeps(w, err)
			return
		}
	}
	res, err := a.t.Deps.Review(ctx, sides, out.Faults)
	if err != nil {
		failDeps(w, err)
		return
	}
	out.Files, out.Unread, out.NoBase, out.Omitted = depList(res.Files), depList(res.Unread), depList(res.NoBase), res.Omitted+omitted
	out.Changes = []depBumpJSON{}
	for _, b := range res.Changes {
		out.Changes = append(out.Changes, depBumpJSON{Path: b.Path, Ecosystem: b.Ecosystem, Name: b.Name, From: depList(b.From), To: depList(b.To),
			Added: depFaults(b.Added), Fixed: depFaults(b.Fixed)})
	}
	okDiff(w, out)
}
