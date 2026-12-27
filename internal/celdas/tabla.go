package celdas

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/blame"
	"jighub/internal/idioma"
	"jighub/internal/tabular"
	"jighub/internal/textos"
)

// Topes de la comparación de tablas.
const (
	maxRowsShown  = 500    // filas en pantalla, con las de contexto
	maxCellsShown = 10_000 // filas × columnas
	maxColsShown  = 40
	cellRunes     = 300
	rowContext    = 2
	renameSample  = 100
	maxMoveRows   = 100_000 // filas sin alinear por lado entre las que se buscan las movidas
)

// Table es la comparación de dos tablas. Las cuentas son de todo el archivo aunque no todo se mande.
type Table struct {
	Cols    []Col `json:"cols"`
	Rows    []Row `json:"rows"`
	Added   int   `json:"added"`
	Removed int   `json:"removed"`
	Changed int   `json:"changed"`
	Moved   int   `json:"moved,omitempty"` // iguales en otro sitio
}

// Col es una columna. Old es su nombre de antes si cambió y From el sitio que ocupaba (desde 1) si se movió.
type Col struct {
	Name string `json:"name"`
	Old  string `json:"old,omitempty"`
	Op   string `json:"op,omitempty"` // add | del | ren | mov
	From int    `json:"from,omitempty"`
}

// Row es una fila: A es su número de antes y B el de ahora (desde 1, sin contar el encabezado). En un «gap», N es cuántas filas
// sin cambios se saltan.
type Row struct {
	Op    string `json:"op,omitempty"`
	A     int    `json:"a,omitempty"`
	B     int    `json:"b,omitempty"`
	N     int    `json:"n,omitempty"`
	Cells []Cell `json:"c,omitempty"`
}

// Cell es una celda: T lo que dice ahora (o decía, si se quitó) y O lo de antes cuando cambió.
type Cell struct {
	T string `json:"t"`
	O string `json:"o,omitempty"`
	C bool   `json:"c,omitempty"`
}

type column struct {
	old, new int // -1: no está en ese lado
	moved    bool
}

func readTable(data []byte, sep rune) (*tabular.Table, error) {
	if data == nil || blank(data) {
		return &tabular.Table{Sep: sep}, nil
	}
	return tabular.Parse(data, sep)
}

func cellAt(row []string, i int) string {
	if i >= 0 && i < len(row) {
		return row[i]
	}
	return ""
}

// sepName es el nombre de un separador en el idioma de ctx.
func sepName(ctx context.Context, sep rune) string {
	switch sep {
	case '\t':
		return textos.CodigoEditarSepTab.T(ctx)
	case ';':
		return textos.CodigoEditarSepPuntoComa.T(ctx)
	case '|':
		return textos.CodigoEditarSepBarra.T(ctx)
	}
	return textos.CodigoEditarSepComa.T(ctx)
}

// Tables compara dos CSV o TSV. nil es «no existe». sep 0 detecta el separador de cada versión.
func Tables(ctx context.Context, before, after []byte, oldSep, newSep rune) Result {
	res := Result{Kind: "tabla"}
	old, err := readTable(before, oldSep)
	if err != nil {
		res.Why = textos.CodigoEditarAntesNoTabla.T(say(ctx), idioma.Mensaje(say(ctx), err))
		return res
	}
	cur, err := readTable(after, newSep)
	if err != nil {
		res.Why = textos.CodigoEditarAhoraNoTabla.T(say(ctx), idioma.Mensaje(say(ctx), err))
		return res
	}
	if old.Lenient || cur.Lenient {
		addNote(&res, textos.CodigoEditarComillas.T(say(ctx)))
	}
	if len(old.Header) > 0 && len(cur.Header) > 0 && old.Sep != cur.Sep {
		addNote(&res, textos.CodigoEditarSeparador.T(say(ctx), sepName(say(ctx), old.Sep), sepName(say(ctx), cur.Sep)))
	}
	cols, err := columns(ctx, old, cur)
	if err != nil {
		res.Why = textos.CodigoEditarColumnasCaras.T(say(ctx))
		return res
	}
	var common []column
	for _, c := range cols {
		if c.old >= 0 && c.new >= 0 {
			common = append(common, c)
		}
	}
	// La fila se reconoce por las columnas que están en las dos versiones: añadir una columna no cambia todas las filas.
	ids := intern{}
	key := func(row []string, newSide bool) int32 {
		var b strings.Builder
		if len(common) == 0 {
			for _, v := range row {
				b.WriteString(v)
				b.WriteByte(0x1f)
			}
		}
		for _, c := range common {
			i := c.old
			if newSide {
				i = c.new
			}
			v := cellAt(row, i)
			b.WriteString(strconv.Itoa(len(v)))
			b.WriteByte(':')
			b.WriteString(v)
		}
		return ids.id(b.String())
	}
	a := make([]int32, len(old.Rows))
	for i, row := range old.Rows {
		a[i] = key(row, false)
	}
	b := make([]int32, len(cur.Rows))
	for i, row := range cur.Rows {
		b[i] = key(row, true)
	}
	match, err := blame.Match(ctx, a, b)
	if err != nil {
		res.Why = textos.CodigoEditarNoAlinea.T(say(ctx))
		return res
	}
	// Una fila movida es la que está igual, en las columnas comunes, en otro sitio. Una fila en blanco no identifica nada.
	var moved map[int]int
	if len(common) > 0 {
		movable := func(i int) bool {
			return slices.ContainsFunc(common, func(c column) bool { return cellAt(old.Rows[i], c.old) != "" })
		}
		var found bool
		if moved, found = movedRows(a, b, match, movable, maxMoveRows); !found {
			addNote(&res, textos.CodigoEditarSinMovidas.T(say(ctx)))
		}
	}
	steps, approx := pairUp(a, b, match, moved, func(i, j, _, _ int) int {
		if len(common) == 0 {
			return 0
		}
		n := 0
		for _, c := range common {
			if v := cellAt(old.Rows[i], c.old); v != "" && v == cellAt(cur.Rows[j], c.new) {
				n++
			}
		}
		if len(common) == 1 {
			return 1 // con una sola columna, la fila que ocupa su sitio es la que la cambia
		}
		return n
	})
	if approx {
		addNote(&res, textos.CodigoEditarAproximado.T(say(ctx)))
	}

	t := &Table{}
	res.Table = t
	changedCol := make([]bool, len(cols))
	ops := make([]string, len(steps))
	for k, s := range steps {
		switch {
		case s.moved:
			ops[k] = opMov
			t.Moved++
		case s.i < 0:
			ops[k] = opAdd
			t.Added++
		case s.j < 0:
			ops[k] = opDel
			t.Removed++
		case !s.same:
			ops[k] = opMod
			t.Changed++
		}
	}
	// Se ve cada fila cambiada con dos de contexto; lo demás se cuenta.
	show := make([]bool, len(steps))
	for k, op := range ops {
		if op == opSame {
			continue
		}
		for n := max(k-rowContext, 0); n <= min(k+rowContext, len(steps)-1); n++ {
			show[n] = true
		}
	}
	// Las columnas que caben: la primera (suele identificar la fila), las que cambiaron de sitio o de nombre y las que tienen
	// celdas distintas.
	shown := 0
	for k, s := range steps {
		if ops[k] != opMod {
			continue
		}
		for n, c := range cols {
			if c.old >= 0 && c.new >= 0 && cellAt(old.Rows[s.i], c.old) != cellAt(cur.Rows[s.j], c.new) {
				changedCol[n] = true
			}
		}
		if shown++; shown >= maxRowsShown {
			break
		}
	}
	header := func(c column) Col {
		var out Col
		switch {
		case c.old < 0:
			out = Col{Name: cellAt(cur.Header, c.new), Op: opAdd}
		case c.new < 0:
			out = Col{Name: cellAt(old.Header, c.old), Op: opDel}
		case c.moved:
			out = Col{Name: cur.Header[c.new], Op: opMov, From: c.old + 1}
		case old.Header[c.old] != cur.Header[c.new]:
			out = Col{Name: cur.Header[c.new], Old: old.Header[c.old], Op: opRen}
		default:
			out = Col{Name: cur.Header[c.new]}
		}
		out.Name, _ = clip(out.Name, 100)
		out.Old, _ = clip(out.Old, 100)
		return out
	}
	var pick []int
	if len(cols) <= maxColsShown {
		for n := range cols {
			pick = append(pick, n)
		}
	} else {
		for n, c := range cols {
			if len(pick) < maxColsShown && (n == 0 || changedCol[n] || header(c).Op != opSame) {
				pick = append(pick, n)
			}
		}
		addNote(&res, textos.CodigoEditarColumnasVistas.T(say(ctx), len(pick), len(cols)))
	}
	for _, n := range pick {
		t.Cols = append(t.Cols, header(cols[n]))
	}

	limit := min(maxRowsShown, maxCellsShown/max(len(pick), 1))
	gap, sent, sentChanges := 0, 0, 0
	long := false
	for k, s := range steps {
		if !show[k] {
			gap++
			continue
		}
		if sent >= limit {
			break
		}
		if gap > 0 {
			t.Rows = append(t.Rows, Row{Op: opGap, N: gap})
			gap = 0
		}
		row := Row{Op: ops[k], A: s.i + 1, B: s.j + 1, Cells: make([]Cell, 0, len(pick))}
		for _, n := range pick {
			c := cols[n]
			var cell Cell
			var cut bool
			switch {
			case s.i >= 0 && s.j >= 0 && c.old >= 0 && c.new >= 0:
				x, y := cellAt(old.Rows[s.i], c.old), cellAt(cur.Rows[s.j], c.new)
				if x == y {
					cell.T, cut = clip(y, cellRunes)
				} else {
					cell.O, cell.T, cut = clipPair(x, y, cellRunes)
					cell.C = true
				}
			case s.j >= 0 && c.new >= 0:
				cell.T, cut = clip(cellAt(cur.Rows[s.j], c.new), cellRunes)
			case s.i >= 0 && c.old >= 0:
				cell.T, cut = clip(cellAt(old.Rows[s.i], c.old), cellRunes)
			}
			long = long || cut
			row.Cells = append(row.Cells, cell)
		}
		t.Rows = append(t.Rows, row)
		sent++
		if ops[k] != opSame {
			sentChanges++
		}
	}
	total := t.Added + t.Removed + t.Changed + t.Moved
	if sentChanges < total {
		addNote(&res, textos.CodigoEditarFilasVistas.T(say(ctx), sentChanges, total))
	} else if gap > 0 && total > 0 {
		t.Rows = append(t.Rows, Row{Op: opGap, N: gap})
	}
	if long {
		addNote(&res, textos.CodigoEditarCeldasCortadas.T(say(ctx)))
	}
	sameCols := true
	for _, c := range t.Cols {
		sameCols = sameCols && c.Op == opSame
	}
	if total == 0 && sameCols {
		addNote(&res, textos.CodigoEditarSoloFormatoTab.T(say(ctx)))
	}
	return res
}

// columns alinea las columnas por su nombre. Una quitada y una nueva con el mismo nombre es la misma, movida. Una quitada y una
// nueva en el mismo sitio de dos tablas igual de anchas, o con casi los mismos valores, es la misma con otro nombre.
func columns(ctx context.Context, old, cur *tabular.Table) ([]column, error) {
	ids := intern{}
	names := func(h []string) []int32 {
		out := make([]int32, len(h))
		for i, v := range h {
			out[i] = ids.id(v)
		}
		return out
	}
	steps, _, err := align(ctx, names(old.Header), names(cur.Header), nil)
	if err != nil {
		return nil, errors.New("demasiadas columnas") // idioma: no
	}
	var dels, adds []int
	for _, s := range steps {
		if s.j < 0 {
			dels = append(dels, s.i)
		} else if s.i < 0 {
			adds = append(adds, s.j)
		}
	}
	renamed := map[int]int{} // columna de ahora → la de antes
	used := map[int]bool{}
	isDel := map[int]bool{}
	for _, i := range dels {
		isDel[i] = true
	}
	// Movidas: por nombre y en orden, sin comparar unas con otras. Sin nombre no hay con qué reconocerlas.
	free := map[string][]int{}
	for _, i := range dels {
		if old.Header[i] != "" {
			free[old.Header[i]] = append(free[old.Header[i]], i)
		}
	}
	moved := map[int]int{} // columna de ahora → la de antes
	for _, j := range adds {
		if q := free[cur.Header[j]]; len(q) > 0 {
			moved[j], used[q[0]], free[cur.Header[j]] = q[0], true, q[1:]
		}
	}
	for _, j := range adds {
		if _, is := moved[j]; is {
			continue
		}
		if old.Cols == cur.Cols && isDel[j] && !used[j] {
			renamed[j], used[j] = j, true
			continue
		}
		if len(dels) > 50 || len(adds) > 50 {
			continue
		}
		for _, i := range dels {
			if !used[i] && sameValues(old.Rows, cur.Rows, i, j) {
				renamed[j], used[i] = i, true
				break
			}
		}
	}
	var out []column
	next := 0 // siguiente columna de antes sin colocar
	flush := func(upTo int) {
		for ; next < upTo; next++ {
			if isDel[next] && !used[next] {
				out = append(out, column{old: next, new: -1})
			}
		}
	}
	match := map[int]int{}
	for _, s := range steps {
		if s.same {
			match[s.j] = s.i
		}
	}
	for j := range cur.Header {
		if i, ok := moved[j]; ok {
			out = append(out, column{old: i, new: j, moved: true})
			continue
		}
		i, ok := match[j]
		if !ok {
			i, ok = renamed[j]
		}
		if !ok {
			out = append(out, column{old: -1, new: j})
			continue
		}
		flush(i)
		out = append(out, column{old: i, new: j})
	}
	flush(len(old.Header))
	return out, nil
}

func sameValues(a, b [][]string, i, j int) bool {
	n := min(len(a), len(b), renameSample)
	same, filled := 0, 0
	for r := range n {
		v := cellAt(a[r], i)
		if v != "" {
			filled++
			if v == cellAt(b[r], j) {
				same++
			}
		}
	}
	return filled > 0 && same*5 >= filled*4
}
