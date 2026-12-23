package web

// Gráficas de un tablero (docs/diseno/GRAFICAS-DE-TABLERO.md): /{org}/tableros/{n}/graficas. Los permisos son los del tablero;
// las cifras salen solo de los ítems que quien mira puede leer y la página no dice nada de los demás.

import (
	"net/http"
	"strings"

	"jighub/internal/boards"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

const chartFilterMax = 500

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
	vm := vtrabajo.BoardChartsVM{Org: c.Org, Board: c.Board, Base: c.base(), Q: filter.String(), Dims: d.Dimensions()}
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
	vm.Page = s.liteUser(w, r, c.User, "tableros", "Gráficas de "+c.Board.Title, vbase.Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug},
		vbase.Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"}, vbase.Crumb{Label: c.Board.Title, Href: c.base()}, vbase.Crumb{Label: "Gráficas"})
	s.render(w, r, http.StatusOK, vtrabajo.BoardChartsView(vm))
}
