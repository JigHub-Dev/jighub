package codesearch

// agente: y -agente: en un tronco que no es principal. El índice de cambios de jighub es de principal, así que quién hizo cada
// @N se pregunta a jig, una historia por búsqueda y con topes.

import (
	"context"
	"errors"

	"jighub/internal/jigd"
)

const (
	trunkAuthorPage  = 500
	trunkAuthorPages = 20 // hasta 10 000 cambios del tronco
)

// logReader es lo de jig que hace falta para saber quién hizo cada cambio.
type logReader interface {
	LogQuery(ctx context.Context, project string, q jigd.LogQuery) (jigd.LogPage, error)
}

// ByAuthorInTrunk deja los archivos cuyo último cambio cumple agente: y -agente: en el tronco de ctx (jigd.WithTrunk), hasta
// @to. unknown cuenta los que no se pudieron comprobar porque su cambio queda más atrás de lo que se lee.
func ByAuthorInTrunk(ctx context.Context, jd TreeReader, project string, to uint64, filt Filters, files []File) (kept []File, unknown int, err error) {
	history, ok := jd.(logReader)
	if !ok {
		return nil, 0, errors.New("codesearch: este lector de jig no da la historia del tronco") // idioma: no
	}
	wanted := map[uint64]bool{}
	for _, f := range files {
		if f.LastTx > 0 {
			wanted[f.LastTx] = true
		}
	}
	agents := map[uint64]string{}
	before := uint64(0)
	for range trunkAuthorPages {
		if len(wanted) == 0 {
			break
		}
		res, err := history.LogQuery(ctx, project, jigd.LogQuery{To: to, Before: before, Limit: trunkAuthorPage})
		if err != nil {
			return nil, 0, err
		}
		for _, r := range res.Records {
			if wanted[r.Tx] {
				agents[r.Tx] = r.Agent
				delete(wanted, r.Tx)
			}
		}
		// Sin avance, lo que falta queda en unknown.
		if !res.More || res.NextBefore == nil || before > 0 && *res.NextBefore >= before {
			break
		}
		before = *res.NextBefore
	}
	kept = files[:0:0]
	for _, f := range files {
		switch agent, known := agents[f.LastTx]; {
		case known && filt.AuthorOK(agent):
			kept = append(kept, f)
		case !known && f.LastTx > 0:
			unknown++
		}
	}
	return kept, unknown, nil
}
