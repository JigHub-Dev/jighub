package vcodigo

import (
	"strconv"
	"strings"

	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
)

// El dibujo del mapa de dependencias: una columna por paso y una flecha de cada bloqueador a lo que desbloquea. El texto que
// lo acompaña dice lo mismo, así que el dibujo puede faltar cuando no cabe.

const (
	depColW, depRowH = 130, 44
	DepBoxW, DepBoxH = 84, 28
	depMargin        = 8
	maxDepDrawn      = 60
)

type depBox struct {
	X, Y  int
	Label string
	In    bool
}

type depDrawing struct {
	W, H  int
	Boxes []depBox
	Paths []string
}

// depLabel es el nombre que cabe en la caja: el proyecto de fuera se recorta; la lista de debajo lo dice entero.
func depLabel(r issues.MapRef) string {
	if name := []rune(r.Project); len(name) > 6 {
		r.Project = string(name[:5]) + "…"
	}
	return r.String()
}

// depHref lleva al issue del mapa. base es la ruta del proyecto del mapa (/org/proyecto).
func DepHref(base string, r issues.MapRef) string {
	if r.Project != "" {
		base = base[:strings.LastIndexByte(base, '/')+1] + r.Project
	}
	return vbase.RowHref(base+"/issues", r.Number)
}

// drawDepMap devuelve falso si el mapa está vacío o tiene demasiados issues para dibujarlo.
func DrawDepMap(m issues.DepMap) (depDrawing, bool) {
	nodes := m.Nodes()
	if len(nodes) == 0 || len(nodes) > maxDepDrawn {
		return depDrawing{}, false
	}
	var d depDrawing
	at := make(map[issues.MapRef][2]int, len(nodes))
	rows := 0
	for col, step := range m.Steps {
		rows = max(rows, len(step))
		for row, n := range step {
			x, y := depMargin+col*depColW, depMargin+row*depRowH
			at[n.MapRef] = [2]int{x, y}
			d.Boxes = append(d.Boxes, depBox{X: x, Y: y, Label: depLabel(n.MapRef), In: n.In})
		}
	}
	d.W = 2*depMargin + (len(m.Steps)-1)*depColW + DepBoxW
	d.H = 2*depMargin + (rows-1)*depRowH + DepBoxH
	for _, n := range nodes {
		for _, to := range n.Unblocks {
			a, b := at[n.MapRef], at[to]
			x1, y1, x2, y2 := a[0]+DepBoxW, a[1]+DepBoxH/2, b[0], b[1]+DepBoxH/2
			mid := strconv.Itoa((x1 + x2) / 2)
			d.Paths = append(d.Paths, "M"+strconv.Itoa(x1)+" "+strconv.Itoa(y1)+" C"+mid+" "+strconv.Itoa(y1)+" "+mid+" "+strconv.Itoa(y2)+" "+
				strconv.Itoa(x2)+" "+strconv.Itoa(y2))
		}
	}
	return d, true
}
