package issues

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// El mapa de dependencias: qué issue abierto espera a cuál, ordenado por pasos. Paso 1 es lo que se puede empezar ya; cada
// paso siguiente espera a algo del anterior. De un hito entran sus issues, todo lo que hay que cerrar antes (esté o no en el
// hito) y lo que esperan directamente a ellas. Entran las dependencias con otros proyectos de la organización (cross.go), y lo
// que haya que cerrar antes en ellos, solo por lo que quien mira puede leer: de lo demás no queda nodo, flecha ni recuento.

const (
	// MaxMapEdges es cuántas dependencias abiertas se miran.
	MaxMapEdges = 2000
	// maxMapRounds es cuántos pasos hacia atrás se siguen por otros proyectos.
	maxMapRounds = 32
)

// MapRef nombra un issue del mapa. Project es el slug de su proyecto, vacío si es el del mapa.
type MapRef struct {
	Project string
	Number  int
}

// String es `#7`, o `otro#7` si es de otro proyecto.
func (r MapRef) String() string { return r.Project + "#" + strconv.Itoa(r.Number) }

func compareRefs(a, b MapRef) int {
	return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Number, b.Number))
}

// MapNode es un issue del mapa.
type MapNode struct {
	MapRef
	Title    string
	Step     int      // desde 1
	In       bool     // es del hito pedido (falso en el mapa del proyecto)
	WaitsFor []MapRef // los abiertos que lo bloquean
	Unblocks []MapRef // los del mapa que bloquea
}

// DepMap es el mapa, por pasos. More dice que hay más dependencias de las que se miran y el mapa está incompleto.
type DepMap struct {
	Steps [][]MapNode
	More  bool
}

// Nodes son los issues del mapa, por paso, proyecto y número.
func (m DepMap) Nodes() []MapNode { return slices.Concat(m.Steps...) }

type mapEdge struct {
	blocker, blocked           MapRef
	blockerTitle, blockedTitle string
	blockerIn, blockedIn       bool
}

// DepMap devuelve el mapa del proyecto o, con milestone, el de ese hito. Quien mira va en ctx (conv.WithReadable).
func (s *Service) DepMap(ctx context.Context, p conv.Project, milestone *uuid.UUID) (DepMap, error) {
	rows, err := s.q.ListOpenBlockEdges(ctx, store.ListOpenBlockEdgesParams{ProjectID: p.ID, MilestoneID: milestone})
	if err != nil {
		return DepMap{}, err
	}
	edges := make([]mapEdge, len(rows))
	for k, r := range rows {
		edges[k] = mapEdge{blocker: MapRef{Number: int(r.BlockerNumber)}, blocked: MapRef{Number: int(r.BlockedNumber)},
			blockerTitle: r.BlockerTitle, blockedTitle: r.BlockedTitle, blockerIn: r.BlockerIn, blockedIn: r.BlockedIn}
	}
	away, cut, err := s.crossMapEdges(ctx, p, milestone)
	if err != nil {
		return DepMap{}, err
	}
	edges = append(edges, away...)
	if len(edges) > MaxMapEdges {
		edges, cut = edges[:MaxMapEdges], true
	}
	out := buildMap(edges, milestone != nil)
	out.More = cut
	return out, nil
}

// crossMapEdges son las dependencias abiertas que salen del proyecto y las que hay por detrás en los otros. Cada issue de fuera se
// mira una sola vez, así que un ciclo se corta solo. cut dice que se dejó de mirar por los topes.
func (s *Service) crossMapEdges(ctx context.Context, p conv.Project, milestone *uuid.UUID) (edges []mapEdge, cut bool, err error) {
	readable, err := s.crossReadable(ctx, []uuid.UUID{p.ID})
	if err != nil || len(readable) == 0 {
		return nil, false, err
	}
	readable = append(readable, p.ID)
	name := func(project uuid.UUID, slug string, number int32) MapRef {
		if project == p.ID {
			slug = ""
		}
		return MapRef{Project: slug, Number: int(number)}
	}
	seen := map[uuid.UUID]bool{}
	var next []uuid.UUID
	visit := func(id, project uuid.UUID) {
		if project != p.ID && !seen[id] { // lo del proyecto ya está entero en las otras dos consultas
			seen[id] = true
			next = append(next, id)
		}
	}
	rows, err := s.q.CrossMapEdges(ctx, store.CrossMapEdgesParams{ProjectID: p.ID, Readable: readable, MilestoneID: milestone})
	if err != nil {
		return nil, false, err
	}
	for _, r := range rows {
		edges = append(edges, mapEdge{blocker: name(r.BlockerProject, r.BlockerSlug, r.BlockerNumber), blocked: name(r.BlockedProject, r.BlockedSlug, r.BlockedNumber),
			blockerTitle: r.BlockerTitle, blockedTitle: r.BlockedTitle, blockerIn: r.BlockerIn, blockedIn: r.BlockedIn})
		visit(r.BlockerID, r.BlockerProject)
		visit(r.BlockedID, r.BlockedProject)
	}
	for round := 0; len(next) > 0 && round < maxMapRounds && len(edges) <= MaxMapEdges; round++ {
		level := next
		next = nil
		peers, err := s.q.BlockerProjects(ctx, store.BlockerProjectsParams{BlockedIds: level, OrgID: p.OrgID})
		if err != nil {
			return nil, false, err
		}
		for _, id := range peers {
			if !slices.Contains(readable, id) && conv.CanRead(ctx, p.ID, id) {
				readable = append(readable, id)
			}
		}
		up, err := s.q.UpstreamBlockEdges(ctx, store.UpstreamBlockEdgesParams{BlockedIds: level, Readable: readable})
		if err != nil {
			return nil, false, err
		}
		for _, r := range up {
			edges = append(edges, mapEdge{blocker: name(r.BlockerProject, r.BlockerSlug, r.BlockerNumber), blocked: name(r.BlockedProject, r.BlockedSlug, r.BlockedNumber),
				blockerTitle: r.BlockerTitle, blockedTitle: r.BlockedTitle})
			visit(r.BlockerID, r.BlockerProject)
		}
	}
	return edges, len(next) > 0, nil
}

func buildMap(edges []mapEdge, scoped bool) DepMap {
	nodes := map[MapRef]*MapNode{}
	above := map[MapRef][]MapRef{} // bloqueado → quienes lo bloquean
	node := func(n MapRef, title string, in bool) {
		if _, ok := nodes[n]; !ok {
			nodes[n] = &MapNode{MapRef: n, Title: title, In: scoped && in}
		}
	}
	for _, e := range edges {
		node(e.blocker, e.blockerTitle, e.blockerIn)
		node(e.blocked, e.blockedTitle, e.blockedIn)
		if !slices.Contains(above[e.blocked], e.blocker) { // una dependencia puede llegar por dos consultas
			above[e.blocked] = append(above[e.blocked], e.blocker)
		}
	}
	// Lo que se enseña: en el proyecto, todo; en un hito, lo suyo, lo que espera directamente a lo suyo y todo lo que hay
	// por encima de ambos.
	shown := map[MapRef]bool{}
	var add func(MapRef)
	add = func(n MapRef) {
		if shown[n] {
			return
		}
		shown[n] = true
		for _, a := range above[n] {
			add(a)
		}
	}
	for _, e := range edges {
		switch {
		case !scoped:
			add(e.blocked)
		default:
			if e.blockedIn {
				add(e.blocked)
			}
			if e.blockerIn {
				add(e.blocker)
				add(e.blocked)
			}
		}
	}
	waiting := map[MapRef]int{}
	below := map[MapRef][]MapRef{}
	for n := range shown {
		for _, a := range above[n] {
			waiting[n]++
			below[a] = append(below[a], n)
			nodes[n].WaitsFor = append(nodes[n].WaitsFor, a)
			nodes[a].Unblocks = append(nodes[a].Unblocks, n)
		}
	}
	var ready []MapRef
	step := map[MapRef]int{}
	for n := range shown {
		if waiting[n] == 0 {
			ready, step[n] = append(ready, n), 1
		}
	}
	last := 0
	for len(ready) > 0 {
		n := ready[0]
		ready = ready[1:]
		last = max(last, step[n])
		for _, b := range below[n] {
			step[b] = max(step[b], step[n]+1)
			if waiting[b]--; waiting[b] == 0 {
				ready = append(ready, b)
			}
		}
	}
	var out DepMap
	for n := range shown {
		// Un ciclo que pasaba por un proyecto que quien lo creó no leía se admite: sus issues van al final en vez de perderse.
		if waiting[n] > 0 {
			step[n] = last + 1
		}
		x := nodes[n]
		x.Step = step[n]
		slices.SortFunc(x.WaitsFor, compareRefs)
		slices.SortFunc(x.Unblocks, compareRefs)
		for len(out.Steps) < x.Step {
			out.Steps = append(out.Steps, nil)
		}
		out.Steps[x.Step-1] = append(out.Steps[x.Step-1], *x)
	}
	for _, s := range out.Steps {
		slices.SortFunc(s, func(a, b MapNode) int { return compareRefs(a.MapRef, b.MapRef) })
	}
	out.Steps = slices.DeleteFunc(out.Steps, func(s []MapNode) bool { return len(s) == 0 })
	return out
}
