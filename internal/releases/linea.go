package releases

// Una versión sale de `principal` o del tronco de una versión (v1.0.1 desde `v1`). Su @N es el de ese tronco, y «lo que trae» se
// cuenta a lo largo de su línea: desde la versión anterior, bajando por el tronco del que nació hasta `principal`. Lo que llegó a un
// tronco de versión injertado (`jig graft principal@N`) se cuenta como el @N de principal que es, con sus propuestas, sus issues y
// sus etiquetas; lo que solo existe en el tronco, con su número allí.

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/autoria"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// MaxTrunkChanges es cuántos cambios de un tronco de versión, los más nuevos, se leen para contar lo que trae.
const MaxTrunkChanges = 500

// history es lo que hace falta de jig para cortar desde un tronco que no es principal: su historia no está en el índice de
// jighub. *jigd.Client lo cumple.
type history interface {
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	Show(ctx context.Context, project string, tx uint64) (jigd.Show, error)
}

// maxGraftSources es cuántos orígenes de cambios de troncos de versión se recuerdan.
const maxGraftSources = 20000

type graftKey struct {
	project uuid.UUID
	trunk   string
	tx      uint64
	atMs    int64 // cuándo entró: un @K de un proyecto de jig rehecho es otro cambio
}

// graftSources recuerda entre peticiones de dónde entró cada @K de un tronco de versión (nil: no es un injerto). Queda escrito al
// entrar y no cambia, y preguntarlo a jig es un `show` por cambio.
type graftSources struct {
	mu   sync.Mutex
	from map[graftKey]*jigd.GraftFrom
}

// graftedFrom es el origen del @tx de un tronco. atMs en 0 (no se sabe cuándo entró) lo pregunta siempre.
func (s *Service) graftedFrom(ctx context.Context, h history, p store.Project, trunk string, tx uint64, atMs int64) (*jigd.GraftFrom, error) {
	k := graftKey{p.ID, trunk, tx, atMs}
	s.sources.mu.Lock()
	g, known := s.sources.from[k]
	s.sources.mu.Unlock()
	if known {
		return g, nil
	}
	show, err := h.Show(ctx, p.JigdProject, tx)
	if err != nil {
		return nil, err
	}
	g = show.ServerSaw.GraftedFrom
	if atMs > 0 {
		s.sources.mu.Lock()
		defer s.sources.mu.Unlock()
		if s.sources.from == nil || len(s.sources.from) >= maxGraftSources {
			s.sources.from = map[graftKey]*jigd.GraftFrom{}
		}
		s.sources.from[k] = g
	}
	return g, nil
}

// TrunkName es el tronco de una versión dicho siempre con nombre.
func TrunkName(t string) string {
	if t = strings.TrimSpace(t); t == "" {
		return trunks.Principal
	}
	return t
}

// OnPrincipal dice si la versión se cortó en `principal`.
func (r Release) OnPrincipal() bool { return TrunkName(r.Trunk) == trunks.Principal }

// Position es el @N de principal hasta el que la versión lo lleva entero: su @N, o aquel del que nació su tronco.
func (r Release) Position() uint64 {
	if r.OnPrincipal() {
		return r.Tx
	}
	return r.BaseTx
}

// Ref es el @N de la versión como se escribe: `@12` en principal y `v1@3` en otro tronco.
func (r Release) Ref() string { return TxRef(r.Trunk, r.Tx) }

// TxRef escribe un @N de un tronco.
func TxRef(trunk string, tx uint64) string { return jigd.Ref(trunk, tx) }

// level es un tramo de la línea de una versión: en ese tronco, lo de hasta upper.
type level struct {
	trunk string
	upper uint64
}

// birth es el último @N de un tronco que no es un cambio suyo: el @1 de un tronco de versión es su nacimiento.
func (l level) birth() uint64 {
	if l.trunk == trunks.Principal {
		return 0
	}
	return 1
}

// line es la línea de una versión, del tronco donde se corta hacia `principal`, que es siempre el último.
type line []level

// base es el @N de principal del que nace la línea (0 si la versión se corta en principal).
func (l line) base() uint64 {
	if len(l) < 2 {
		return 0
	}
	return l[len(l)-1].upper
}

// lineOf lee la línea de @tx del tronco. tx 0 es la punta del tronco, que en principal la da quien llama (tip). Con check, el @N
// pedido tiene que existir.
func (s *Service) lineOf(ctx context.Context, p store.Project, trunk string, tx, tip uint64, check bool) (line, error) {
	trunk = TrunkName(trunk)
	if trunk == trunks.Principal {
		if tx == 0 {
			tx = tip
		}
		if check && (tx < 1 || tx > tip) {
			return nil, badEntregaA(campoerr.Dato{Field: "tx", Min: 1, Max: int(tip)}, func(ctx context.Context) string { return textos.EntregaDReleaseTx.T(ctx, tip) })
		}
		return line{{trunk: trunk, upper: tx}}, nil
	}
	if trunks.ProposalOf(trunk) > 0 {
		return nil, badEntregaA(campoerr.Dato{Field: "trunk", Expected: "principal o el tronco de una versión"}, func(ctx context.Context) string { return textos.EntregaDReleaseProposalTrunk.T(ctx, trunk) }) // idioma: no, el dato esperado va a la API
	}
	if s.trunks == nil {
		return nil, ErrNoTrunks
	}
	all, err := s.trunks.Infos(ctx, p)
	if err != nil {
		return nil, err
	}
	var out line
	for name, at := trunk, tx; ; {
		if name == trunks.Principal {
			return append(out, level{trunk: name, upper: at}), nil
		}
		t, ok := all[name]
		if !ok || t.Origin == nil || len(out) >= len(all)+1 {
			return nil, badEntregaA(campoerr.Dato{Field: "trunk", Expected: "principal o el tronco de una versión"}, func(ctx context.Context) string { return textos.EntregaDReleaseNoTrunk.T(ctx, name) }) // idioma: no, el dato esperado va a la API
		}
		if len(out) == 0 {
			if at == 0 {
				at = t.Tip
			}
			if check && (at < 1 || at > t.Tip) {
				return nil, badEntregaA(campoerr.Dato{Field: "tx", Min: 1, Max: int(t.Tip)}, func(ctx context.Context) string { return textos.EntregaDReleaseTrunkTx.T(ctx, name, name, t.Tip) })
			}
		}
		out = append(out, level{trunk: name, upper: at})
		name, at = TrunkName(t.Origin.Trunk), t.Origin.Tx
	}
}

// previous es la versión publicada anterior de una línea: la más cercana en su tronco, después en aquel del que nació, y si no, la
// que llega más lejos en principal (también una cortada en otro tronco de versión). nil si es la primera.
func (s *Service) previous(ctx context.Context, p store.Project, l line) (*Release, error) {
	for i, lv := range l {
		before := lv.upper
		if i > 0 {
			before++ // del tronco del que se nació cuenta también la versión cortada justo en ese @N
		}
		var row store.Release
		var err error
		if lv.trunk == trunks.Principal {
			row, err = s.q.PreviousReleaseAt(ctx, store.PreviousReleaseAtParams{ProjectID: p.ID, Before: int64(before)})
		} else {
			row, err = s.q.PreviousRelease(ctx, store.PreviousReleaseParams{ProjectID: p.ID, Trunk: lv.trunk, Tx: int64(before)})
		}
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rel := fromRow(row)
		return &rel, nil
	}
	return nil, nil
}

// segment es lo de un tronco entre from (excluido) y to (incluido).
type segment struct {
	trunk    string
	from, to uint64
}

// span es lo que trae una versión desde otra anterior.
type span struct {
	segments []segment // del tronco de la versión hacia principal
	prev     *Release  // la versión desde la que se cuenta; nil: desde el principio
	// shipped es la versión anterior cuando salió de otra línea: los @N de principal que ella lleva ya salieron.
	shipped *Release
}

// spanFrom es lo que hay en la línea desde prev (nil: desde el principio). ok es false si prev no es anterior.
func spanFrom(l line, prev *Release) (sp span, ok bool) {
	sp.prev = prev
	for i, lv := range l {
		if prev != nil && TrunkName(prev.Trunk) == lv.trunk {
			if prev.Tx > lv.upper || (i == 0 && prev.Tx == lv.upper) {
				return span{}, false
			}
			sp.segments = append(sp.segments, segment{trunk: lv.trunk, from: prev.Tx, to: lv.upper})
			return sp, true
		}
		sp.segments = append(sp.segments, segment{trunk: lv.trunk, from: lv.birth(), to: lv.upper})
	}
	if prev == nil {
		return sp, true
	}
	// Salió de una línea hermana: comparten principal hasta donde nació aquella.
	last := &sp.segments[len(sp.segments)-1]
	if prev.OnPrincipal() || prev.BaseTx > last.to {
		return span{}, false
	}
	last.from, sp.shipped = prev.BaseTx, prev
	return sp, true
}

// trunkRef es un cambio que solo existe en un tronco de versión.
type trunkRef struct {
	trunk string
	tx    uint64
}

// changes son los registros de un span, del más nuevo al más viejo. Los de principal llevan su @N; los que solo existen en un
// tronco de versión, un número negativo cuyo sitio dice own.
type changes struct {
	rows      []store.TrunkIndex
	own       map[int64]trunkRef
	shipped   map[int64]bool   // lo que una reversión del rango deshace y ya había salido
	had       func(int64) bool // dice si ese @N ya había salido antes del rango
	truncated bool
	// Lo que un tronco de versión tiene que ver con principal: los @N que se le llevaron en el tramo, los que revirtió en él (con
	// quién) y los injertos que dijeron las fichas. hadErr es el primer fallo de had.
	brought map[int64]bool
	dropped map[int64]trunkRef
	grafts  []trunks.Graft
	hadErr  error
}

func (c *changes) ownID(trunk string, tx uint64) int64 {
	ref := trunkRef{trunk, tx}
	for id, r := range c.own {
		if r == ref {
			return id
		}
	}
	return c.newID(ref)
}

func (c *changes) newID(ref trunkRef) int64 {
	id := -int64(len(c.own) + 1)
	c.own[id] = ref
	return id
}

// declaredKind: lo subido con jig (desde otro jig o desde git) se guarda como `import`, pero en una versión es un cambio o una
// reversión.
func declaredKind(r store.TrunkIndex) store.TrunkIndex {
	if r.DeclaredAt.Valid || r.Kind == "import" && r.Task == jigd.UploadTask {
		r.Kind = "land"
		if r.OfTx != nil {
			r.Kind = "revert"
		}
	}
	return r
}

// gather lee los registros de un span.
func (s *Service) gather(ctx context.Context, p store.Project, sp span) (changes, error) {
	c := changes{own: map[int64]trunkRef{}, shipped: map[int64]bool{}, brought: map[int64]bool{}, dropped: map[int64]trunkRef{}}
	seen := map[int64]bool{}
	add := func(r store.TrunkIndex) {
		if !seen[r.Tx] {
			seen[r.Tx] = true
			c.rows = append(c.rows, declaredKind(r))
		}
	}
	// El seguimiento de injertos se arma una vez y solo si hay un tronco de versión de por medio.
	var chain *trunks.Chain
	has := func(trunk string, cut uint64, tx int64) (bool, error) {
		if chain == nil {
			var err error
			if chain, err = s.chainNow(ctx, p, c.grafts...); err != nil {
				return false, err
			}
		}
		in, err := chain.At(ctx, TrunkName(trunk), cut, uint64(tx))
		return in.Has(), err
	}
	// floor: lo de ese @N o anterior ya había salido; ownFloor lo mismo en cada tronco de versión.
	var floor uint64
	ownFloor := map[string]uint64{}
	for _, seg := range sp.segments {
		if seg.trunk == trunks.Principal {
			floor = seg.from
			if seg.to <= seg.from {
				continue
			}
			rows, err := s.q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(seg.from + 1), Tx_2: int64(seg.to)})
			if err != nil {
				return c, err
			}
			for _, r := range rows {
				if sp.shipped != nil {
					out, err := has(sp.shipped.Trunk, sp.shipped.Tx, r.Tx)
					if err != nil {
						return c, err
					}
					if out {
						continue
					}
				}
				add(r)
			}
			continue
		}
		ownFloor[seg.trunk] = seg.from
		if err := s.trunkRows(ctx, p, seg, &c, add); err != nil {
			return c, err
		}
	}
	own := c.own
	c.had = func(of int64) bool {
		if ref, mine := own[of]; mine {
			return ref.tx <= ownFloor[ref.trunk]
		}
		if of <= 0 {
			return false
		}
		// De una anterior cortada en un tronco no vale el número: pudo revertirlo, o llevárselo después de nacer.
		if sp.prev != nil && !sp.prev.OnPrincipal() {
			out, err := has(sp.prev.Trunk, sp.prev.Tx, of)
			if err != nil && c.hadErr == nil {
				c.hadErr = err
			}
			return out
		}
		return uint64(of) <= floor
	}
	// Lo que se llevó a la línea o se revirtió en ella está o no según el corte, no según el orden en que se leyó.
	if len(sp.segments) > 0 && sp.segments[0].trunk != trunks.Principal {
		to := sp.segments[0]
		maybe := maps.Clone(c.brought)
		for tx := range c.dropped {
			maybe[tx] = true
		}
		out := map[int64]bool{} // los que dejan de contarse
		var undone []store.TrunkIndex
		for _, tx := range slices.Sorted(maps.Keys(maybe)) {
			in, err := has(to.trunk, to.to, tx)
			if err != nil {
				return c, err
			}
			had := c.had(tx)
			ref, dropped := c.dropped[tx]
			switch {
			case in:
				out[tx] = had
			case dropped:
				out[tx] = had
				undone = append(undone, store.TrunkIndex{ProjectID: p.ID, Tx: c.newID(ref), Kind: "revert", OfTx: &tx})
			default:
				out[tx] = true
			}
		}
		c.rows = append(undone, slices.DeleteFunc(c.rows, func(r store.TrunkIndex) bool { return out[r.Tx] })...)
	}
	for _, r := range c.rows {
		if r.Kind == "revert" && r.OfTx != nil {
			c.shipped[*r.OfTx] = c.had(*r.OfTx)
		}
	}
	// Lo unido desde una propuesta se cuenta a quien la propuso. Lo de un tronco de versión lleva un número negativo.
	autoria.Firmar(ctx, s.q, p.ID, c.rows, func(r *store.TrunkIndex) uint64 { return uint64(max(r.Tx, 0)) },
		func(r *store.TrunkIndex, f autoria.Firma) { r.Agent = f.Autor })
	return c, c.hadErr
}

// trunkRows añade los cambios de un tramo de un tronco de versión.
func (s *Service) trunkRows(ctx context.Context, p store.Project, seg segment, c *changes, add func(store.TrunkIndex)) error {
	if seg.to <= seg.from {
		return nil
	}
	h, ok := s.jig.(history)
	if !ok {
		return textos.EntregaAConTexto(fail("%s", textos.EntregaDReleaseOnlyMain.En(idioma.ES)), textos.EntregaDReleaseOnlyMain)
	}
	from := seg.from + 1
	if seg.to-seg.from > MaxTrunkChanges {
		from, c.truncated = seg.to-MaxTrunkChanges+1, true
	}
	tctx := jigd.WithTrunk(ctx, seg.trunk)
	log, err := h.Log(tctx, p.JigdProject, from, seg.to, MaxTrunkChanges)
	if err != nil {
		return err
	}
	recs := slices.Clone(log.Records)
	slices.SortFunc(recs, func(a, b jigd.Record) int { return int(int64(a.Tx) - int64(b.Tx)) })
	// fromPrincipal son los registros de principal que trajo el @K del tronco; vacío si no es un injerto de principal (o el
	// índice va atrasado: entonces se cuenta como un cambio del tronco).
	fromPrincipal := func(tx uint64, atMs int64) ([]store.TrunkIndex, error) {
		g, err := s.graftedFrom(tctx, h, p, seg.trunk, tx, atMs)
		if err != nil {
			return nil, err
		}
		if g == nil || TrunkName(g.Trunk) != trunks.Principal {
			return nil, nil
		}
		into, _ := trunks.GraftsOfShow(seg.trunk, tx, jigd.Show{ServerSaw: jigd.ServerSaw{GraftedFrom: g}})
		c.grafts = append(c.grafts, into...)
		return s.q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(g.From), Tx_2: int64(max(g.From, g.To))})
	}
	// Del más viejo al más nuevo: una reversión necesita saber qué trajo lo que revierte.
	carried := map[uint64][]store.TrunkIndex{} // @K que lleva o revierte algo de principal
	dropped := map[int64]trunkRef{}
	var rows []store.TrunkIndex
	for _, rec := range recs {
		if rec.Tx < from || rec.Tx > seg.to {
			continue
		}
		kind := rec.IndexKind()
		if kind == "land" || rec.Kind.Of != nil {
			got, err := fromPrincipal(rec.Tx, rec.TimeUnixMs)
			if err != nil {
				return err
			}
			if len(got) > 0 {
				carried[rec.Tx] = got
				for _, r := range got {
					c.brought[r.Tx] = true
				}
				rows = append(rows, got...)
				continue
			}
		}
		if of := rec.Kind.Of; of != nil {
			got, known := carried[*of]
			if !known && *of < from && *of > 1 {
				if got, err = fromPrincipal(*of, 0); err != nil {
					return err
				}
			}
			if len(got) > 0 {
				carried[rec.Tx] = got
				for _, r := range got {
					dropped[r.Tx] = trunkRef{seg.trunk, rec.Tx}
				}
				continue
			}
		}
		row := store.TrunkIndex{
			ProjectID: p.ID, Tx: c.ownID(seg.trunk, rec.Tx), Kind: kind, Agent: rec.Agent, Human: rec.Human, Motive: rec.Motive, Task: rec.Task,
			LandedAt: pgtype.Timestamptz{Time: rec.Time(), Valid: rec.TimeUnixMs > 0},
		}
		if rec.Kind.Of != nil {
			of := c.ownID(seg.trunk, *rec.Kind.Of)
			row.OfTx = &of
		}
		rows = append(rows, row)
	}
	for _, r := range slices.Backward(rows) {
		add(r)
	}
	for tx, ref := range dropped { // manda el tramo más cercano al corte, que se lee antes
		if _, ok := c.dropped[tx]; !ok {
			c.dropped[tx] = ref
		}
	}
	return nil
}

// trunkTime es cuándo entró el @N de una versión cortada en otro tronco: la fecha fija de sus archivos.
func (s *Service) trunkTime(ctx context.Context, p store.Project, rel Release) (time.Time, error) {
	h, ok := s.jig.(history)
	if !ok {
		return time.Time{}, errors.New("versiones: este jig no lee la historia de otro tronco") // idioma: no, error interno
	}
	log, err := h.Log(jigd.WithTrunk(ctx, rel.Trunk), p.JigdProject, rel.Tx, rel.Tx, 1)
	if err != nil {
		return time.Time{}, err
	}
	if len(log.Records) == 0 || log.Records[0].TimeUnixMs <= 0 {
		return time.Unix(0, 0).UTC(), nil
	}
	return log.Records[0].Time().UTC().Truncate(time.Second), nil
}

// SummaryBetween es lo que trae `to` desde `from`, que puede ser de otro tronco si es de la misma línea.
func (s *Service) SummaryBetween(ctx context.Context, p store.Project, cp conv.Project, from, to Release) (Summary, error) {
	if from.OnPrincipal() && to.OnPrincipal() {
		return s.Summarize(ctx, p, cp, from.Tx, to.Tx)
	}
	l, err := s.lineOf(ctx, p, to.Trunk, to.Tx, to.Tx, false)
	if err != nil {
		return Summary{}, err
	}
	sp, ok := spanFrom(l, &from)
	if !ok {
		return Summary{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaDReleaseOtherLines.T(ctx, from.Tag, to.Tag) })
	}
	return s.summarize(ctx, p, cp, sp, from.Tx, to.Tx)
}
