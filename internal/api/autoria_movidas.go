package api

import (
	"bytes"
	"net/http"
	"strings"

	"jighub/internal/histlineas"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// GET …/blame?follow_moves=true: las líneas que un cambio movió tal cual pasan a quien las escribió (internal/histlineas/movidas.go),
// como enseña la web. Se puede combinar con skip_formatting, que va primero.

// followMovedLines reescribe los tramos de out. Si nada se movió, lo deja como está. false: ya respondió.
func (a *API) followMovedLines(w http.ResponseWriter, r *http.Request, p store.Project, br jigd.BlameResult, out *blameJSON) bool {
	release, free := histlineas.MoveGate.Acquire(r.Context())
	if !free {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiados cálculos de autoría a la vez; reintenta en unos segundos.")
		return false
	}
	defer release()
	data, _, err := a.t.JD.ReadFile(r.Context(), p.JigdProject, br.Tx, br.Path, histlineas.MaxFile)
	if err != nil {
		a.failJD(w, err)
		return false
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return true
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	lineTx := make([]uint64, len(lines))
	was := make([]blameRangeJSON, len(lines))
	for _, rg := range out.Ranges {
		for l := max(rg.From, 1); l <= rg.To && l <= len(lines); l++ {
			was[l-1] = rg
			if rg.Tx != nil {
				lineTx[l-1] = *rg.Tx
			}
		}
	}
	res, err := histlineas.FollowMoves(r.Context(), histlineas.Saved(r.Context(), a.d.Q, a.t.JD, p), p.JigdProject, histlineas.MoveInput{Path: br.Path, Renamed: br.RenamedFrom, Lines: lines, LineTx: lineTx})
	if err != nil {
		a.failJD(w, err)
		return false
	}
	if !res.Any() {
		return true
	}
	out.Ranges = out.Ranges[:0]
	for i := range lines {
		j := was[i]
		if o := res.From[i]; o.By > 0 {
			j = blameRange(res.Info[res.LineTx[i]])
			by := o.By
			j.Skipped, j.MovedIn, j.MovedFrom = was[i].Skipped, &by, o.Path
		}
		if n := len(out.Ranges); n > 0 && sameRange(out.Ranges[n-1], j) {
			out.Ranges[n-1].To = i + 1
			continue
		}
		j.From, j.To = i+1, i+1
		out.Ranges = append(out.Ranges, j)
	}
	return true
}

// sameRange dice si dos líneas seguidas van en el mismo tramo.
func sameRange(a, b blameRangeJSON) bool {
	same := func(x, y *uint64) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return same(a.Tx, b.Tx) && same(a.Skipped, b.Skipped) && same(a.MovedIn, b.MovedIn) && a.MovedFrom == b.MovedFrom
}
