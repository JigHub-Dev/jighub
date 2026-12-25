package web

// Los ítems de un tablero en CSV: /{org}/tableros/{n}/csv, con la vista, el filtro y el orden de la pantalla.

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/boards"
	"jighub/internal/web/vistas/vtrabajo"
)

// boardCSVColumns son las columnas del archivo: en una tabla las que se ven; en tarjetas y cronograma las de la tarjeta y los
// campos propios. La referencia (en pantalla va junto al título) siempre es una columna aparte.
func boardCSVColumns(d *boards.Data, view boards.View, cfg boards.ViewConfig) []vtrabajo.ColDef {
	all := allCols(d)
	var cols []vtrabajo.ColDef
	if view.Layout == boards.LayoutTable {
		cols = tableCols(d, cfg)
	} else {
		keys := []string{boards.ColTitle, boards.ColStatus, boards.ColAssignees, boards.ColLabels, boards.ColMilestone, boards.ColType}
		for _, c := range all {
			if c.Field != nil || slices.Contains(keys, c.Key) {
				cols = append(cols, c)
			}
		}
	}
	cols = slices.DeleteFunc(slices.Clone(cols), func(c vtrabajo.ColDef) bool { return c.Key == boards.ColRef })
	return slices.Insert(cols, min(1, len(cols)), vtrabajo.ColDef{Key: boards.ColRef, Label: "Referencia"})
}

// boardCSVCell es el valor de una columna, ya listo para la hoja de cálculo.
func boardCSVCell(it boards.Item, c vtrabajo.ColDef) string {
	switch c.Key {
	case boards.ColTitle:
		return csvText(it.Title)
	case boards.ColRef:
		return csvText(it.Ref())
	case boards.ColStatus:
		switch {
		case it.Draft:
			return ""
		case it.Open():
			return "Abierto"
		}
		return strings.TrimSuffix("Cerrado · "+vtrabajo.ReasonText(it.CloseReason), " · ")
	case boards.ColAssignees:
		names := make([]string, 0, len(it.Assignees))
		for _, a := range it.Assignees {
			if a.Kind == "agent" {
				names = append(names, a.Name+" (agente)")
			} else {
				names = append(names, a.Name)
			}
		}
		return csvText(strings.Join(names, "; "))
	case boards.ColLabels:
		names := make([]string, 0, len(it.Labels))
		for _, l := range it.Labels {
			names = append(names, l.Name)
		}
		return csvText(strings.Join(names, "; "))
	case boards.ColMilestone:
		return csvText(it.Milestone)
	case boards.ColProject:
		return csvText(it.ProjectName)
	case boards.ColType:
		return csvText(it.Type)
	case boards.ColKind:
		if it.Draft {
			return ""
		}
		return vtrabajo.KindLabelEs(it.Kind)
	case boards.ColColumn:
		if it.Draft || !it.Open() {
			return ""
		}
		return boards.StatusTitle(it.Status)
	}
	if c.Field == nil {
		return ""
	}
	v, has := it.Values[c.Field.ID]
	if !has {
		return ""
	}
	switch c.Field.Kind {
	case boards.KindNumber: // lo escribe jighub: un negativo sigue siendo un número
		return vtrabajo.ShowValue(*c.Field, v)
	case boards.KindDate:
		return v.Date.Format(time.DateOnly)
	}
	return csvText(vtrabajo.ShowValue(*c.Field, v))
}

// boardCSV es la descarga. boardReader ya comprobó que se ve el tablero (y la puerta de la organización va delante del mux);
// además pide sesión. Los ítems de proyectos que quien mira no lee no salen ni se cuentan.
func (s *Server) boardCSV(lim *windowLimiter) func(http.ResponseWriter, *http.Request, *boardCtx) {
	return func(w http.ResponseWriter, r *http.Request, c *boardCtx) {
		if c.User == nil {
			s.toLogin(w, r)
			return
		}
		if s.csvThrottled(w, r, lim, *c.User) {
			return
		}
		ctx := r.Context()
		d, err := s.boards.svc.Load(ctx, c.Board, s.boardAccess().Readable(ctx, c.Actor))
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", "Es un fallo nuestro; inténtalo de nuevo.")
			return
		}
		if len(d.Views) == 0 {
			s.fail(w, r, http.StatusConflict, "El tablero no tiene vistas", "Abre los ajustes y crea una.")
			return
		}
		if _, err := s.boardMine(ctx, c, d); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", "Es un fallo nuestro; inténtalo de nuevo.")
			return
		}
		sel := boardSelect(s.boards.svc, r, c, d, today(s))
		items := sel.items(d)
		cols := boardCSVColumns(d, sel.View, sel.Cfg)
		header := make([]string, 0, len(cols)+1)
		for _, cd := range cols {
			header = append(header, csvText(cd.Label))
		}
		header = append(header, "Dirección")
		out := startCSV(w, "tablero-"+c.Org.Slug+"-"+strconv.Itoa(c.Board.Number), header, len(items))
		for _, it := range items {
			row := make([]string, 0, len(header))
			for _, cd := range cols {
				row = append(row, boardCSVCell(it, cd))
			}
			link := it.Path(c.Org.Slug)
			if link != "" {
				link = strings.TrimRight(s.cfg.BaseURL, "/") + link
			}
			out.write(append(row, link))
		}
		out.finish(r)
	}
}
