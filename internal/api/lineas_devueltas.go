package api

// El final de una historia de líneas que acaba en una reversión: esas líneas no se escribieron ahí, volvieron. Como en la
// autoría por línea (autoria_movidas.go), se dice qué reversión las devolvió y se sigue por donde las escribió su autor.

import (
	"context"
	"log/slog"

	"jighub/internal/histlineas"
	"jighub/internal/store"
)

// Restored corrige res si el recorrido acabó «naciendo» en una reversión, para la API y para la web: el último paso deja de ser un
// nacimiento y, si se sigue a quien escribió esas líneas, res.Next dice desde dónde. Devuelve lo que la reversión deshizo; 0, no
// era el caso. held es la memoria que la petición ya apartó.
func (a *API) Restored(ctx context.Context, p store.Project, res *histlineas.Result, held int64) (undid uint64) {
	if len(res.Steps) == 0 {
		return 0
	}
	s := &res.Steps[len(res.Steps)-1]
	rec := s.Record
	if !s.Born || rec.IndexKind() != "revert" || rec.Kind.Of == nil {
		return 0
	}
	undid, s.Born = *rec.Kind.Of, false
	br, err := a.t.JD.Blame(ctx, p.JigdProject, s.Path, rec.Tx)
	if err != nil {
		slog.WarnContext(ctx, "api: sin autoría de las líneas devueltas", "proyecto", p.Slug, "error", err)
		return undid
	}
	lineTx := make([]uint64, br.Lines)
	for _, rg := range br.Ranges {
		for l := max(rg.From, 1); l <= rg.To && l <= br.Lines; l++ {
			if rg.Tx != nil {
				lineTx[l-1] = *rg.Tx
			}
		}
	}
	got, err := a.follow(ctx, p, br, lineTx, held)
	if err != nil || len(got.From) != len(lineTx) || s.From < 1 || s.To > len(lineTx) {
		if err != nil {
			slog.WarnContext(ctx, "api: no se pudieron seguir las líneas devueltas", "proyecto", p.Slug, "error", err)
		}
		return undid
	}
	first := s.From - 1
	from := got.From[first]
	if from.Undid == 0 || from.Line == 0 {
		return undid
	}
	// Solo lo seguido: líneas que vienen juntas del mismo sitio y del mismo cambio.
	n := 1
	for i := first + 1; i < s.To; i++ {
		o := got.From[i]
		if o.Undid == 0 || got.LineTx[i] != got.LineTx[first] || o.Path != from.Path || o.Line != from.Line+n {
			break
		}
		n++
	}
	path := from.Path
	if path == "" {
		path = s.Path
	}
	res.Stop = histlineas.StopMore
	res.Next = &histlineas.Point{Tx: got.LineTx[first], Path: path, From: from.Line, To: from.Line + n - 1}
	return undid
}
