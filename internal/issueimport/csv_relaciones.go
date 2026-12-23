package issueimport

// Relaciones de un CSV (padre y bloqueos). Solo se relacionan filas del mismo archivo: lo que una celda nombra se busca
// entre los identificadores de las filas, nunca entre los números que ya hay en el proyecto. La relación se pone cuando
// entra la segunda de sus dos filas, si alguna de las dos es nueva: volver a importar no rehace lo que alguien quitó.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

const csvMaxRefs = 20 // referencias de una fila en cada sentido

// Encabezados de las relaciones. «sub_issue_de» y «bloqueado_por» son la descarga de jighub; «Parent key» y «…issue link
// (Blocks)», Jira; «Parent issue», Linear.
var (
	csvParentNames  = []string{"sub_issue_de", "parent key", "parent issue", "parent id", "parent", "padre"}
	csvBlockerNames = []string{"bloqueado_por", "blocked by", "inward issue link (blocks)"}
	csvBlocksNames  = []string{"blocks", "outward issue link (blocks)"}
)

// csvLink es una relación entre dos filas (por su número de fila): con parent, from cuelga de to; sin él, from bloquea a to.
type csvLink struct {
	parent   bool
	from, to int
}

func (l csvLink) other(row int) int {
	if l.from == row {
		return l.to
	}
	return l.from
}

// csvRefs son las celdas de relaciones de una fila, antes de buscar a quién nombran.
type csvRefs struct {
	ids                     []string // otros identificadores de la fila: las demás columnas que parecen uno
	parent, blockers, block []string
}

func csvRefKey(v string) string { return strings.ToLower(strings.TrimPrefix(cleanLine(v), "#")) }

func csvSplitRefs(r *csvRow, cell string) (out []string) {
	if len(cell) > csvMaxLabelCell {
		r.note(fmt.Sprintf("una celda de relaciones pasa de %d bytes: entra sin ellas", csvMaxLabelCell))
		return nil
	}
	for _, v := range strings.FieldsFunc(cell, func(c rune) bool { return c == ',' || c == ';' || c == '|' || c == '\n' || c == '\r' }) {
		if csvRefKey(v) != "" {
			out = append(out, cleanLine(v))
		}
	}
	return out
}

// refsOf lee las celdas de relaciones de una fila.
func (f *CSVFile) refsOf(row *csvRow, m CSVMapping, cell func(int) string) csvRefs {
	var out csvRefs
	for i, h := range f.Header {
		if slices.Contains(csvIDNames, strings.ToLower(h)) && i != m.ID {
			if k := csvRefKey(cell(i)); k != "" {
				out.ids = append(out.ids, k)
			}
		}
	}
	all := func(cols []int) (refs []string) {
		for _, col := range cols {
			refs = append(refs, csvSplitRefs(row, cell(col))...)
		}
		if len(refs) > csvMaxRefs {
			row.note(fmt.Sprintf("tiene más de %d relaciones: las demás no se ponen", csvMaxRefs))
			refs = refs[:csvMaxRefs]
		}
		return refs
	}
	out.parent, out.blockers, out.block = all(m.Parents), all(m.Blockers), all(m.Blocks)
	return out
}

// linkRows convierte las referencias en relaciones entre filas y las anota en las dos. refs va en el orden de t.rows.
func (t *csvTable) linkRows(refs []csvRefs) {
	// Un identificador que llevan dos filas no dice cuál es: no vale para ninguna.
	index := func(keys func(int) []string) map[string]int {
		out := map[string]int{}
		for n := range t.rows {
			if t.rows[n].bad != "" {
				continue
			}
			for _, k := range keys(n) {
				if prev, ok := out[k]; ok && prev != n {
					out[k] = -1
				} else {
					out[k] = n
				}
			}
		}
		return out
	}
	main := index(func(n int) []string {
		if k := csvRefKey(t.rows[n].origin); k != "" {
			return []string{k}
		}
		return nil
	})
	rest := index(func(n int) []string { return refs[n].ids })
	find := func(v string) (int, bool) {
		k := csvRefKey(v)
		n, ok := main[k]
		if !ok {
			n, ok = rest[k]
		}
		return n, ok && n >= 0
	}
	seen := map[csvLink]bool{}
	add := func(parent bool, from, to int) {
		l := csvLink{parent: parent, from: t.rows[from].num, to: t.rows[to].num}
		if seen[l] {
			return
		}
		seen[l] = true
		t.links++
		t.rows[from].links = append(t.rows[from].links, l)
		t.rows[to].links = append(t.rows[to].links, l)
	}
	for n := range t.rows {
		r := &t.rows[n]
		if r.bad != "" {
			continue
		}
		lost := func(v string) {
			r.note("«" + Clip(v, 40) + "» no es otra fila del archivo (o la llevan varias): entra sin esa relación")
		}
		// Padre hay uno: vale la primera referencia que se encuentre.
		if len(refs[n].parent) > 0 {
			found := false
			for _, v := range refs[n].parent {
				if at, ok := find(v); ok && at != n {
					add(true, n, at)
					found = true
					break
				}
			}
			if !found {
				lost(refs[n].parent[0])
			}
		}
		for _, v := range refs[n].blockers {
			if at, ok := find(v); ok && at != n {
				add(false, at, n)
			} else {
				lost(v)
			}
		}
		for _, v := range refs[n].block {
			if at, ok := find(v); ok && at != n {
				add(false, n, at)
			} else {
				lost(v)
			}
		}
	}
}

// csvPlaced es una fila que ya está en el proyecto: con qué número y si la abrió esta importación.
type csvPlaced struct {
	number  int
	created bool
}

// relate anota dónde quedó la fila y pone las relaciones que ya tienen sus dos extremos. Lo que no se puede poner se dice:
// el issue ya entró.
func (m *Manager) relate(ctx context.Context, x *run, p conv.Project, r *csvRow, me csvPlaced, by string) {
	if x.placed == nil {
		x.placed = map[int]csvPlaced{}
	}
	x.placed[r.num] = me
	for _, l := range r.links {
		o, ok := x.placed[l.other(r.num)]
		if !ok || (!o.created && !me.created) {
			continue
		}
		from, to := me, o
		if l.to == r.num {
			from, to = o, me
		}
		added, err := m.svc.ImportRelation(ctx, p, l.parent, from.number, to.number, by)
		switch {
		case added:
			x.update(func(s *Run) { s.Relations++ })
		case err == nil:
		case errors.Is(err, issues.ErrRelation), errors.Is(err, issues.ErrNotFound): // el issue ya no está
		default:
			x.omit(fmt.Sprintf("Fila %d: la relación con la fila %d no se puso: %s", r.num, l.other(r.num), oneLine(Reason(err))))
		}
	}
}
