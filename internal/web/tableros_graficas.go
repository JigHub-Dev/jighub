package web

// Gráficas de un tablero (docs/diseno/GRAFICAS-DE-TABLERO.md): /{org}/tableros/{n}/graficas. Los permisos son los del tablero;
// las cifras salen solo de los ítems que quien mira puede leer y la página no dice nada de los demás.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/boards"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

const chartFilterMax = 500

// BoardChartsVM es el dato de la página de gráficas.
type BoardChartsVM struct {
	Page
	Org   store.Organization
	Board boards.Board
	Base  string
	Q     string

	Dims  []boards.Dimension
	Split boards.Breakdown
	Max   int // el grupo más grande: da el ancho de las barras

	IterFields []boards.Field
	IterField  *boards.Field // nil si el tablero no tiene iteraciones
	Iters      []boards.IterationProgress
	Omitted    int
	IterMax    int
	IterPoints bool // alguna iteración suma puntos: se enseña la columna
	Burn       boards.Burnup
	Archived   bool // el avance cuenta los archivados (solo sin filtro)
}

func (s *Server) boardCharts(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	ctx := r.Context()
	readable := s.boardAccess().Readable(ctx, c.Actor)
	d, err := s.boards.svc.Load(ctx, c.Board, readable)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	q := r.URL.Query()
	now := today(s)
	text := q.Get("q")
	if len(text) > chartFilterMax {
		text = strings.ToValidUTF8(text[:chartFilterMax], "")
	}
	filter := boards.ParseFilter(text, d.Fields)
	vm := BoardChartsVM{Org: c.Org, Board: c.Board, Base: c.base(), Q: filter.String(), Dims: d.Dimensions()}
	me := ""
	if c.User != nil {
		me = c.conv().Name
	}
	items := d.Apply(s.boards.svc.CurrentNames(ctx, filter).ResolveMe(me), now)

	var ok bool
	if vm.Split, ok = d.Breakdown(q.Get("por"), items); !ok {
		vm.Split, _ = d.Breakdown(vm.Dims[0].Key, items)
	}
	for _, b := range vm.Split.Rows {
		vm.Max = max(vm.Max, b.Total())
	}

	for _, f := range d.Fields {
		if f.Kind == boards.KindIteration {
			vm.IterFields = append(vm.IterFields, f)
		}
	}
	if vm.IterField = pickField(vm.IterFields, q.Get("it"), boards.KindIteration); vm.IterField != nil {
		tallies := d.EffortTallies(*vm.IterField, items)
		if vm.Q == "" {
			effort, _ := d.EffortField()
			old, err := s.boards.svc.ArchivedTallies(ctx, c.Board, vm.IterField.ID, readable, effort.ID)
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", "Es un fallo nuestro; inténtalo de nuevo.")
				return
			}
			tallies = append(tallies, old...)
			vm.Archived = true
		}
		vm.Iters, vm.Omitted = boards.IterationsProgress(*vm.IterField, tallies, now)
		for _, it := range vm.Iters {
			vm.IterMax = max(vm.IterMax, it.Total)
			vm.IterPoints = vm.IterPoints || it.Points > 0
		}
		if it, found := boards.PickIteration(*vm.IterField, q.Get("iteracion"), now); found {
			vm.Burn = boards.BurnupOf(it, tallies, now)
		}
	}
	vm.Page = s.liteUser(w, r, c.User, "tableros", "Gráficas de "+c.Board.Title, Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug},
		Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"}, Crumb{Label: c.Board.Title, Href: c.base()}, Crumb{Label: "Gráficas"})
	s.render(w, r, http.StatusOK, boardChartsView(vm))
}

// boardChartsHref es el enlace del tablero a sus gráficas, con el filtro que se está viendo.
func boardChartsHref(vm BoardVM) string {
	if vm.Q == "" {
		return vm.Base + "/graficas"
	}
	return vm.Base + "/graficas?" + url.Values{"q": {vm.Q}}.Encode()
}

// chartIterHref elige otra iteración para el día a día sin perder el resto.
func chartIterHref(vm BoardChartsVM, iteration string) string {
	v := url.Values{"por": {vm.Split.By}, "iteracion": {iteration}}
	if vm.Q != "" {
		v.Set("q", vm.Q)
	}
	if vm.IterField != nil {
		v.Set("it", vm.IterField.ID.String())
	}
	return vm.Base + "/graficas?" + v.Encode() + "#dia-a-dia"
}

// boardPoints son «hechos de total» en puntos.
func boardPoints(done, total float64) string {
	return boardNum(done) + " de " + boardNum(total)
}

func boardNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// Geometría de las barras: 1000 unidades de ancho y 4 de hueco entre cerrado y abierto.
func chartWidth(n, most int) int {
	if n <= 0 || most <= 0 {
		return 0
	}
	return max(n*1000/most, 4)
}

func chartOpenX(closed, most int) int {
	if w := chartWidth(closed, most); w > 0 {
		return w + 4
	}
	return 0
}

// Geometría del día a día: 1000 × 200, una franja por día de la iteración y el total arriba.
func burnY(n, total int) int {
	if total <= 0 {
		return 198
	}
	return 198 - n*196/total
}

func burnX(day, days int) int { return day * 1000 / max(days, 1) }

// burnLine es la escalera de los hechos acumulados.
func burnLine(b boards.Burnup) string {
	var sb strings.Builder
	for i, p := range b.Days {
		y := strconv.Itoa(burnY(p.Done, b.Total))
		sb.WriteString(strconv.Itoa(burnX(i, b.Iteration.Days)) + "," + y + " " + strconv.Itoa(burnX(i+1, b.Iteration.Days)) + "," + y + " ")
	}
	return strings.TrimSpace(sb.String())
}

// burnSummary dice lo mismo que la línea, en una frase.
func burnSummary(b boards.Burnup) string {
	if len(b.Days) == 0 {
		return "Todavía no empezó: empieza el " + ui.Fecha(b.Iteration.Start) + "."
	}
	last := b.Days[len(b.Days)-1]
	s := strconv.Itoa(last.Done) + " de " + strconv.Itoa(b.Total) + " hechos al " + ui.Fecha(last.Day) + "."
	if b.After > 0 {
		s += " Y " + plural(b.After, "hecho", "hechos") + " después del último día."
	}
	return s
}
