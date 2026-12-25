package web

import (
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

const tableCap = 500

func allCols(d *boards.Data) []vtrabajo.ColDef {
	var out []vtrabajo.ColDef
	for _, b := range boards.Builtins {
		out = append(out, vtrabajo.ColDef{Key: b.Key, Label: b.Label})
	}
	for i := range d.Fields {
		f := d.Fields[i]
		out = append(out, vtrabajo.ColDef{Key: f.ID.String(), Label: f.Name, Field: &f})
	}
	return out
}

// defaultColumns son las que muestra una tabla recién creada o sin columnas elegidas.
func defaultColumns(d *boards.Data) []string {
	cols := []string{boards.ColTitle, boards.ColStatus, boards.ColAssignees, boards.ColProject}
	for _, f := range d.Fields {
		cols = append(cols, f.ID.String())
	}
	return cols
}

// effectiveConfig mezcla la vista guardada con lo que la persona cambió en la barra (f=1 marca que se envió el formulario).
func effectiveConfig(v boards.View, r *http.Request) (boards.ViewConfig, bool) {
	cfg := v.Config
	q := r.URL.Query()
	if q.Get("f") != "1" {
		return cfg, false
	}
	cfg = boards.ViewConfig{Columns: q["col"], Sort: q.Get("orden"), Desc: q.Get("desc") == "1", Group: q.Get("agrupar"), Filter: strings.TrimSpace(q.Get("q")), Field: q.Get("campo"), Dates: q.Get("fechas"), Start: q.Get("inicio"), Scale: q.Get("escala")}
	if v.Layout != boards.LayoutTable {
		cfg.Columns = v.Config.Columns
	}
	if v.Layout == boards.LayoutTable {
		cfg.Field = v.Config.Field
	}
	if v.Layout != boards.LayoutRoadmap {
		cfg.Dates, cfg.Start, cfg.Scale = v.Config.Dates, v.Config.Start, v.Config.Scale
	}
	if len(cfg.Columns) == 0 {
		cfg.Columns = v.Config.Columns
	}
	a, b := cfg, v.Config
	same := a.Sort == b.Sort && a.Desc == b.Desc && a.Group == b.Group && a.Filter == b.Filter && a.Field == b.Field && a.Dates == b.Dates && a.Start == b.Start && a.Scale == b.Scale && strings.Join(a.Columns, ",") == strings.Join(b.Columns, ",")
	return cfg, !same
}

// boardSelection es lo que la pantalla de un tablero tiene puesto: la vista, lo cambiado en la barra, el filtro ya resuelto y
// el orden. La comparten la página y su descarga en CSV.
type boardSelection struct {
	View  boards.View
	Cfg   boards.ViewConfig
	Dirty bool
	Q, Me string
	Mine  bool
	Query boards.ViewQuery
}

// items son los de d que pasan el filtro, ya ordenados: para quien lee el tablero entero.
func (sel boardSelection) items(d *boards.Data) []boards.Item {
	out := d.Apply(sel.Query.Filter, sel.Query.Today)
	d.Sort(out, sel.Query.Sort, sel.Query.Desc)
	return out
}

// boardSelect pide que d tenga al menos una vista.
func boardSelect(svc *boards.Service, r *http.Request, c *boardCtx, d *boards.Data, now time.Time) boardSelection {
	sel := boardSelection{View: d.Views[0]}
	if v, ok := d.View(d.Default); ok {
		sel.View = v
	}
	if id, err := uuid.Parse(r.URL.Query().Get("v")); err == nil {
		if v, ok := d.View(id); ok {
			sel.View = v
		}
	}
	sel.Cfg, sel.Dirty = effectiveConfig(sel.View, r)
	filter := boards.ParseFilter(sel.Cfg.Filter, d.Fields)
	sel.Q = filter.String() // lo que la persona escribió, antes de cambiar «yo» por su nombre
	if c.User != nil {
		sel.Me = c.conv().Name
		sel.Mine = r.URL.Query().Get("mios") == "1"
	}
	filter = svc.CurrentNames(r.Context(), filter).ResolveMe(sel.Me)
	if sel.Mine {
		filter = filter.Mine(sel.Me)
	}
	sel.Query = boards.ViewQuery{Filter: filter, Today: now}
	if sel.View.Layout == boards.LayoutTable { // el tablero de tarjetas y el cronograma siguen el orden manual
		sel.Query.Sort, sel.Query.Desc = sel.Cfg.Sort, sel.Cfg.Desc
	}
	return sel
}

// tableCols son las columnas visibles de una tabla, en orden y con el título primero.
func tableCols(d *boards.Data, cfg boards.ViewConfig) []vtrabajo.ColDef {
	keys := cfg.Columns
	if len(keys) == 0 {
		keys = defaultColumns(d)
	}
	byKey := map[string]vtrabajo.ColDef{}
	for _, cd := range allCols(d) {
		byKey[cd.Key] = cd
	}
	var cols []vtrabajo.ColDef
	for _, k := range keys {
		if cd, ok := byKey[k]; ok {
			cols = append(cols, cd)
		}
	}
	if len(cols) == 0 || cols[0].Key != boards.ColTitle {
		cols = append([]vtrabajo.ColDef{byKey[boards.ColTitle]}, withoutCol(cols, boards.ColTitle)...)
	}
	return cols
}

func (s *Server) boardPage(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	ctx := r.Context()
	d, err := s.boards.svc.Head(ctx, c.Board, s.boardAccess().Readable(ctx, c.Actor))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", err.Error())
		return
	}
	if len(d.Views) == 0 {
		s.fail(w, r, http.StatusConflict, "El tablero no tiene vistas", "Abre los ajustes y crea una.")
		return
	}
	keep, err := s.boardMine(ctx, c, d)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus vistas", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	now := today(s)
	sel := boardSelect(s.boards.svc, r, c, d, now)
	view, cfg := sel.View, sel.Cfg
	vm := vtrabajo.BoardVM{Org: c.Org, Base: c.base(), Data: d, View: view, Cfg: cfg, Dirty: sel.Dirty, Edit: c.Edit, AllCols: allCols(d), Now: now,
		Q: sel.Q, Me: sel.Me, Mine: sel.Mine, CanKeep: keep}
	if list, err := s.boards.svc.StatusUpdates(ctx, c.Board, 1); err == nil && len(list) > 0 {
		vm.LastStatus = &list[0]
	}
	for _, f := range d.Fields {
		if f.Selectable() {
			vm.Fields = append(vm.Fields, f)
		}
	}
	if c.Edit {
		projects, err := s.boardProjects(ctx, c)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", err.Error())
			return
		}
		for _, p := range projects {
			if !p.IssuesOff {
				vm.AddFrom = append(vm.AddFrom, p)
			}
			if s.authz.Can(ctx, c.Actor, authz.ProjectComment, authz.ProjectRes(p)) {
				vm.Commentable = append(vm.Commentable, p)
			}
		}
	}
	// present son los proyectos de los issues de los que se pueden sacar sugerencias para cambiar en bloque.
	var present []uuid.UUID
	switch view.Layout {
	case boards.LayoutTable:
		vm.Cols = tableCols(d, cfg)
		limit := pageLimit(r, tableCap)
		t, err := s.boards.svc.Table(ctx, d, sel.Query, cfg.Group, limit)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", err.Error())
			return
		}
		vm.Items, vm.Total, vm.Closed, vm.Groups = t.Items, t.Total, t.Closed, t.Groups
		present = projectsOf(t.Items)
		if rest := t.Total - limit; rest > 0 {
			vm.Rest, vm.More = rest, moreHref(r, limit)
		}
		// Agrupado por asignado un ítem sale en varios grupos: ahí no se mueve.
		vm.Reorder = c.Edit && !c.Board.Closed() && cfg.Sort == "" && !cfg.Desc && cfg.Group != boards.ColAssignees
	case boards.LayoutBoard:
		vm.ColField = pickField(vm.Fields, cfg.Field, "")
		limit := columnLimit(r)
		t, err := s.boards.svc.Cards(ctx, d, sel.Query, vm.ColField, limit)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", err.Error())
			return
		}
		vm.Items, vm.Total, vm.Closed, present = t.Items, t.Total, t.Closed, t.Projects
		vm.Island = s.boardIsland(c, d, vm.ColField, vm.Items)
		if vm.ColField != nil {
			vm.Island.Unit = t.Unit
		}
		restColumns(&vm.Island, t.Columns, limit, moreHref(r, limit))
		boardColumns(&vm.Island, c, vm.ColField, t.Columns, vm.Commentable, r.URL.RequestURI())
		vm.Island.Select = c.Edit && !c.Board.Closed()
	case boards.LayoutRoadmap:
		// El cronograma sí lee el tablero entero: la línea de tiempo y las dependencias cruzan todos los ítems.
		if err := s.boards.svc.Fill(ctx, d); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", err.Error())
			return
		}
		vm.Items = sel.items(d)
		vm.Total, vm.Closed = boards.Totals(vm.Items)
		vm.ColField = pickField(vm.Fields, cfg.Field, boards.KindIteration)
		for _, f := range d.Fields {
			if f.Kind == boards.KindDate {
				vm.DateFields = append(vm.DateFields, f)
			}
		}
		// El inicio solo si se eligió; el fin no puede ser ese mismo campo.
		ends := vm.DateFields
		for i := range vm.DateFields {
			if vm.DateFields[i].ID.String() == cfg.Start {
				vm.StartField = &vm.DateFields[i]
				ends = slices.Concat(vm.DateFields[:i], vm.DateFields[i+1:])
				break
			}
		}
		if cfg.Dates != boards.NoDates {
			vm.DateField = pickField(ends, cfg.Dates, boards.KindDate)
		}
		if vm.ColField != nil {
			vm.Road = roadmap(*vm.ColField, vm.Items, now)
		}
		vm.Scale = cfg.Scale
		if vm.Scale != boards.ScaleMonths {
			vm.Scale = boards.ScaleWeeks
		}
		sch := boards.BuildSchedule(d.Items, vm.Items, vm.ColField, vm.StartField, vm.DateField, now)
		limit := columnLimit(r)
		vm.More = moreHref(r, limit)
		vm.SlotsAll, vm.UndatedAll, vm.MilesAll = len(sch.Dated), len(sch.Undated), len(sch.Milestones)
		for _, sl := range sch.Dated {
			if sl.Clashes() {
				vm.Clashes++
			}
		}
		vm.Slots = boards.TrimSlots(sch.Dated, limit, now)
		vm.Undated = sch.Undated[:min(len(sch.Undated), limit)]
		vm.Miles = sch.Milestones[:min(len(sch.Milestones), boards.MaxMilestones)]
		vm.TL = boards.BuildTimeline(timelineInput(vm.Road, vm.Miles, vm.Slots, vm.Scale, now))
	}
	vm.Bulk = s.boardBulk(ctx, c, view.Layout, present, vm.Total, r.URL.RequestURI())
	pg := s.liteUser(w, r, c.User, "tableros", c.Board.Title, vbase.Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug}, vbase.Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"}, vbase.Crumb{Label: c.Board.Title})
	vm.Page = pg
	s.render(w, r, http.StatusOK, vtrabajo.BoardView(vm))
}

func withoutCol(cols []vtrabajo.ColDef, key string) []vtrabajo.ColDef {
	out := cols[:0:0]
	for _, c := range cols {
		if c.Key != key {
			out = append(out, c)
		}
	}
	return out
}

// pickField elige el campo pedido por id; si no hay o no existe, el primero del tipo (o de cualquier tipo si kind está vacío).
func pickField(fs []boards.Field, id, kind string) *boards.Field {
	for i := range fs {
		if fs[i].ID.String() == id && (kind == "" || fs[i].Kind == kind) {
			return &fs[i]
		}
	}
	for i := range fs {
		if kind == "" || fs[i].Kind == kind {
			return &fs[i]
		}
	}
	return nil
}

// cardValue es un campo propio en el pie de una tarjeta: «Prioridad: Alta», pero «Iteración 2» sin repetir el nombre del campo.
func cardValue(f boards.Field, v boards.Value) string {
	t := vtrabajo.ShowValue(f, v)
	if t == "" || strings.HasPrefix(t, f.Name+" ") {
		return t
	}
	return f.Name + ": " + t
}

// boardIsland arma lo que lee la isla del tablero: una columna por opción (o iteración) y una última «sin valor».
func (s *Server) boardIsland(c *boardCtx, d *boards.Data, f *boards.Field, items []boards.Item) vtrabajo.BoardData {
	data := vtrabajo.BoardData{Mode: "campo", Move: c.base() + "/items", Can: c.Edit, Order: true, Cols: []vtrabajo.BoardCol{}, Cards: []vtrabajo.BoardCard{}}
	if f == nil {
		return data
	}
	data.Group = f.ID.String()
	data.Unit = d.EffortName(items)
	switch f.Kind {
	case boards.KindSelect:
		for _, o := range f.Options {
			data.Cols = append(data.Cols, vtrabajo.BoardCol{ID: o.ID.String(), Title: o.Name, Hint: o.Description})
		}
	case boards.KindIteration:
		for _, it := range f.Iterations {
			data.Cols = append(data.Cols, vtrabajo.BoardCol{ID: it.ID.String(), Title: it.Title, Hint: vtrabajo.DayRange(it.Start, it.End())})
		}
	}
	data.Cols = append(data.Cols, vtrabajo.BoardCol{ID: "", Title: "Sin " + strings.ToLower(f.Name)})
	for _, it := range items {
		k := vtrabajo.BoardCard{ID: it.ID.String(), Ref: it.Ref(), Title: it.Title, Kind: it.Kind, Href: it.Path(c.Org.Slug), Closed: !it.Open(), Milestone: it.Milestone,
			Labels: []string{}, Colors: []string{}, Assignees: []string{}, Agents: []bool{}, Extras: []string{}}
		if it.Draft {
			k.Kind = "borrador"
		}
		if !it.Open() {
			k.Reason = vtrabajo.ReasonText(it.CloseReason)
		}
		if it.Type != "" {
			k.Extras = append(k.Extras, it.Type)
		}
		if it.EstimateLabel != "" {
			k.Extras = append(k.Extras, issues.EstimateText(it.EstimateLabel))
		}
		if v, ok := d.EffortOf(it); ok {
			k.Points = v
		}
		for _, l := range it.Labels {
			k.Labels = append(k.Labels, l.Name)
			k.Colors = append(k.Colors, l.Color)
		}
		for _, a := range it.Assignees {
			k.Assignees = append(k.Assignees, a.Name)
			k.Agents = append(k.Agents, a.Kind == "agent")
		}
		if v, ok := it.Values[f.ID]; ok {
			if f.Kind == boards.KindSelect {
				k.Col = v.OptionID.String()
			} else {
				k.Col = v.IterationID.String()
			}
		}
		for _, o := range d.Fields {
			if o.ID == f.ID {
				continue
			}
			if v, ok := it.Values[o.ID]; ok {
				if t := cardValue(o, v); t != "" {
					k.Extras = append(k.Extras, t)
				}
			}
		}
		data.Cards = append(data.Cards, k)
	}
	return data
}

// projectsOf son los proyectos de los issues de esos ítems.
func projectsOf(items []boards.Item) []uuid.UUID {
	var out []uuid.UUID
	for _, it := range items {
		if !it.Draft && !slices.Contains(out, it.ProjectID) {
			out = append(out, it.ProjectID)
		}
	}
	return out
}

// restColumns anota en cada columna de la tanda cuántas tarjetas faltan y cuánto suman.
func restColumns(data *vtrabajo.BoardData, columns map[string]boards.ColumnTally, limit int, more string) {
	for i := range data.Cols {
		if t := columns[data.Cols[i].ID]; t.Matching > limit {
			data.Cols[i].Rest, data.Cols[i].More, data.Cols[i].RestPoints = t.Matching-limit, more, t.RestPoints
		}
	}
}

// capColumns deja en cada columna las primeras limit tarjetas (en el orden de la vista) y anota en la columna cuántas faltan.
func capColumns(data *vtrabajo.BoardData, limit int, more string) {
	shown := map[string]int{}
	rest := map[string]int{}
	restPoints := map[string]float64{}
	kept := data.Cards[:0]
	for _, k := range data.Cards {
		if shown[k.Col] < limit {
			shown[k.Col]++
			kept = append(kept, k)
		} else {
			rest[k.Col]++
			restPoints[k.Col] += k.Points
		}
	}
	data.Cards = kept
	for i := range data.Cols {
		if n := rest[data.Cols[i].ID]; n > 0 {
			data.Cols[i].Rest, data.Cols[i].More = n, more
			data.Cols[i].RestPoints = restPoints[data.Cols[i].ID]
		}
	}
}

func roadmap(f boards.Field, items []boards.Item, now time.Time) []vtrabajo.RoadRow {
	its := append([]boards.Iteration(nil), f.Iterations...)
	sort.Slice(its, func(a, b int) bool { return its[a].Start.Before(its[b].Start) })
	idx := map[uuid.UUID]int{}
	var rows []vtrabajo.RoadRow
	for _, it := range its {
		idx[it.ID] = len(rows)
		rows = append(rows, vtrabajo.RoadRow{Title: it.Title, Start: it.Start, End: it.End(), Current: it.Contains(now)})
	}
	none := vtrabajo.RoadRow{Title: "Sin " + strings.ToLower(f.Name)}
	for _, it := range items {
		row := &none
		if v, ok := it.Values[f.ID]; ok {
			if i, ok := idx[v.IterationID]; ok {
				row = &rows[i]
			}
		}
		row.Total++
		if !it.Open() {
			row.Closed++
		}
	}
	if none.Total > 0 {
		rows = append(rows, none)
	}
	return rows
}

// slotNote es lo que se avisa de un ítem, en una línea: si está vencido y a qué espera.
func slotNote(sl boards.Slot) string {
	var parts []string
	if sl.From == boards.FromStart {
		parts = append(parts, "empieza ese día, sin fin")
	}
	if sl.Inverted {
		parts = append(parts, "el inicio es posterior al fin")
	}
	if sl.Late {
		parts = append(parts, "vencido")
	}
	if len(sl.Waits) > 0 {
		var refs []string
		for _, w := range sl.Waits[:min(len(sl.Waits), boards.MaxWaits)] {
			t := "#" + strconv.Itoa(w.Number)
			if w.After {
				t += " (acaba después)"
			} else if w.Before {
				t += " (empieza antes de que acabe)"
			}
			refs = append(refs, t)
		}
		t := "espera a " + strings.Join(refs, ", ")
		if n := len(sl.Waits) - boards.MaxWaits; n > 0 {
			t += " y " + strconv.Itoa(n) + " más"
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, "; ")
}

func timelineInput(road []vtrabajo.RoadRow, miles []boards.DueMilestone, slots []boards.Slot, scale string, now time.Time) boards.TimelineInput {
	in := boards.TimelineInput{Scale: scale, Today: now}
	for _, r := range road {
		if !r.Start.IsZero() {
			in.Spans = append(in.Spans, boards.TLSpan{Title: r.Title, Start: r.Start, End: r.End, Current: r.Current, Total: r.Total, Closed: r.Closed})
		}
	}
	for _, m := range miles {
		in.Marks = append(in.Marks, boards.TLPoint{Title: m.ProjectSlug + " · " + m.Title, Date: m.Due})
	}
	for _, sl := range slots {
		it := boards.TLItem{Title: vtrabajo.MarkTitle(sl.Item), Note: slotNote(sl), BarStart: sl.BarStart, BarEnd: sl.BarEnd, Mark: sl.Mark}
		if !sl.Item.Draft {
			// Un issue solo espera a otros de su proyecto, así que quien ve una punta de la flecha puede leer la otra.
			key := func(n int) string { return sl.Item.ProjectID.String() + "/" + strconv.Itoa(n) }
			it.Key = key(sl.Item.Number)
			for _, w := range sl.Waits[:min(len(sl.Waits), boards.MaxWaits)] {
				it.Waits = append(it.Waits, boards.TLWait{Key: key(w.Number), Conflict: w.Clashes()})
			}
		}
		in.Items = append(in.Items, it)
	}
	return in
}

// ---------- búsqueda para añadir ----------

func (s *Server) boardSearch(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	vm := vtrabajo.BoardSearchVM{Base: c.base(), Q: q, OnBoard: map[string]bool{}}
	if q != "" {
		projects, err := s.boardProjects(ctx, c)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar", err.Error())
			return
		}
		ms, err := s.boards.svc.SearchIssues(ctx, projects, q, 15)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar", err.Error())
			return
		}
		vm.Results = ms
		if d, err := s.boards.svc.Load(ctx, c.Board, nil); err == nil {
			for _, it := range d.Items {
				if !it.Draft {
					vm.OnBoard[it.Ref()] = true
				}
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vtrabajo.BoardSearchResults(vm))
}

// ---------- ajustes ----------

func (s *Server) boardSettings(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	d, err := s.boards.svc.Load(r.Context(), c.Board, nil)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", err.Error())
		return
	}
	vm := vtrabajo.BoardSettingsVM{Org: c.Org, Base: c.base(), Data: d, Board: c.Board, CanPublish: s.mayPublishBoard(r.Context(), c.User, c.Org.ID)}
	for _, f := range d.Fields {
		if f.Kind == boards.KindSelect {
			vm.SelectFields = append(vm.SelectFields, f)
		}
	}
	if vm.Archived, err = s.boards.svc.Archived(r.Context(), c.Board, s.boardAccess().Readable(r.Context(), c.Actor)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	vm.Page = s.liteUser(w, r, c.User, "tableros", "Ajustes de "+c.Board.Title, vbase.Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug}, vbase.Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"},
		vbase.Crumb{Label: c.Board.Title, Href: c.base()}, vbase.Crumb{Label: "Ajustes"})
	s.render(w, r, http.StatusOK, vtrabajo.BoardSettingsView(vm))
}

// itemUnarchive devuelve a las vistas un issue archivado, si quien lo pide puede leer su proyecto.
func (s *Server) itemUnarchive(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	list, err := s.boards.svc.Archived(r.Context(), c.Board, s.boardAccess().Readable(r.Context(), c.Actor))
	if err == nil && !slices.ContainsFunc(list, func(a boards.Archived) bool { return a.ItemID == id }) {
		err = boards.ErrItem
	}
	if err == nil {
		err = s.boards.svc.Unarchive(r.Context(), c.Board, id)
	}
	s.boardDone(w, r, c, err, "Devuelto al tablero.")
}
