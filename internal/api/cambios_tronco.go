package api

// La historia de un tronco de versión: `GET …/changes?trunk=`. El índice de jighub es solo de `principal`, así que aquí se
// pregunta a jig. Etiquetas, comentarios y revisión cuelgan de los @N de principal y no salen.

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/campoerr"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// principalOnly son los filtros que hablan de lo que jighub guarda sobre los @N de principal.
var principalOnly = []string{"label", "review", "missing_in", "area", "paths"}

func (a *API) trunkChanges(w http.ResponseWriter, r *http.Request, org store.Organization, p store.Project, limit int, before uint64) {
	q := r.URL.Query()
	trunk := jigd.TrunkOf(r.Context())
	for _, k := range principalOnly {
		if q.Get(k) != "" {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", k+" solo vale en principal.",
				campoerr.Dato{Field: k, Expected: "nada fuera de principal"})
			return
		}
	}
	path, good := cleanPath(q.Get("path"))
	if !good {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	if path != "" { // jig no filtra el historial por carpeta: mejor decirlo que contestar vacío
		if _, err := a.t.JD.Tree(r.Context(), p.JigdProject, 0, path); err == nil {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "En un tronco de versión path tiene que ser un archivo: por carpeta solo se filtra en principal.",
				campoerr.Dato{Field: "path", Expected: "un archivo"})
			return
		}
	}
	lq := jigd.LogQuery{Path: path, Agent: q.Get("agent"), Human: q.Get("human"), Kind: q.Get("kind"),
		Since: dayBound(q.Get("since"), false), Until: dayBound(q.Get("until"), true), Before: before, Limit: limit}
	task := strings.ToLower(strings.TrimSpace(q.Get("task")))
	if task != "" { // jig entrega la página y la tarea se cruza aquí
		lq.Limit = jigLogPage
	}
	rows, resume, err := a.trunkByJig(r.Context(), p, lq, nil)
	if err != nil {
		a.failJD(w, err)
		return
	}
	if task != "" {
		rows = slices.DeleteFunc(rows, func(rec store.TrunkIndex) bool { return !strings.Contains(strings.ToLower(rec.Task), task) })
	}
	if len(rows) > limit {
		rows, resume = rows[:limit], rows[limit-1].Tx
	}
	pg := Page[changeJSON]{Data: []changeJSON{}}
	base := a.base(org, p)
	slug := strings.ReplaceAll(trunk, "/", "~")
	for _, rec := range rows {
		j := a.changeView(base, rec)
		j.URL = base + "/comparar/" + slug + "@" + strconv.FormatInt(max(rec.Tx, 1)-1, 10) + ".." + strconv.FormatInt(rec.Tx, 10)
		pg.Data = append(pg.Data, j)
	}
	a.markDeclared(r.Context(), p, pg.Data)
	a.signChanges(r.Context(), p.ID, pg.Data)
	if resume > 0 {
		enc := encodeCursor(strconv.FormatInt(resume, 10))
		pg.NextCursor = &enc
		setNextLink(w, r, enc)
	}
	ok(w, pg)
}
