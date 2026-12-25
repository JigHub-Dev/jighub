package boards

// Lectura por tandas: la tabla y las tarjetas de un tablero piden a la base solo los ítems que enseñan. El filtro, el orden,
// los grupos y los totales se hacen en SQL (tanda_sql.go) y tienen que decir lo mismo que Filter.Match, Sort y GroupBy, que
// siguen valiendo para quien lee el tablero entero (CSV, gráficas, cronograma, API): tanda_test.go compara los dos.

import (
	"context"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Head es Load sin los ítems: campos, vistas, reglas y cuántos ítems quedan ocultos. Los ítems se piden después por tandas
// (Table, Cards) o enteros (Fill).
func (s *Service) Head(ctx context.Context, b Board, readable func(projectID uuid.UUID) bool) (*Data, error) {
	if !b.Closed() {
		if err := s.Reconcile(ctx, b); err != nil {
			slog.WarnContext(ctx, "tableros: no se pudo poner al día el tablero", "tablero", b.ID, "error", err)
		}
	}
	d, err := s.loadMeta(ctx, b)
	if err != nil {
		return nil, err
	}
	counts, err := s.q.CountBoardItemsByProject(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	d.visible = []uuid.UUID{}
	for _, c := range counts {
		switch {
		case c.ProjectID == nil:
		case readable == nil || readable(*c.ProjectID):
			d.visible = append(d.visible, *c.ProjectID)
		default:
			d.Hidden += int(c.N)
		}
	}
	return d, nil
}

// Fill lee todos los ítems en unos datos de Head.
func (s *Service) Fill(ctx context.Context, d *Data) error {
	d.Hidden = 0
	return s.loadItems(ctx, d, nil, d.sees)
}

// sees dice si el proyecto es de los que Head dejó ver.
func (d *Data) sees(projectID uuid.UUID) bool { return slices.Contains(d.visible, projectID) }

// ViewQuery es lo que la pantalla tiene puesto: el filtro ya resuelto (CurrentNames, ResolveMe, Mine), el orden y el día.
type ViewQuery struct {
	Filter Filter
	Today  time.Time
	Sort   string // clave de columna o id de campo; vacía es el orden manual
	Desc   bool
}

// TableTranche es lo que enseña una tabla.
type TableTranche struct {
	Items         []Item // las filas, ya filtradas y ordenadas
	Total, Closed int    // de todo lo que pasa el filtro
	Groups        []Group
}

// Table lee las primeras limit filas de la tabla, los totales y, agrupando por group, los grupos con lo de todos sus ítems.
func (s *Service) Table(ctx context.Context, d *Data, q ViewQuery, group string, limit int) (TableTranche, error) {
	var out TableTranche
	sql, err := s.query(ctx, d, q)
	if err != nil {
		return out, err
	}
	page := sql.clone()
	query := page.ranked(q.Sort, q.Desc) + `
SELECT count(*), count(*) FILTER (WHERE NOT is_open),
       coalesce(array_agg(id ORDER BY rn) FILTER (WHERE rn <= ` + page.arg(limit, "bigint") + `), '{}')
FROM r`
	var ids []uuid.UUID
	err = s.pool.QueryRow(ctx, query, page.args...).Scan(&out.Total, &out.Closed, &ids)
	if err != nil {
		return out, err
	}
	if out.Items, err = s.tranche(ctx, d, ids); err != nil {
		return out, err
	}
	rank := make(map[uuid.UUID]int, len(ids))
	for i, id := range ids {
		rank[id] = i
	}
	sort.Slice(out.Items, func(a, b int) bool { return rank[out.Items[a].ID] < rank[out.Items[b].ID] })
	shown := d.GroupBy(out.Items, group)
	if group == "" {
		out.Groups = shown
		out.Groups[0].Total, out.Groups[0].Closed = out.Total, out.Closed
		return out, nil
	}
	rows, err := s.groupRows(ctx, d, q, sql.clone(), group)
	if err != nil {
		return out, err
	}
	out.Groups = d.assembleGroups(group, rows)
	for i := range out.Groups {
		if j := slices.IndexFunc(shown, func(g Group) bool { return g.Key == out.Groups[i].Key }); j >= 0 {
			out.Groups[i].Items = shown[j].Items
		}
	}
	return out, nil
}

// groupRow es lo que la base cuenta de un grupo, en el orden en que sus grupos aparecen en la tabla.
type groupRow struct {
	Key, Title, Color string
	Total, Closed     int
	Estimated         bool // algún ítem tiene estimación
	Effort            float64
	Unestimated       int
}

// assembleGroups pone los grupos como GroupBy: el título, el orden y, por asignado, la carga.
func (d *Data) assembleGroups(key string, rows []groupRow) []Group {
	var groups []Group
	var order []string
	idx := map[string]int{}
	none, numbers := "Sin valor", false
	var field Field
	if id, err := uuid.Parse(key); err == nil {
		if fl, ok := d.Field(id); ok {
			field, none, numbers = fl, "Sin "+strings.ToLower(fl.Name), fl.Kind == KindNumber
			var fixed []Group
			switch fl.Kind {
			case KindSelect:
				for _, o := range fl.Options {
					fixed = append(fixed, Group{Key: o.ID.String(), Title: o.Name, Color: o.Color})
				}
			case KindIteration:
				for _, i := range fl.Iterations {
					fixed = append(fixed, Group{Key: i.ID.String(), Title: i.Title})
				}
			}
			for _, g := range fixed {
				order, idx[g.Key], groups = append(order, g.Key), len(groups), append(groups, g)
			}
		}
	}
	effort, hasEffort := d.EffortField()
	for _, r := range rows {
		title, color := r.Title, r.Color
		switch {
		case field.Kind == KindNumber && r.Key != "":
			n, _ := strconv.ParseFloat(strings.TrimPrefix(r.Key, "n:"), 64)
			title = strconv.FormatFloat(n, 'f', -1, 64)
			r.Key = "n:" + title
		case field.Kind == KindDate && r.Key != "":
			title = strings.TrimPrefix(r.Key, "d:")
		}
		switch key {
		case ColStatus:
			title = "Abiertos"
			if r.Key == "closed" {
				title = "Cerrados"
			}
		case ColAssignees:
			if r.Key == "" {
				title = "Sin asignar"
			}
		case ColLabels:
			if r.Key == "" {
				title = "Sin etiqueta"
			}
		case ColMilestone:
			if r.Key == "" {
				title = "Sin hito"
			}
		case ColProject, ColKind:
			if r.Key == "" {
				title = "Borradores"
			}
		case ColType:
			if r.Key == "" {
				title = "Sin tipo"
			}
		case ColColumn:
			switch r.Key {
			case "":
				title = "Borradores"
			case "closed":
				title = "Cerrados"
			default:
				title = statusTitle(r.Key)
			}
		default:
			if r.Key == "" {
				title = none
			}
		}
		i, ok := idx[r.Key]
		if !ok {
			i = len(groups)
			idx[r.Key] = i
			groups = append(groups, Group{Key: r.Key, Title: title, Color: color})
		}
		g := &groups[i]
		g.Total, g.Closed = r.Total, r.Closed
		g.Items = []Item{{}} // finishGroups quita los grupos sin ítems
		if key != ColAssignees {
			continue
		}
		g.Load = &Load{Open: r.Total - r.Closed, Closed: r.Closed}
		switch {
		case hasEffort:
			g.Load.EffortName = effort.Name
		case r.Estimated:
			g.Load.EffortName = PointsName
		default:
			continue
		}
		g.Load.Effort, g.Load.Unestimated = r.Effort, r.Unestimated
	}
	out := finishGroups(groups, order, d, key)
	if numbers {
		sort.SliceStable(out, func(a, b int) bool { return numberRank(out[a].Key) < numberRank(out[b].Key) })
	}
	for i := range out {
		out[i].Items = nil
	}
	return out
}

// CardsTranche es lo que enseña una vista de tarjetas.
type CardsTranche struct {
	Items         []Item // las primeras de cada columna, en el orden manual
	Total, Closed int    // de todo lo que pasa el filtro
	// Columns va por el id de la opción o iteración; vacío es «sin valor».
	Columns map[string]ColumnTally
	// Projects son los proyectos de los issues que pasan el filtro.
	Projects []uuid.UUID
	Unit     string // lo que se suma en las columnas (EffortName)
}

// ColumnTally cuenta una columna.
type ColumnTally struct {
	All        int     // lo que quien mira puede ver, con o sin filtro
	Matching   int     // lo que pasa el filtro
	RestPoints float64 // el esfuerzo de lo que pasa el filtro y no cabe en la tanda
}

// Cards lee las primeras limit tarjetas de cada columna del campo (nil: ninguna) y lo que cuenta cada una.
func (s *Service) Cards(ctx context.Context, d *Data, q ViewQuery, field *Field, limit int) (CardsTranche, error) {
	out := CardsTranche{Columns: map[string]ColumnTally{}}
	sql, err := s.query(ctx, d, q)
	if err != nil {
		return out, err
	}
	col, join := "''", ""
	if field != nil {
		column := "cv.option_id"
		if field.Kind == KindIteration {
			column = "cv.iteration_id"
		}
		col = "coalesce(" + column + "::text, '')"
		join = " LEFT JOIN board_values cv ON cv.item_id = v.id AND cv.field_id = " + sql.arg(field.ID, "uuid")
	}
	most := sql.arg(limit, "bigint")
	query := baseSQL + `,
c AS (SELECT v.*, ` + col + ` AS col, coalesce(` + sql.cond + `, false) AS hit, ` + sql.effort("v") + ` AS effort FROM v` + join + `),
r AS (SELECT c.*, row_number() OVER (PARTITION BY col, hit ORDER BY position, added_at, id) AS rn FROM c)
SELECT col, count(*), count(*) FILTER (WHERE hit), count(*) FILTER (WHERE hit AND NOT is_open),
       coalesce(sum(effort ORDER BY rn) FILTER (WHERE hit AND rn > ` + most + `), 0),
       coalesce(array_agg(id) FILTER (WHERE hit AND rn <= ` + most + `), '{}'),
       coalesce(bool_or(estimate IS NOT NULL) FILTER (WHERE hit), false),
       coalesce(array_agg(DISTINCT project_id) FILTER (WHERE hit AND project_id IS NOT NULL), '{}')
FROM r GROUP BY col`
	rows, err := s.pool.Query(ctx, query, sql.args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	estimated := false
	for rows.Next() {
		var key string
		var t ColumnTally
		var closed int
		var shown, projects []uuid.UUID
		var est bool
		if err := rows.Scan(&key, &t.All, &t.Matching, &closed, &t.RestPoints, &shown, &est, &projects); err != nil {
			return out, err
		}
		out.Columns[key] = t
		out.Total += t.Matching
		out.Closed += closed
		ids = append(ids, shown...)
		estimated = estimated || est
		for _, p := range projects {
			if !slices.Contains(out.Projects, p) {
				out.Projects = append(out.Projects, p)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if f, ok := d.EffortField(); ok {
		out.Unit = f.Name
	} else if estimated {
		out.Unit = PointsName
	}
	out.Items, err = s.tranche(ctx, d, ids)
	return out, err
}

// tranche lee esos ítems, en el orden manual.
func (s *Service) tranche(ctx context.Context, d *Data, ids []uuid.UUID) ([]Item, error) {
	if len(ids) == 0 {
		return []Item{}, nil
	}
	part := *d
	part.Items = []Item{}
	err := s.loadItems(ctx, &part, ids, d.sees)
	return part.Items, err
}
