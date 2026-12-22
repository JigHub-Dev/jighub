package symbols

import (
	"bytes"
	"context"
	"log/slog"
	"path"
	"slices"
	"time"

	"jighub/internal/blame"
	"jighub/internal/store"
)

// El «por qué» de una definición: el cambio más reciente que escribió alguna de sus líneas, con su agente y su motivo. Sale de
// la autoría por línea de jig y del índice del tronco al mirarlo; no se guarda nada propio.

const (
	// PreciseWhy son las candidatas de las que se mira la autoría línea a línea; del resto se da el último cambio del archivo.
	PreciseWhy = 6
	whyBudget  = 5 * time.Second
)

// Change es un cambio del tronco contado en lo que importa al leer código.
type Change struct {
	Tx     uint64
	Agent  string
	Human  string
	Motive string
	At     time.Time
	// WholeFile: no se miró (o no se pudo mirar) la definición en concreto; es el último cambio del archivo entero.
	WholeFile bool
}

// Why devuelve, en el orden de defs, el último cambio de cada definición (nil si el índice del tronco no lo tiene).
func (s *Service) Why(ctx context.Context, p store.Project, defs []Def) []*Change {
	out := make([]*Change, len(defs))
	if len(defs) == 0 {
		return out
	}
	bctx, cancel := context.WithTimeout(ctx, whyBudget)
	defer cancel()
	svc := &blame.Service{Q: s.Q, JD: s.JD}
	type src struct {
		path string
		tx   uint64
	}
	texts := map[src][]byte{}
	txs := make([]uint64, len(defs))
	whole := make([]bool, len(defs))
	for i, d := range defs {
		txs[i], whole[i] = d.Tx, true
		if i >= PreciseWhy || bctx.Err() != nil {
			continue
		}
		k := src{d.Path, d.Tx}
		data, seen := texts[k]
		if !seen {
			var err error
			if data, _, err = s.JD.ReadFile(bctx, p.JigdProject, d.Tx, d.Path, MaxBytes); err != nil {
				continue
			}
			texts[k] = data
		}
		if bytes.Count(data, []byte("\n")) > blame.MaxLines { // sin autoría, como en la vista de archivo
			continue
		}
		res, ok, err := svc.Cached(bctx, p, d.Path, d.Tx)
		if err == nil && !ok {
			res, err = svc.Compute(bctx, p, d.Path, d.Tx)
		}
		if err != nil || len(res.LineTx) < d.Line || d.Line < 1 {
			continue
		}
		end := min(max(Extent(d.Lang, data, d.Line), d.Line), len(res.LineTx))
		txs[i], whole[i] = slices.Max(res.LineTx[d.Line-1:end]), false
	}
	recs, err := s.Changes(ctx, p, txs)
	if err != nil {
		slog.WarnContext(ctx, "símbolos: no se pudo leer el cambio de las definiciones", "error", err)
		return out
	}
	for i, tx := range txs {
		if c, ok := recs[tx]; ok {
			c.WholeFile = whole[i]
			out[i] = &c
		}
	}
	return out
}

// changesBudget es el plazo propio de Changes: es una consulta corta, y sin ella lo ya calculado no se puede enseñar aunque
// el plazo de quien llama se haya gastado.
const changesBudget = 3 * time.Second

// Changes lee del índice del tronco las fichas de varios @N a la vez.
func (s *Service) Changes(ctx context.Context, p store.Project, txs []uint64) (map[uint64]Change, error) {
	out := map[uint64]Change{}
	var ids []int64
	seen := map[uint64]bool{}
	for _, tx := range txs {
		if !seen[tx] {
			seen[tx] = true
			ids = append(ids, int64(tx))
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), changesBudget)
	defer cancel()
	rows, err := s.Q.GetTrunkRecords(cctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: ids})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		c := Change{Tx: uint64(r.Tx), Agent: r.Agent, Motive: r.Motive, At: r.LandedAt.Time}
		if r.Human != nil {
			c.Human = *r.Human
		}
		out[c.Tx] = c
	}
	return out, nil
}

// family junta los lenguajes que se llaman entre sí: un nombre de un `.tsx` puede estar definido en un `.js`.
func family(lang string) string {
	switch lang {
	case TypeScript, JavaScript:
		return JavaScript
	case C, Cpp:
		return C
	case Templ, Go:
		return Go
	case Java, Kotlin:
		return Java
	}
	return lang
}

// Rank ordena las candidatas por cercanía a quien pregunta (`from`, la ruta del archivo que se mira; puede ir vacía): el
// mismo archivo, la misma carpeta y lenguaje, el mismo lenguaje y el resto. No quita ninguna: ordenar no es elegir.
func Rank(defs []Def, from string) {
	if from == "" {
		return
	}
	lang, dir := family(LangOf(from)), path.Dir(from)
	score := func(d Def) int {
		same := family(d.Lang) == lang
		switch {
		case d.Path == from:
			return 0
		case same && path.Dir(d.Path) == dir:
			return 1
		case same:
			return 2
		}
		return 3
	}
	slices.SortStableFunc(defs, func(a, b Def) int { return score(a) - score(b) })
}
