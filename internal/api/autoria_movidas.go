package api

import (
	"context"
	"errors"
	"log/slog"

	"jighub/internal/histlineas"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// GET …/blame da el mismo autor que la web: las líneas que un cambio movió tal cual pasan a quien las escribió, y las que
// devolvió una reversión, a quien las había escrito antes de lo revertido (internal/histlineas). Va después de skip_formatting.

// maxFollowed es lo que puede ocupar en memoria lo seguido que se guarda, para la API y para la web.
const maxFollowed = 32 << 20

// Followed es donde se guarda lo seguido: la web usa el mismo, así cada versión se calcula una vez.
func (a *API) Followed() *histlineas.Results { return a.followed }

// followLines reescribe los tramos de out; si nada se movió ni volvió, los deja como están. Quien llama ya comprobó que se puede
// leer el proyecto, en esta petición. Como en la web, lo que no se pueda seguir queda como lo dio jig y out.Partial lo dice.
func (a *API) followLines(ctx context.Context, p store.Project, br jigd.BlameResult, out *blameJSON) {
	lineTx := make([]uint64, br.Lines)
	was := make([]blameRangeJSON, br.Lines)
	for _, rg := range out.Ranges {
		for l := max(rg.From, 1); l <= rg.To && l <= br.Lines; l++ {
			was[l-1] = rg
			if rg.Tx != nil {
				lineTx[l-1] = *rg.Tx
			}
		}
	}
	res, err := a.follow(ctx, p, br, lineTx, readMemory)
	if err != nil || len(res.LineTx) != len(lineTx) {
		if err != nil && !errors.Is(err, histlineas.ErrBusy) {
			slog.WarnContext(ctx, "api: no se pudo seguir la autoría", "proyecto", p.Slug, "error", err)
		}
		out.Partial = true
		return
	}
	out.Partial = res.Cut
	if !res.Any() {
		return
	}
	out.Ranges = out.Ranges[:0]
	for i := range lineTx {
		j := was[i]
		if o := res.From[i]; o.By > 0 {
			j = blameRange(res.Info[res.LineTx[i]])
			by, undid := o.By, o.Undid
			j.Skipped = was[i].Skipped
			if undid > 0 {
				j.RestoredIn, j.RevertedChange = &by, &undid
			} else {
				j.MovedIn, j.MovedFrom = &by, o.Path
			}
		}
		if n := len(out.Ranges); n > 0 && sameRange(out.Ranges[n-1], j) {
			out.Ranges[n-1].To = i + 1
			continue
		}
		j.From, j.To = i+1, i+1
		out.Ranges = append(out.Ranges, j)
	}
}

// follow sigue lo movido y lo devuelto de una autoría; lineTx es el cambio que jig da a cada línea y held, la memoria que la
// petición ya apartó.
func (a *API) follow(ctx context.Context, p store.Project, br jigd.BlameResult, lineTx []uint64, held int64) (histlineas.MoveResult, error) {
	v := histlineas.Version{Path: br.Path, Tx: br.Tx, Renamed: br.RenamedFrom, LineTx: lineTx}
	if jigd.TrunkOf(ctx) != "" {
		v.Times = make([]int64, len(br.Ranges))
		for i, rg := range br.Ranges {
			v.Times[i] = rg.TimeUnixMs
		}
	}
	return a.followed.Follow(ctx, a.d.Q, a.t.JD, p, v, func(cctx context.Context) ([]byte, func(), error) {
		// La petición ya apartó lo suyo; lo que falta para seguir, sin esperar con eso en la mano.
		free, ok := tope.Heavy.TryLend(histlineas.MoveMemory - held)
		if !ok {
			return nil, nil, histlineas.ErrBusy
		}
		data, _, err := a.t.JD.ReadFile(cctx, p.JigdProject, br.Tx, br.Path, histlineas.MaxFile)
		return data, free, err
	}, nil)
}

// sameRange dice si dos líneas seguidas van en el mismo tramo.
func sameRange(a, b blameRangeJSON) bool {
	same := func(x, y *uint64) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return same(a.Tx, b.Tx) && same(a.Skipped, b.Skipped) && same(a.MovedIn, b.MovedIn) && a.MovedFrom == b.MovedFrom &&
		same(a.RestoredIn, b.RestoredIn)
}
