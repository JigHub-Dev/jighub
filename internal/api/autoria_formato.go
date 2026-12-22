package api

import (
	"net/http"

	"jighub/internal/blame"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// GET …/blame?skip_formatting=true: la autoría saltando los cambios de solo formato que lista el proyecto (internal/blame/skip.go;
// docs/diseno/AUTORIA-SIN-FORMATO.md). Es lo que la web enseña por defecto; aquí hay que pedirlo.

// skipFormatting reescribe los tramos de out. Si no hay nada en la lista que toque el archivo, lo deja como está. false: ya respondió.
func (a *API) skipFormatting(w http.ResponseWriter, r *http.Request, p store.Project, br jigd.BlameResult, out *blameJSON) bool {
	ignored, err := blame.ReadIgnored(r.Context(), a.t.JD, p.JigdProject, 0)
	if err != nil {
		a.failJD(w, err)
		return false
	}
	lineTx := make([]uint64, br.Lines)
	info := map[uint64]jigd.BlameRange{}
	var unknown jigd.BlameRange // lo que jig no atribuye a ningún cambio
	for _, rg := range br.Ranges {
		tx := uint64(0)
		if rg.Tx != nil {
			tx = *rg.Tx
			info[tx] = rg
		} else {
			unknown = rg
		}
		for l := max(rg.From, 1); l <= rg.To && l <= br.Lines; l++ {
			lineTx[l-1] = tx
		}
	}
	if len(blame.Touches(lineTx, ignored)) == 0 {
		return true
	}
	release, free := blame.SkipGate.Acquire(r.Context())
	if !free {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiados cálculos de autoría a la vez; reintenta en unos segundos.")
		return false
	}
	defer release()
	data, _, err := a.t.JD.ReadFile(r.Context(), p.JigdProject, br.Tx, br.Path, blame.MaxSkipFile)
	if err != nil {
		a.failJD(w, err)
		return false
	}
	res, err := blame.Skip(r.Context(), a.t.JD, p.JigdProject, blame.SkipInput{Path: br.Path, Renamed: br.RenamedFrom, Data: data, LineTx: lineTx, Ignored: ignored})
	if err != nil {
		a.failJD(w, err)
		return false
	}
	for tx, rg := range res.Info {
		if _, ok := info[tx]; !ok {
			info[tx] = rg
		}
	}
	out.Ranges = out.Ranges[:0]
	for from := 0; from < len(res.LineTx); {
		to := from
		for to+1 < len(res.LineTx) && res.LineTx[to+1] == res.LineTx[from] && res.Skipped[to+1] == res.Skipped[from] {
			to++
		}
		rg, ok := info[res.LineTx[from]]
		if !ok {
			rg = unknown
			rg.Tx = nil
		}
		j := blameRange(rg)
		j.From, j.To = from+1, to+1
		if s := res.Skipped[from]; s > 0 {
			j.Skipped = &s
		}
		out.Ranges = append(out.Ranges, j)
		from = to + 1
	}
	out.SkippedChanges = res.Txs
	return true
}
