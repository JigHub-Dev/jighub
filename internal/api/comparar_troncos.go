package api

// `GET …/compare?from=&from_trunk=&to=&to_trunk=`: el diff neto entre un punto de un tronco y uno de otro, que es como se
// comparan dos versiones cortadas en troncos distintos. jig lo da con un rango entre troncos (`principal@70..v1@12`). Con
// `stat=true` van además los cambios de cada línea desde su punto común, y `…/compare/patch` acepta los mismos parámetros.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/campoerr"
	"jighub/internal/jigd"
	"jighub/internal/trunks"
	"jighub/internal/udiff"
)

// statRows es el máximo de filas que jig da en un `diff` con stat.
const statRows = 10_000

// crossChanges es cuántos cambios de cada línea lista la comparación entre troncos.
const crossChanges = 100

// crossNames dice que no si algún nombre de tronco no vale.
func crossNames(w http.ResponseWriter, names ...string) bool {
	for i, t := range names {
		if t != trunks.Principal && trunks.ValidTrunkName(t) != nil {
			failDetails(w, http.StatusBadRequest, "invalid_request", "Ese nombre de tronco no vale.",
				campoerr.Dato{Field: []string{"from", "to"}[min(i, 1)], Expected: "principal o el nombre de un tronco del proyecto"})
			return false
		}
	}
	return true
}

// crossHistory son los cambios intermedios de una comparación entre troncos.
func (a *API) crossHistory(ctx context.Context, project string, from, to trunks.Point) (*trunks.Divergence, error) {
	list, err := a.t.JD.Trunks(jigd.WithTrunk(ctx, ""), project)
	if err != nil {
		return nil, err
	}
	return trunks.Diverge(ctx, a.t.JD, project, trunks.FromInfos(list.Trunks), from, to, crossChanges)
}

// compareSides lee de qué tronco es cada lado: `from_trunk` y `to_trunk`, y el que falte, `trunk` (o principal).
func compareSides(r *http.Request) (from, to string) {
	side := func(k string) string {
		v := strings.TrimSpace(r.URL.Query().Get(k))
		if v == "" {
			v = strings.TrimSpace(r.URL.Query().Get("trunk"))
		}
		if v == "" {
			v = trunks.Principal
		}
		return v
	}
	return side("from_trunk"), side("to_trunk")
}

// crossSpec es el rango entre troncos como lo entiende jig, con el nombre de los dos (también `principal`).
func crossSpec(fromTrunk string, from uint64, toTrunk string, to uint64) string {
	return fromTrunk + "@" + strconv.FormatUint(from, 10) + ".." + toTrunk + "@" + strconv.FormatUint(to, 10)
}

// compareAcross responde el diff entre dos troncos distintos. Entre ellos no hay orden de @N: valen en cualquiera.
func (a *API) compareAcross(w http.ResponseWriter, r *http.Request, c caller, fromTrunk string, from uint64, toTrunk string, to uint64) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !crossNames(w, fromTrunk, toTrunk) {
		return
	}
	if wantsCells(r) {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Por celdas solo se compara dentro de un mismo tronco.")
		return
	}
	stat := r.URL.Query().Get("stat") == "true"
	rel, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	weight := int64(diffMemory)
	if stat {
		weight = listMemory
	}
	trim, good := trimOf(w, r)
	if !good {
		return
	}
	if r, good = a.heavy(w, r, weight); !good {
		return
	}
	ctx, spec := jigd.WithTrunk(r.Context(), ""), crossSpec(fromTrunk, from, toTrunk, to)
	var d jigd.Diff
	var err error
	if stat {
		d, err = a.t.JD.StatHead(ctx, p.JigdProject, spec, "", statRows)
		if err == nil && len(d.Files) < d.Matching { // hay más archivos que filas: entera, por páginas
			d, err = a.t.JD.DiffAll(ctx, p.JigdProject, spec)
		}
	} else {
		d, err = a.t.JD.DiffAll(ctx, p.JigdProject, spec)
	}
	if err != nil {
		a.failJD(w, err)
		return
	}
	if !stat && !a.more(w, diffPeak(d), weight) {
		return
	}
	if rel != "" { // los totales, los de lo que queda
		d.Files, d.Added, d.Removed = udiff.Under(d.Files, rel), 0, 0
	}
	out := diffView(d, stat)
	trim.apply(&out)
	out.From, out.To, out.FromTrunk, out.ToTrunk = from, to, fromTrunk, toTrunk
	if stat {
		out.History, err = a.crossHistory(ctx, p.JigdProject, trunks.Point{Trunk: fromTrunk, Tx: from}, trunks.Point{Trunk: toTrunk, Tx: to})
		if err != nil {
			a.failJD(w, err)
			return
		}
	}
	immutable(w, p) // ningún @N cambia, en ningún tronco
	okDiff(w, out)
}
