package debajo

// Mirar debajo en un tronco que no es principal: el índice de rutas es solo el de principal, así que lo que tocó cada cambio
// se le pide a jig (`log` y `show`), de una ventana acotada desde @since.

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// TrunkWindow es cuántos cambios de otro tronco se miran en una pregunta: cada uno es un `show` de jig.
const TrunkWindow = 100

// jigReads es lo que se lee de jig (lo cumple *jigd.Client); el tronco va en el contexto (jigd.WithTrunk).
type jigReads interface {
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	Show(ctx context.Context, project string, tx uint64) (jigd.Show, error)
	AllChanges(ctx context.Context, project string, show jigd.Show) ([]jigd.Change, error)
}

// JigIndex es el Index de un tronco que no es principal; sirve para una pregunta.
type JigIndex struct {
	JD      jigReads
	Project string // el nombre en jig
	read    []store.TrunkIndex
}

// Upto es hasta dónde se mira una pregunta desde since con la punta en tip.
func Upto(since, tip uint64) uint64 {
	if tip > since+TrunkWindow {
		return since + TrunkWindow
	}
	return tip
}

// Clipped marca que la respuesta se quedó en x.Tip y la punta va en tip: hay que seguir desde x.Next.
func Clipped(x Under, tip uint64) Under {
	if x.Tip >= tip {
		return x
	}
	x.Tip, x.Incomplete = tip, true
	if slices.Index(Verdicts, x.Verdict) < slices.Index(Verdicts, "unknown") {
		x.Verdict = "unknown"
	}
	return x
}

func (j *JigIndex) TouchesSince(ctx context.Context, q store.TouchesSinceParams) ([]store.TouchesSinceRow, error) {
	if q.Upto <= q.Since {
		return nil, nil
	}
	res, err := j.JD.Log(ctx, j.Project, uint64(q.Since)+1, uint64(q.Upto), TrunkWindow)
	if err != nil {
		return nil, err
	}
	records := slices.Clone(res.Records)
	slices.SortFunc(records, func(a, b jigd.Record) int { return int(int64(a.Tx) - int64(b.Tx)) })
	var out []store.TouchesSinceRow
	for _, rec := range records {
		if int64(rec.Tx) <= q.Since || int64(rec.Tx) > q.Upto || len(out) >= int(q.Lim) {
			continue
		}
		show, err := j.JD.Show(ctx, j.Project, rec.Tx)
		if err != nil {
			return nil, err
		}
		changes, err := j.JD.AllChanges(ctx, j.Project, show)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(changes, func(a, b jigd.Change) int { return strings.Compare(a.Path, b.Path) })
		row := store.TrunkIndex{Tx: int64(rec.Tx), Kind: rec.IndexKind(), Agent: rec.Agent, Human: rec.Human, Motive: rec.ListedMotive(), Task: rec.Task}
		if rec.Kind.Of != nil {
			v := int64(*rec.Kind.Of)
			row.OfTx = &v
		}
		row.LandedAt.Time, row.LandedAt.Valid = rec.Time(), rec.TimeUnixMs > 0
		j.read = append(j.read, row)
		for _, c := range changes {
			if len(out) < int(q.Lim) && watched(c.Path, q.Files, q.Prefixes) {
				out = append(out, store.TouchesSinceRow{Tx: int64(rec.Tx), Path: c.Path, Op: c.Op})
			}
		}
	}
	return out, nil
}

// watched es la misma regla que la consulta TouchesSince: una ruta exacta o un prefijo.
func watched(path string, files, prefixes []string) bool {
	return slices.Contains(files, path) || slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(path, p) })
}

// CutPathTouchTxs: show y diff dan la lista entera, no hay cambios cortados.
func (j *JigIndex) CutPathTouchTxs(context.Context, uuid.UUID) ([]int64, error) { return nil, nil }

func (j *JigIndex) ListTrunkByTxs(_ context.Context, q store.ListTrunkByTxsParams) ([]store.TrunkIndex, error) {
	var out []store.TrunkIndex
	for _, r := range j.read {
		if slices.Contains(q.Column2, r.Tx) {
			out = append(out, r)
		}
	}
	return out, nil
}
