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
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// ColDef es una columna de la tabla: una integrada (Field nil) o un campo propio.
type ColDef struct {
	Key   string
	Label string
	Field *boards.Field
}

// RoadRow es una iteración del cronograma (o «sin iteración») con su avance.
type RoadRow struct {
	Title   string
	Start   time.Time
	End     time.Time
	Current bool
	Total   int
	Closed  int
}

// BoardVM es el dato de la página de un tablero con una vista elegida.
type BoardVM struct {
	Page
	Org  store.Organization
	Base string
	Data *boards.Data
	View boards.View
	Cfg  boards.ViewConfig
	// Dirty dice que la pantalla muestra algo que la vista guardada no tiene (se ofrece «Guardar en la vista»).
	Dirty bool
	Edit  bool
	Q     string
	// Mine dice que la pantalla muestra solo los ítems de quien mira («Mis ítems»); Me es su nombre. No se guarda en la vista.
	Mine bool
	Me   string
	// LastStatus es el último informe de estado, si lo hay (tableros_informes.go).
	LastStatus *boards.StatusUpdate

	Items  []boards.Item // los que pasan el filtro, ya ordenados
	Total  int
	Closed int
	Capped bool

	Cols    []ColDef // visibles, en orden
	AllCols []ColDef // todas las posibles, para el selector de columnas
	Groups  []boards.Group

	// Vista tablero.
	ColField *boards.Field
	Island   BoardData
	Fields   []boards.Field // campos de selección o iteración (para elegir columnas)

	// Cronograma: el avance por iteración, la línea de tiempo, los ítems por fecha y sin ella (topados) y los hitos.
	Road       []RoadRow
	More       string // «Mostrar más» del cronograma; vacío en el máximo
	TL         boards.Timeline
	Slots      []boards.Slot
	Clashes    int // ítems cuyas fechas contradicen una dependencia
	SlotsAll   int // ítems con fecha antes del tope
	Undated    []boards.Slot
	UndatedAll int
	Miles      []boards.DueMilestone
	MilesAll   int
	StartField *boards.Field  // campo de fecha de inicio de cada ítem; nil si no se eligió
	DateField  *boards.Field  // campo de fecha (fin) de cada ítem; nil si no hay o se quitó
	DateFields []boards.Field // los campos de fecha del tablero
	Scale      string         // weeks | months

	Commentable []store.Project
	// AddFrom son los proyectos de los que se puede añadir por búsqueda (los que se leen y tienen issues).
	AddFrom []store.Project
	Now     time.Time

	// Reorder deja mover las filas de la tabla: se puede cambiar el tablero y la tabla está en el orden manual.
	Reorder bool

	// Bulk es la barra para cambiar varios ítems marcados; nil si no se puede marcar.
	Bulk *tbBulkVM

	// CanKeep dice que quien mira guarda vistas suyas en este tablero (boards.Access.CanKeepViews).
	CanKeep bool
}

const tableCap = 500

func allCols(d *boards.Data) []ColDef {
	var out []ColDef
	for _, b := range boards.Builtins {
		out = append(out, ColDef{Key: b.Key, Label: b.Label})
	}
	for i := range d.Fields {
		f := d.Fields[i]
		out = append(out, ColDef{Key: f.ID.String(), Label: f.Name, Field: &f})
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

// boardSelection es lo que la pantalla de un tablero tiene puesto: la vista, lo cambiado en la barra y los ítems que pasan, ya
// ordenados. La comparten la página y su descarga en CSV.
type boardSelection struct {
	View  boards.View
	Cfg   boards.ViewConfig
	Dirty bool
	Q, Me string
	Mine  bool
	Items []boards.Item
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
	sel.Items = d.Apply(filter, now)
	sortKey, desc := sel.Cfg.Sort, sel.Cfg.Desc
	if sel.View.Layout != boards.LayoutTable {
		sortKey, desc = "", false // el tablero de tarjetas y el cronograma siguen el orden manual
	}
	d.Sort(sel.Items, sortKey, desc)
	return sel
}

// tableCols son las columnas visibles de una tabla, en orden y con el título primero.
func tableCols(d *boards.Data, cfg boards.ViewConfig) []ColDef {
	keys := cfg.Columns
	if len(keys) == 0 {
		keys = defaultColumns(d)
	}
	byKey := map[string]ColDef{}
	for _, cd := range allCols(d) {
		byKey[cd.Key] = cd
	}
	var cols []ColDef
	for _, k := range keys {
		if cd, ok := byKey[k]; ok {
			cols = append(cols, cd)
		}
	}
	if len(cols) == 0 || cols[0].Key != boards.ColTitle {
		cols = append([]ColDef{byKey[boards.ColTitle]}, withoutCol(cols, boards.ColTitle)...)
	}
	return cols
}

func (s *Server) boardPage(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	ctx := r.Context()
	d, err := s.boards.svc.Load(ctx, c.Board, s.boardAccess().Readable(ctx, c.Actor))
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
	vm := BoardVM{Org: c.Org, Base: c.base(), Data: d, View: view, Cfg: cfg, Dirty: sel.Dirty, Edit: c.Edit, AllCols: allCols(d), Now: now,
		Q: sel.Q, Me: sel.Me, Mine: sel.Mine, Items: sel.Items, CanKeep: keep}
	vm.Total, vm.Closed = boards.Totals(vm.Items)
	if list, err := s.boards.svc.StatusUpdates(ctx, c.Board, 1); err == nil && len(list) > 0 {
		vm.LastStatus = &list[0]
	}
	for _, f := range d.Fields {
		if f.Selectable() {
			vm.Fields = append(vm.Fields, f)
		}
	}
	if c.Edit {
		for _, p := range s.readableProjects(ctx, c) {
			if !p.IssuesOff {
				vm.AddFrom = append(vm.AddFrom, p)
			}
			if s.authz.Can(ctx, c.Actor, authz.ProjectComment, authz.ProjectRes(p)) {
				vm.Commentable = append(vm.Commentable, p)
			}
		}
	}
	switch view.Layout {
	case boards.LayoutTable:
		vm.Cols = tableCols(d, cfg)
		if len(vm.Items) > tableCap {
			vm.Items, vm.Capped = vm.Items[:tableCap], true
		}
		vm.Groups = d.GroupBy(vm.Items, cfg.Group)
		// Agrupado por asignado un ítem sale en varios grupos: ahí no se mueve.
		vm.Reorder = c.Edit && !c.Board.Closed() && cfg.Sort == "" && !cfg.Desc && cfg.Group != boards.ColAssignees
	case boards.LayoutBoard:
		vm.ColField = pickField(vm.Fields, cfg.Field, "")
		vm.Island = s.boardIsland(c, d, vm.ColField, vm.Items)
		capColumns(&vm.Island, columnLimit(r), moreHref(r, columnLimit(r)))
		boardColumns(&vm.Island, c, d, vm.ColField, vm.Items, vm.Commentable, r.URL.RequestURI())
		vm.Island.Select = c.Edit && !c.Board.Closed()
	case boards.LayoutRoadmap:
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
	vm.Bulk = s.boardBulk(ctx, c, view.Layout, vm.Items, r.URL.RequestURI())
	pg := s.liteUser(w, r, c.User, "tableros", c.Board.Title, Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug}, Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"}, Crumb{Label: c.Board.Title})
	vm.Page = pg
	s.render(w, r, http.StatusOK, boardView(vm))
}

func withoutCol(cols []ColDef, key string) []ColDef {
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

// showValue es el valor de un campo propio escrito en palabras.
func showValue(f boards.Field, v boards.Value) string {
	switch f.Kind {
	case boards.KindText:
		return v.Text
	case boards.KindNumber:
		return strconv.FormatFloat(v.Number, 'f', -1, 64)
	case boards.KindDate:
		return ui.Fecha(v.Date)
	case boards.KindSelect:
		if o, ok := f.Option(v.OptionID); ok {
			return o.Name
		}
	case boards.KindIteration:
		if i, ok := f.Iteration(v.IterationID); ok {
			return i.Title
		}
	}
	return ""
}

// cardValue es un campo propio en el pie de una tarjeta: «Prioridad: Alta», pero «Iteración 2» sin repetir el nombre del campo.
func cardValue(f boards.Field, v boards.Value) string {
	t := showValue(f, v)
	if t == "" || strings.HasPrefix(t, f.Name+" ") {
		return t
	}
	return f.Name + ": " + t
}

func dayRange(a, b time.Time) string {
	m := func(t time.Time) string {
		return strconv.Itoa(t.Day()) + " " + []string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}[t.Month()-1]
	}
	if a.Year() != b.Year() {
		return m(a) + " " + strconv.Itoa(a.Year()) + " – " + m(b) + " " + strconv.Itoa(b.Year())
	}
	return m(a) + " – " + m(b) + " " + strconv.Itoa(b.Year())
}

// boardIsland arma lo que lee la isla del tablero: una columna por opción (o iteración) y una última «sin valor».
func (s *Server) boardIsland(c *boardCtx, d *boards.Data, f *boards.Field, items []boards.Item) BoardData {
	data := BoardData{Mode: "campo", Move: c.base() + "/items", Can: c.Edit, Order: true}
	if f == nil {
		return data
	}
	data.Group = f.ID.String()
	data.Unit = d.EffortName(items)
	switch f.Kind {
	case boards.KindSelect:
		for _, o := range f.Options {
			data.Cols = append(data.Cols, BoardCol{ID: o.ID.String(), Title: o.Name, Hint: o.Description})
		}
	case boards.KindIteration:
		for _, it := range f.Iterations {
			data.Cols = append(data.Cols, BoardCol{ID: it.ID.String(), Title: it.Title, Hint: dayRange(it.Start, it.End())})
		}
	}
	data.Cols = append(data.Cols, BoardCol{ID: "", Title: "Sin " + strings.ToLower(f.Name)})
	for _, it := range items {
		k := BoardCard{ID: it.ID.String(), Ref: it.Ref(), Title: it.Title, Kind: it.Kind, Href: it.Path(c.Org.Slug), Closed: !it.Open(), Milestone: it.Milestone,
			Labels: []string{}, Colors: []string{}, Assignees: []string{}, Agents: []bool{}, Extras: []string{}}
		if it.Draft {
			k.Kind = "borrador"
		}
		if !it.Open() {
			k.Reason = reasonText(it.CloseReason)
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

// capColumns deja en cada columna las primeras limit tarjetas (en el orden de la vista) y anota en la columna cuántas faltan.
func capColumns(data *BoardData, limit int, more string) {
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

func reasonText(r string) string {
	switch r {
	case "not_planned":
		return "no se hará"
	case "duplicate":
		return "duplicado"
	case "resolved":
		return "resuelto"
	}
	return ""
}

func roadmap(f boards.Field, items []boards.Item, now time.Time) []RoadRow {
	its := append([]boards.Iteration(nil), f.Iterations...)
	sort.Slice(its, func(a, b int) bool { return its[a].Start.Before(its[b].Start) })
	idx := map[uuid.UUID]int{}
	var rows []RoadRow
	for _, it := range its {
		idx[it.ID] = len(rows)
		rows = append(rows, RoadRow{Title: it.Title, Start: it.Start, End: it.End(), Current: it.Contains(now)})
	}
	none := RoadRow{Title: "Sin " + strings.ToLower(f.Name)}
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

// markTitle es cómo se nombra un ítem en una fila de la línea de tiempo: «acuario#12 Título», o el título de un borrador.
func markTitle(it boards.Item) string {
	if it.Draft {
		return it.Title
	}
	return it.Ref() + " " + it.Title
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

func timelineInput(road []RoadRow, miles []boards.DueMilestone, slots []boards.Slot, scale string, now time.Time) boards.TimelineInput {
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
		it := boards.TLItem{Title: markTitle(sl.Item), Note: slotNote(sl), BarStart: sl.BarStart, BarEnd: sl.BarEnd, Mark: sl.Mark}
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

// BoardSearchVM es el fragmento de resultados de «Añadir ítems».
type BoardSearchVM struct {
	Base    string
	Q       string
	Results []boards.Match
	OnBoard map[string]bool
}

func (s *Server) boardSearch(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	vm := BoardSearchVM{Base: c.base(), Q: q, OnBoard: map[string]bool{}}
	if q != "" {
		ms, err := s.boards.svc.SearchIssues(ctx, s.readableProjects(ctx, c), q, 15)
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
	s.render(w, r, http.StatusOK, boardSearchResults(vm))
}

// ---------- ajustes ----------

// BoardSettingsVM es el dato de la página de ajustes del tablero.
type BoardSettingsVM struct {
	Page
	Org   store.Organization
	Base  string
	Data  *boards.Data
	Board boards.Board
	// SelectFields son los campos de selección (los únicos que una regla puede cambiar).
	SelectFields []boards.Field
	CanPublish   bool
	// Archived son los últimos issues archivados que quien mira puede leer.
	Archived []boards.Archived
}

func (s *Server) boardSettings(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	d, err := s.boards.svc.Load(r.Context(), c.Board, nil)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", err.Error())
		return
	}
	vm := BoardSettingsVM{Org: c.Org, Base: c.base(), Data: d, Board: c.Board, CanPublish: s.mayPublishBoard(r.Context(), c.User, c.Org.ID)}
	for _, f := range d.Fields {
		if f.Kind == boards.KindSelect {
			vm.SelectFields = append(vm.SelectFields, f)
		}
	}
	if vm.Archived, err = s.boards.svc.Archived(r.Context(), c.Board, s.boardAccess().Readable(r.Context(), c.Actor)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el tablero", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	vm.Page = s.liteUser(w, r, c.User, "tableros", "Ajustes de "+c.Board.Title, Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug}, Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"},
		Crumb{Label: c.Board.Title, Href: c.base()}, Crumb{Label: "Ajustes"})
	s.render(w, r, http.StatusOK, boardSettingsView(vm))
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
