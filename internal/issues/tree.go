package issues

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// El árbol de sub-issues de un issue, con todos sus niveles, y el orden de los hijos de cada padre. Puede seguir en otros
// proyectos de la organización (cross_tree.go): entran solo los que quien mira puede leer, y de uno que no lee no queda rastro,
// tampoco de lo que cuelgue de él.

// MaxTreeNodes es cuántos sub-issues trae el árbol, de todos los niveles juntos. Entran antes los de los niveles de arriba.
const MaxTreeNodes = 500

// ErrOrder se devuelve al ordenar nombrando un issue que no es sub-issue directo, o nombrándolo dos veces.
var ErrOrder = idioma.NuevoError(textos.IssuesEOrden)

// Node es un sub-issue dentro del árbol. Total y Closed cuentan lo que cuelga de él a cualquier nivel.
type Node struct {
	Ref
	ID            uuid.UUID
	Project       string    // slug de su proyecto; vacío si es el del issue del árbol
	ProjectID     uuid.UUID // su proyecto
	ParentProject string    // slug del proyecto de su padre; vacío si es el del issue del árbol
	Parent        int       // número de su padre
	Depth         int       // 1 es hijo directo del issue del árbol
	Total         int
	Closed        int
	Children      []*Node
}

// Percent es el avance de lo que cuelga del nodo.
func (n *Node) Percent() int { return percent(n.Closed, n.Total) }

// Tree es lo que cuelga de un issue. Total y Closed cuentan todo lo traído; More dice que hay más de MaxTreeNodes y que
// entonces las cuentas se quedan cortas.
type Tree struct {
	Nodes  []*Node // los hijos directos, en su orden
	Total  int
	Closed int
	More   bool
}

// Percent es el avance del árbol entero.
func (t Tree) Percent() int { return percent(t.Closed, t.Total) }

// Deep dice si hay algo por debajo de los hijos directos.
func (t Tree) Deep() bool { return t.Total > len(t.Nodes) }

// Flat es el árbol en preorden: cada nodo seguido de lo que cuelga de él.
func (t Tree) Flat() []*Node {
	out := make([]*Node, 0, t.Total)
	var walk func([]*Node)
	walk = func(ns []*Node) {
		for _, n := range ns {
			out = append(out, n)
			walk(n.Children)
		}
	}
	walk(t.Nodes)
	return out
}

func percent(closed, total int) int {
	if total == 0 {
		return 0
	}
	return closed * 100 / total
}

// Own cuenta los hijos directos del mismo proyecto, que van delante de los de fuera: solo ellos se ordenan.
func (t Tree) Own() int {
	n := 0
	for _, c := range t.Nodes {
		if c.Project == "" {
			n++
		}
	}
	return n
}

// buildTree monta el árbol de `root`. Los nodos llegan por niveles (cada padre antes que sus hijos) y, entre hermanos, en
// su orden.
func buildTree(root int, rows []Node) Tree {
	type key struct {
		project string
		number  int
	}
	var out Tree
	byKey := make(map[key]*Node, len(rows))
	for i := range rows {
		n := &rows[i]
		if (key{n.ParentProject, n.Parent}) == (key{"", root}) {
			out.Nodes = append(out.Nodes, n)
		} else if p, ok := byKey[key{n.ParentProject, n.Parent}]; ok {
			p.Children = append(p.Children, n)
		} else {
			continue
		}
		byKey[key{n.Project, n.Number}] = n
		out.Total++
		if !n.Open() {
			out.Closed++
		}
	}
	var count func(*Node)
	count = func(n *Node) {
		for _, c := range n.Children {
			count(c)
			n.Total += 1 + c.Total
			n.Closed += c.Closed
			if !c.Open() {
				n.Closed++
			}
		}
	}
	for _, n := range out.Nodes {
		count(n)
	}
	return out
}

// Tree devuelve el árbol de sub-issues de un issue que quien mira (ctx, conv.WithReadable) puede ver. Baja nivel a nivel, con dos
// consultas por nivel: nunca más de MaxDepth niveles ni de MaxTreeNodes nodos, y no repite un issue, así que un ciclo (uno que
// pase por proyectos ocultos se admite al crearlo) se corta solo.
func (s *Service) Tree(ctx context.Context, p conv.Project, number int) (Tree, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return Tree{}, err
	}
	return s.TreeOf(ctx, p, i)
}

// TreeOf es Tree para quien ya leyó el issue.
func (s *Service) TreeOf(ctx context.Context, p conv.Project, i Issue) (Tree, error) {
	number := i.Number
	type at struct {
		project string
		number  int
	}
	seen := map[uuid.UUID]at{i.ID: {"", number}}
	readable := []uuid.UUID{p.ID}
	level := []uuid.UUID{i.ID}
	var nodes []Node
	more := false
	for depth := 1; depth <= MaxDepth && len(level) > 0 && !more; depth++ {
		away, err := s.q.CrossChildProjects(ctx, store.CrossChildProjectsParams{ParentIds: level, OrgID: p.OrgID})
		if err != nil {
			return Tree{}, err
		}
		for _, id := range away {
			if !slices.Contains(readable, id) && conv.CanRead(ctx, p.ID, id) {
				readable = append(readable, id)
			}
		}
		rows, err := s.q.TreeChildren(ctx, store.TreeChildrenParams{ParentIds: level, Readable: readable})
		if err != nil {
			return Tree{}, err
		}
		more = len(rows) > MaxTreeNodes
		level = nil
		for _, r := range rows {
			if _, again := seen[r.ID]; again {
				continue
			}
			if len(nodes) == MaxTreeNodes {
				more = true
				break
			}
			slug := ""
			if r.ProjectID != p.ID {
				slug = r.Slug
			}
			par := seen[r.ParentID]
			seen[r.ID] = at{slug, int(r.Number)}
			level = append(level, r.ID)
			nodes = append(nodes, Node{Ref: ref(r.Number, r.Title, r.State, r.CloseReason), ID: r.ID, Project: slug, ProjectID: r.ProjectID,
				ParentProject: par.project, Parent: par.number, Depth: depth})
		}
	}
	out := buildTree(number, nodes)
	out.More = more
	return out, nil
}

// reorder pone delante, y en ese orden, los números nombrados; los demás siguen detrás como estaban.
func reorder(current, first []int) ([]int, error) {
	left := make(map[int]bool, len(current))
	for _, n := range current {
		left[n] = true
	}
	out := make([]int, 0, len(current))
	for _, n := range first {
		if !left[n] {
			return nil, ErrOrder
		}
		delete(left, n)
		out = append(out, n)
	}
	for _, n := range current {
		if left[n] {
			out = append(out, n)
		}
	}
	return out, nil
}

// shift mueve n `delta` puestos (negativo: hacia arriba), sin salirse de la lista.
func shift(current []int, n, delta int) ([]int, error) {
	from := -1
	for k, x := range current {
		if x == n {
			from = k
			break
		}
	}
	if from < 0 {
		return nil, ErrOrder
	}
	to := min(max(from+delta, 0), len(current)-1)
	out := make([]int, 0, len(current))
	out = append(out, current[:from]...)
	out = append(out, current[from+1:]...)
	out = append(out[:to], append([]int{n}, out[to:]...)...)
	return out, nil
}

// OrderChildren ordena los sub-issues de `number`: primero los nombrados en `order` y detrás el resto como estaba.
func (s *Service) OrderChildren(ctx context.Context, p conv.Project, number int, order []int) error {
	return s.arrange(ctx, p, number, func(current []int) ([]int, error) { return reorder(current, order) })
}

// MoveChild sube (delta negativo) o baja un sub-issue entre sus hermanos.
func (s *Service) MoveChild(ctx context.Context, p conv.Project, number, child, delta int) error {
	return s.arrange(ctx, p, number, func(current []int) ([]int, error) { return shift(current, child, delta) })
}

func (s *Service) arrange(ctx context.Context, p conv.Project, number int, next func([]int) ([]int, error)) error {
	par, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, p.ID.String()); err != nil {
			return err
		}
		kids, err := q.ListIssueChildren(ctx, par.ID)
		if err != nil {
			return err
		}
		current := make([]int, len(kids))
		at := make(map[int]int, len(kids))
		for k, c := range kids {
			current[k], at[int(c.Number)] = int(c.Number), k
		}
		order, err := next(current)
		if err != nil {
			return err
		}
		for k, n := range order {
			err := q.SetIssueChildPosition(ctx, store.SetIssueChildPositionParams{ParentID: par.ID, ChildID: kids[at[n]].ID, Position: int32(k + 1)})
			if err != nil {
				return err
			}
		}
		return nil
	})
}
