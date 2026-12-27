package trunks

// ¿Está un @N de principal en un tronco? Chain.In es la única respuesta: la usan «dónde está», «qué le falta», el diálogo de llevar
// y la página del cambio. Chain.At es la misma en un corte `@N` del tronco: la usan las versiones cortadas en él.
//
// El estado es el que resulta de lo que le pasó allí, en orden: cada injerto que lo trae (también el de su reversión, el de la
// reversión de esta y volver a llevarlo con --again), cada reversión hecha en ese tronco y, si no le pasó nada, lo que tenía al nacer
// el tronco del que salió. Cuenta también lo que llega en cadena por otro tronco. A jig no se le pregunta por cambio: lo que hace
// falta sale de `trunks` (List) y de las reversiones de cada tronco por el que pasó, que se leen una vez por tronco.
//
// Ante la duda no está: dar por llevado un arreglo que no está deja una versión sin él.

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Presence dice qué es un @N de principal en un tronco.
type Presence struct {
	As uint64 // el @K de ese tronco con el que se le llevó
	// BornFrom es el @N del que nació el tronco cuando ya lo incluía; BornTrunk, el tronco de ese @N si no es principal.
	BornFrom  uint64
	BornTrunk string
	CameFrom  bool // llegó a principal desde ese tronco
	// Undone: se le llevó como As y hoy no lo tiene. jig solo lo repite con `graft --again`.
	Undone bool
}

// Has dice si el tronco lo tiene hoy.
func (p Presence) Has() bool { return !p.Undone && (p.As > 0 || p.BornFrom > 0 || p.CameFrom) }

// Reverts da las reversiones hechas en un tronco: por cada @N revertido, los @N que lo revirtieron.
type Reverts func(ctx context.Context, trunk string) (map[uint64][]uint64, error)

// span son los @N de un tronco que llegaron juntos a principal.
type span struct{ lo, hi uint64 }

type spot struct {
	trunk string
	tx    uint64
}

// trace es por dónde pasa un cambio: los @K de cada tronco a los que llega por injertos y reversiones.
type trace struct {
	seed   map[spot]bool   // donde se escribió
	from   map[spot][]spot // los injertos que llegan a cada @K
	undoes map[spot]spot   // lo que revierte cada reversión
	txs    map[string][]uint64
	effect map[spot]int // 1 lo pone, -1 lo quita, 0 nada
}

// state es un tronco después de aplicarle un trace.
type state struct {
	has, came bool
	as        uint64
}

// Chain sigue los injertos de unos troncos. No es para varias goroutines a la vez.
type Chain struct {
	byName map[string]Trunk
	out    map[string][]Graft         // por tronco de origen
	came   map[uint64]map[string]span // por @N de principal: los troncos desde los que llegó
	// skip son los troncos cortos de propuesta de los que no sale nada más: suele haber miles y no cambian ninguna respuesta.
	skip    map[string]bool
	reverts Reverts
	read    map[string]map[uint64][]uint64
	traces  map[uint64][]*trace
	err     error
}

// NewChain prepara el seguimiento sobre los troncos que da List. reverts nil es que no hay reversiones que mirar.
func NewChain(ts []Trunk, reverts Reverts) *Chain {
	c := &Chain{byName: map[string]Trunk{}, out: map[string][]Graft{}, came: map[uint64]map[string]span{}, skip: map[string]bool{},
		reverts: reverts, read: map[string]map[uint64][]uint64{}, traces: map[uint64][]*trace{}}
	parents := map[string]bool{}
	for _, t := range ts {
		c.byName[t.Name] = t
		c.out[t.Name] = t.GraftsOut
		parents[t.OriginTrunk] = true
		for _, g := range t.GraftsOut {
			if t.Name == Principal || g.ToTrunk != Principal {
				continue
			}
			from := c.came[g.ToTx]
			if from == nil {
				from = map[string]span{}
				c.came[g.ToTx] = from
			}
			sp, to := from[t.Name], max(g.FromTo, g.FromTx)
			if sp.lo == 0 || g.FromTx < sp.lo {
				sp.lo = g.FromTx
			}
			sp.hi = max(sp.hi, to)
			from[t.Name] = sp
		}
	}
	for _, t := range ts {
		feeds := slices.ContainsFunc(t.GraftsOut, func(g Graft) bool { return g.ToTrunk != Principal })
		c.skip[t.Name] = ProposalOf(t.Name) > 0 && !parents[t.Name] && !feeds
	}
	return c
}

// In dice qué es hoy el @N tx de principal en el tronco name.
func (c *Chain) In(ctx context.Context, name string, tx uint64) (Presence, error) {
	return c.At(ctx, name, math.MaxUint64, tx)
}

// At dice qué era el @N tx de principal en el tronco name hasta su @cut incluido: lo que se le llevó o revirtió después no cuenta.
// name puede ser principal.
func (c *Chain) At(ctx context.Context, name string, cut, tx uint64) (Presence, error) {
	traces, err := c.tracesOf(ctx, tx)
	if err != nil {
		return Presence{}, err
	}
	has, had, came, as := true, true, false, uint64(0)
	for _, t := range traces {
		st := c.state(t, name, cut, 0)
		has, had, came, as = has && st.has, had && st.as > 0, came || st.came, max(as, st.as)
	}
	switch {
	case !has && had:
		return Presence{As: as, Undone: true}, nil
	case !has:
		return Presence{}, nil
	case as > 0:
		return Presence{As: as}, nil
	case came:
		return Presence{CameFrom: true}, nil
	}
	t := c.byName[name]
	p := Presence{BornFrom: t.OriginTx}
	if t.OriginTrunk != Principal {
		p.BornTrunk = t.OriginTrunk
	}
	return p, nil
}

// Where dice, por nombre, qué troncos (sin contar principal) tienen hoy el @N tx de principal y cómo les llegó.
func (c *Chain) Where(ctx context.Context, tx uint64) (map[string]Presence, error) {
	out := map[string]Presence{}
	for name := range c.byName {
		if name == Principal || c.skip[name] {
			continue
		}
		p, err := c.In(ctx, name, tx)
		if err != nil {
			return nil, err
		}
		if p.Has() {
			out[name] = p
		}
	}
	return out, nil
}

// tracesOf sigue una vez cada cambio. Casi siempre es un solo recorrido; si llegó a principal desde un tronco con varios cambios
// juntos, hay uno por cada cambio que seguía en pie dentro del tramo, y está donde estén todos.
func (c *Chain) tracesOf(ctx context.Context, tx uint64) ([]*trace, error) {
	if ts, ok := c.traces[tx]; ok {
		return ts, c.err
	}
	var parts []spot
	for _, name := range slices.Sorted(maps.Keys(c.came[tx])) {
		sp := c.came[tx][name]
		switch {
		case c.skip[name]:
		case sp.lo == sp.hi:
			parts = append(parts, spot{name, sp.lo})
		default:
			revs, err := c.revertsOf(ctx, name)
			if err != nil {
				return nil, err
			}
			parts = append(parts, standing(name, sp, revs)...)
		}
	}
	if len(parts) == 0 {
		parts = []spot{{Principal, tx}}
	}
	var out []*trace
	for _, p := range parts {
		t, err := c.follow(ctx, spot{Principal, tx}, p)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	c.traces[tx] = out
	return out, nil
}

// standing son los cambios de un tramo que seguían en pie al final de él: un cambio y su reversión dentro del tramo se anulan.
func standing(name string, sp span, revs map[uint64][]uint64) []spot {
	dead, reverts := map[uint64]bool{}, map[uint64]bool{}
	for x := sp.hi; x >= sp.lo && x > 0; x-- {
		for _, r := range revs[x] {
			if r <= sp.hi {
				reverts[r] = true
				dead[x] = dead[x] || !dead[r]
			}
		}
	}
	var out []spot
	for x := sp.lo; x <= sp.hi; x++ {
		if !dead[x] && !reverts[x] {
			out = append(out, spot{name, x})
		}
	}
	return out
}

// follow recorre, desde donde está escrito el cambio, los injertos que se lo llevan y las reversiones de cada tronco.
func (c *Chain) follow(ctx context.Context, seeds ...spot) (*trace, error) {
	t := &trace{seed: map[spot]bool{}, from: map[spot][]spot{}, undoes: map[spot]spot{}, txs: map[string][]uint64{}, effect: map[spot]int{}}
	seen := map[spot]bool{}
	var queue []spot
	visit := func(s spot) {
		if !seen[s] {
			seen[s] = true
			queue = append(queue, s)
			t.txs[s.trunk] = append(t.txs[s.trunk], s.tx)
		}
	}
	for _, s := range seeds {
		t.seed[s] = true
		visit(s)
	}
	for i := 0; i < len(queue); i++ {
		s := queue[i]
		if !c.skip[s.trunk] {
			revs, err := c.revertsOf(ctx, s.trunk)
			if err != nil {
				return nil, err
			}
			for _, r := range revs[s.tx] {
				if r > s.tx {
					t.undoes[spot{s.trunk, r}] = s
					visit(spot{s.trunk, r})
				}
			}
		}
		for _, g := range c.out[s.trunk] {
			if g.FromTx <= s.tx && s.tx <= max(g.FromTo, g.FromTx) {
				to := spot{g.ToTrunk, g.ToTx}
				t.from[to] = append(t.from[to], s)
				visit(to)
			}
		}
	}
	for _, txs := range t.txs {
		slices.Sort(txs)
	}
	for _, src := range t.from { // un injerto de varios cambios aplica los suyos en su orden
		slices.SortFunc(src, func(a, b spot) int { return cmp.Or(cmp.Compare(a.trunk, b.trunk), cmp.Compare(a.tx, b.tx)) })
	}
	return t, nil
}

// effect dice qué hace un @K con el cambio. Solo mira lo anterior a él, así que la recursión acaba.
func (c *Chain) effect(t *trace, s spot) int {
	if t.seed[s] {
		return 1
	}
	if e, ok := t.effect[s]; ok {
		return e
	}
	t.effect[s] = 0 // corta un ciclo, que con lo que da jig no puede haber
	e := 0
	for _, f := range t.from[s] {
		// Lo que entra en un tronco que ya lo tenía no lo lleva en su diferencia: desde ahí no se sigue.
		if x := c.effect(t, f); x < 0 || x > 0 && !c.state(t, f.trunk, f.tx-1, 0).has {
			e = x
		}
	}
	if of, ok := t.undoes[s]; ok {
		switch x := c.effect(t, of); {
		case x > 0:
			e = -1
		case x < 0 && c.state(t, of.trunk, of.tx-1, 0).has: // revertir una reversión lo devuelve, si quitó algo
			e = 1
		}
	}
	t.effect[s] = e
	return e
}

// state es el tronco name hasta su @upTo: lo que tenía al nacer y lo que le pasó después, en orden.
func (c *Chain) state(t *trace, name string, upTo uint64, depth int) state {
	var st state
	if x := c.byName[name]; x.OriginTrunk != "" && depth < len(c.byName) {
		st.has = c.state(t, x.OriginTrunk, x.OriginTx, depth+1).has
	}
	for _, k := range t.txs[name] {
		if k > upTo {
			break
		}
		s := spot{name, k}
		e := c.effect(t, s)
		if e > 0 && !st.has {
			switch {
			case t.seed[s]:
				st.came, st.as = true, 0
			case len(t.from[s]) > 0:
				st.came, st.as = false, k
			}
		}
		if e != 0 {
			st.has = e > 0
		}
	}
	return st
}

// revertsOf lee una vez las reversiones de un tronco. El primer fallo se queda: no se vuelve a preguntar por cada cambio.
func (c *Chain) revertsOf(ctx context.Context, name string) (map[uint64][]uint64, error) {
	if c.err != nil {
		return nil, c.err
	}
	if revs, ok := c.read[name]; ok || c.reverts == nil {
		return revs, nil
	}
	revs, err := c.reverts(ctx, name)
	if err != nil {
		c.err = err
		return nil, err
	}
	c.read[name] = revs
	return revs, nil
}

// FromPrincipal es el @N de principal en que la línea de un tronco se separó de él: el suyo, o el de aquel del que nació. false
// si no viene de principal.
func FromPrincipal(ts []Trunk, name string) (uint64, bool) {
	byName := make(map[string]Trunk, len(ts))
	for _, t := range ts {
		byName[t.Name] = t
	}
	for range ts {
		t, ok := byName[name]
		switch {
		case !ok || t.Principal || t.OriginTrunk == "":
			return 0, false
		case t.OriginTrunk == Principal:
			return t.OriginTx, true
		}
		name = t.OriginTrunk
	}
	return 0, false
}

// revertPages son las páginas de reversiones que se leen como mucho de un tronco (1000 en cada una).
const revertPages = 50

// FromInfos son los troncos que da jigd con lo justo para Chain: de dónde nacieron y los injertos que salieron de cada uno.
func FromInfos(list []jigd.TrunkInfo) []Trunk {
	out := make([]Trunk, 0, len(list))
	for _, t := range list {
		x := Trunk{Name: t.Name, Principal: t.Name == Principal}
		if t.Origin != nil {
			x.OriginTrunk, x.OriginTx = t.Origin.Trunk, t.Origin.Tx
		}
		for _, g := range t.GraftedChanges {
			x.GraftsOut = append(x.GraftsOut, newGraft(t.Name, g.From, g.To, g.Trunk, g.Tx, g.Exact, g.Squash))
		}
		out = append(out, x)
	}
	return out
}

// AddGrafts suma a cada tronco de origen los injertos que dice la ficha de un cambio (GraftsOfShow): la lista de `trunks` puede
// haberse leído antes. Un injerto repetido no cambia lo que contesta Chain.
func AddGrafts(ts []Trunk, gs []Graft) {
	for _, g := range gs {
		for i := range ts {
			if ts[i].Name == g.FromTrunk {
				ts[i].GraftsOut = append(slices.Clip(ts[i].GraftsOut), g)
			}
		}
	}
}

// Chain prepara el seguimiento de injertos sobre los troncos que dio List.
func (s *Service) Chain(p store.Project, ts []Trunk) *Chain {
	lq, ok := s.jig.(logReader)
	if !ok { // *jigd.Client siempre lo cumple
		return NewChain(ts, nil)
	}
	return NewChain(ts, ProjectReverts(lq, s.q, p))
}

// undoReader da lo deshecho con propuestas «Deshacer #N» (store.Querier lo cumple).
type undoReader interface {
	RevertsFrom(ctx context.Context, arg store.RevertsFromParams) ([]store.RevertsFromRow, error)
}

// ProjectReverts son las reversiones de LogReverts y, en principal, también las propuestas de deshacer unidas, que jig guarda
// como un cambio cualquiera y solo sabe el índice (RevertsFrom).
func ProjectReverts(lq logReader, q undoReader, p store.Project) Reverts {
	log := LogReverts(lq, p.JigdProject)
	return func(ctx context.Context, trunk string) (map[uint64][]uint64, error) {
		out, err := log(ctx, trunk)
		if err != nil || trunk != Principal {
			return out, err
		}
		rows, err := q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: 1})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.OfTx == nil {
				continue
			}
			of, tx := uint64(*r.OfTx), uint64(r.Tx)
			if !slices.Contains(out[of], tx) { // las de jig ya vienen del log
				out[of] = append(out[of], tx)
			}
		}
		return out, nil
	}
}

type logReader interface {
	LogQuery(ctx context.Context, project string, q jigd.LogQuery) (jigd.LogPage, error)
}

// LogReverts lee del `log` de jigd las reversiones de un tronco del proyecto.
func LogReverts(lq logReader, project string) Reverts {
	return func(ctx context.Context, trunk string) (map[uint64][]uint64, error) {
		ctx = jigd.WithTrunk(ctx, trunk)
		out := map[uint64][]uint64{}
		q := jigd.LogQuery{Kind: "revert", Limit: 1000}
		for range revertPages {
			page, err := lq.LogQuery(ctx, project, q)
			if err != nil {
				return nil, err
			}
			for _, r := range page.Records {
				if r.Kind.Type == "revert" && r.Kind.Of != nil {
					out[*r.Kind.Of] = append(out[*r.Kind.Of], r.Tx)
				}
			}
			if !page.More || page.NextBefore == nil {
				return out, nil
			}
			if q.Before > 0 && *page.NextBefore >= q.Before {
				return nil, errors.New("troncos: las reversiones de " + trunk + " quedaron incompletas: la historia no avanza de página") // idioma: no: registro
			}
			q.Before = *page.NextBefore
		}
		return nil, errors.New("troncos: demasiadas reversiones para seguir los injertos de " + trunk) // idioma: no: registro
	}
}
