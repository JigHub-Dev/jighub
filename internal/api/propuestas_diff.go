package api

import (
	"net/http"
	"strconv"

	"jighub/internal/campoerr"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// El diff entero de una propuesta, el mismo que la web da en «/propuestas/{n}.diff». Lo ve quien ve la propuesta. Con `since`,
// solo lo que cambió desde una versión anterior (o desde la última que revisó quien pregunta), para no releerlo todo.

type propDiffJSON struct {
	Number  int    `json:"number"`
	Version int    `json:"version"`
	BaseTx  uint64 `json:"base_tx"`
	Diff    string `json:"diff"`
	// Omitted son los archivos que cambian y cuyo contenido no va en `diff` (binarios o demasiado grandes).
	Omitted []string `json:"omitted,omitempty"`
	// Since, con `since`, es la versión desde la que se compara (igual a `version`: no cambió nada). Mixed son los archivos que el
	// tronco también cambió entre las dos: su diff trae líneas que no son de quien propone.
	Since int      `json:"since,omitempty"`
	Mixed []string `json:"mixed,omitempty"`
	// HiddenLines y SpaceOnly, con `ignore_space` (diff_espacios.go): las líneas ocultas y los archivos que van sin diff
	// porque solo cambiaron en espacios.
	HiddenLines int      `json:"hidden_lines,omitempty"`
	SpaceOnly   []string `json:"space_only,omitempty"`
}

func (a *API) propDiff(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	if wantsCells(r) { // celdas.go
		a.propCells(w, r, c, pr)
		return
	}
	trim, good := trimOf(w, r)
	if !good {
		return
	}
	if since := r.URL.Query().Get("since"); since != "" {
		a.propDiffSince(w, r, c, pr, since, trim)
		return
	}
	ctx, release, err := a.prop.Props.ReserveView(r.Context(), pr) // el mismo tope que verla
	if err != nil {
		a.failProp(w, err)
		return
	}
	r = hold(w, r, ctx, 0, release)
	cs, err := a.prop.Props.Changes(r.Context(), pr, 0)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los cambios de la propuesta.")
		return
	}
	body, hidden, spaceOnly, err := trim.patch(cs)
	if err != nil { // solo pasa si se borró la copia
		fail(w, http.StatusGone, "gone", err.Error())
		return
	}
	out := propDiffJSON{Number: pr.Number, Version: pr.Rev, BaseTx: pr.BaseTx, Diff: string(body), HiddenLines: hidden, SpaceOnly: spaceOnly}
	for _, ch := range cs {
		if ch.Binary || ch.NotCompared() {
			out.Omitted = append(out.Omitted, ch.Path)
		}
	}
	okDiff(w, out)
}

// sinceVersion es la versión que pide since: su número o «review», la última que revisó quien llama. what es lo que se le manda
// pedir sin since si no revisó ninguna.
func (a *API) sinceVersion(w http.ResponseWriter, r *http.Request, c caller, p store.Project, pr proposals.Proposal, since, what string) (int, bool) {
	from, err := strconv.Atoi(since)
	if since == "review" {
		seen, errSeen := a.prop.Props.LastReviewed(r.Context(), p, store.User{ID: c.actor.ID}, pr.Number)
		if errSeen != nil {
			a.failProp(w, errSeen)
			return 0, false
		}
		if from, err = seen[pr.Number].Line, nil; from == 0 {
			fail(w, http.StatusConflict, "no_review", "Todavía no has revisado ninguna versión de esta propuesta: pide "+what+" sin since.")
			return 0, false
		}
	}
	if err != nil || from < 1 || from > pr.Rev {
		failDetails(w, http.StatusBadRequest, "invalid_request", "since es «review» o el número de una versión, de 1 a "+strconv.Itoa(pr.Rev)+".",
			campoerr.Dato{Field: "since", Expected: "review o el número de una versión", Min: 1, Max: pr.Rev})
		return 0, false
	}
	return from, true
}

// propDiffSince compara la versión `since` con la actual. Como la web, pide identificarse: lee del tronco.
func (a *API) propDiffSince(w http.ResponseWriter, r *http.Request, c caller, pr proposals.Proposal, since string, trim diffTrim) {
	if c.actor.IsAnonymous() {
		w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
		fail(w, http.StatusUnauthorized, "unauthorized", "Comparar versiones de una propuesta necesita un token.")
		return
	}
	file := ""
	if raw := r.URL.Query().Get("path"); raw != "" {
		var good bool
		if file, good = cleanPath(raw); !good {
			fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
			return
		}
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	from, good := a.sinceVersion(w, r, c, p, pr, since, "el diff")
	if !good {
		return
	}
	out := propDiffJSON{Number: pr.Number, Version: pr.Rev, BaseTx: pr.BaseTx, Since: from}
	if from == pr.Rev {
		okDiff(w, out)
		return
	}
	ctx, release, err := a.prop.Props.ReserveCompare(r.Context(), pr, from)
	if err != nil {
		a.failProp(w, err)
		return
	}
	r = hold(w, r, ctx, 0, release)
	cmp, err := a.prop.Props.Compare(r.Context(), p, pr, from, file)
	if err != nil {
		a.failProp(w, err)
		return
	}
	if cmp.Why != "" {
		fail(w, http.StatusGone, "gone", cmp.Why)
		return
	}
	cs := make([]proposals.Change, 0, len(cmp.Files))
	for _, f := range cmp.Files {
		cs = append(cs, f.Change)
		if f.Binary || f.NotCompared() || f.Missing != "" {
			out.Omitted = append(out.Omitted, f.Path)
		}
		if f.Mixed {
			out.Mixed = append(out.Mixed, f.Path)
		}
	}
	body, hidden, spaceOnly, err := trim.patch(cs)
	if err != nil {
		fail(w, http.StatusGone, "gone", err.Error())
		return
	}
	out.Diff, out.HiddenLines, out.SpaceOnly = string(body), hidden, spaceOnly
	okDiff(w, out)
}
