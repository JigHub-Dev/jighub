package rutaperdida

// Otro tronco no tiene índice de rutas: se pregunta a `log` de jig, que solo filtra por archivo. De una carpeta no se sabe
// nada, ni hay parecidos.

import (
	"context"
	"strconv"

	"jighub/internal/jigd"
)

// inLog es Find leyendo el `log` del tronco; ruta no está en @tx.
func (src Source) inLog(ctx context.Context, ruta string, tx uint64) Found {
	var out Found
	before, err := src.Log(ctx, jigd.LogQuery{Path: ruta, To: tx, Limit: 1})
	if err != nil {
		return out
	}
	// Si no está y el último cambio que la tocó es anterior, ese la quitó.
	if len(before.Records) > 0 {
		out.RemovedIn = before.Records[0].Tx
		out.MovedTo = src.followLog(ctx, ruta, out.RemovedIn, tx)
		return out
	}
	after, err := src.Log(ctx, jigd.LogQuery{Path: ruta, Since: "@" + strconv.FormatUint(tx, 10), Limit: maxTouches})
	// Con más páginas, el más viejo de esta no es el primero.
	if err != nil || after.More || len(after.Records) == 0 {
		return out
	}
	if first := after.Records[len(after.Records)-1].Tx; first > tx {
		out.AddedIn = first
	}
	return out
}

// followLog es follow leyendo el `log`: adónde llevó at lo que había en ruta y dónde está en @tx; vacío si no se sabe.
func (src Source) followLog(ctx context.Context, ruta string, at, tx uint64) string {
	to := src.moved(ctx, ruta, at)
	for range maxHops {
		if to == "" {
			return ""
		}
		last, err := src.Log(ctx, jigd.LogQuery{Path: to, To: tx, Limit: 1})
		if err != nil || len(last.Records) == 0 {
			return ""
		}
		n := last.Records[0].Tx
		if n == at {
			return to
		}
		// Se tocó después: hay que ver si ese cambio la dejó ahí.
		d, err := src.Diff(ctx, n)
		if err != nil {
			return ""
		}
		next, here := "", false
		for _, f := range d.Files {
			switch {
			case f.Op == "rename" && f.OldPath == to:
				next = f.Path
			case f.Path == to && f.Op != "delete":
				here = true
			}
		}
		if here {
			return to
		}
		to, at = next, n
	}
	return ""
}
