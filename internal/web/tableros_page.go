package web

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// ColDef es una columna de la tabla: una integrada (Field nil) o un campo propio.
type ColDef struct {
	Key   string
	Label string
	Field *boards.Field
}

// RoadRow es una fila de la hoja de ruta: una iteración (o «sin iteración») con sus ítems.
type RoadRow struct {
	Title   string
	Start   time.Time
	End     time.Time
	Current bool
	Items   []boards.Item
	Total   int
	Closed  int
	Rest    int // ítems de la fila que no se listan (tope.go)
}

// RoadMark es un ítem con fecha en el campo de hitos de la hoja de ruta.
type RoadMark struct {
	Date time.Time
	Item boards.Item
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

	// Hoja de ruta: las filas por iteración (la lista), la línea de tiempo y los ítems con fecha.
	Road       []RoadRow
	MarksRest  int    // hitos con fecha que no se listan (tope.go)
	More       string // «Mostrar más» de la hoja de ruta; vacío en el máximo
	TL         boards.Timeline
	Marks      []RoadMark
	DateField  *boards.Field  // campo de fecha de los hitos; nil si no hay o se quitaron
	DateFields []boards.Field // los campos de fecha del tablero
	Scale      string         // weeks | months

	Commentable []store.Project
	Now         time.Time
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
	cfg = boards.ViewConfig{Columns: q["col"], Sort: q.Get("orden"), Desc: q.Get("desc") == "1", Group: q.Get("agrupar"), Filter: strings.TrimSpace(q.Get("q")), Field: q.Get("campo"), Dates: q.Get("fechas"), Scale: q.Get("escala")}
	if v.Layout != boards.LayoutTable {
		cfg.Columns = v.Config.Columns
	}
	if v.Layout == boards.LayoutTable {
		cfg.Field = v.Config.Field
	}
	if v.Layout != boards.LayoutRoadmap {
		cfg.Dates, cfg.Scale = v.Config.Dates, v.Config.Scale
	}
	if len(cfg.Columns) == 0 {
		cfg.Columns = v.Config.Columns
	}
	a, b := cfg, v.Config
	same := a.Sort == b.Sort && a.Desc == b.Desc && a.Group == b.Group && a.Filter == b.Filter && a.Field == b.Field && a.Dates == b.Dates && a.Scale == b.Scale && strings.Join(a.Columns, ",") == strings.Join(b.Columns, ",")
	return cfg, !same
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
	view := d.Views[0]
	if id, err := uuid.Parse(r.URL.Query().Get("v")); err == nil {
		if v, ok := d.View(id); ok {
			view = v
		}
	}
	cfg, dirty := effectiveConfig(view, r)
	now := today(s)
	vm := BoardVM{Org: c.Org, Base: c.base(), Data: d, View: view, Cfg: cfg, Dirty: dirty, Edit: c.Edit, AllCols: allCols(d), Now: now}
	filter := boards.ParseFilter(cfg.Filter, d.Fields)
	vm.Q = filter.String() // lo que la persona escribió, antes de cambiar «yo» por su nombre
	if c.User != nil {
		vm.Me = c.conv().Name
		vm.Mine = r.URL.Query().Get("mios") == "1"
	}
	filter = filter.ResolveMe(vm.Me)
	if vm.Mine {
		filter = filter.Mine(vm.Me)
	}
	vm.Items = d.Apply(filter, now)
	sortKey, desc := cfg.Sort, cfg.Desc
	if view.Layout != boards.LayoutTable {
		sortKey, desc = "", false // el tablero de tarjetas y la hoja de ruta siguen el orden manual
	}
	d.Sort(vm.Items, sortKey, desc)
	vm.Total, vm.Closed = boards.Totals(vm.Items)
	for _, f := range d.Fields {
		if f.Selectable() {
			vm.Fields = append(vm.Fields, f)
		}
	}
	if c.Edit {
		for _, p := range s.readableProjects(ctx, c) {
			if s.authz.Can(ctx, c.Actor, authz.ProjectComment, authz.ProjectRes(p)) {
				vm.Commentable = append(vm.Commentable, p)
			}
		}
	}
	switch view.Layout {
	case boards.LayoutTable:
		keys := cfg.Columns
		if len(keys) == 0 {
			keys = defaultColumns(d)
		}
		byKey := map[string]ColDef{}
		for _, cd := range vm.AllCols {
			byKey[cd.Key] = cd
		}
		for _, k := range keys {
			if cd, ok := byKey[k]; ok {
				vm.Cols = append(vm.Cols, cd)
			}
		}
		if len(vm.Cols) == 0 || vm.Cols[0].Key != boards.ColTitle {
			vm.Cols = append([]ColDef{byKey[boards.ColTitle]}, withoutCol(vm.Cols, boards.ColTitle)...)
		}
		if len(vm.Items) > tableCap {
			vm.Items, vm.Capped = vm.Items[:tableCap], true
		}
		vm.Groups = d.GroupBy(vm.Items, cfg.Group)
	case boards.LayoutBoard:
		vm.ColField = pickField(vm.Fields, cfg.Field, "")
		vm.Island = s.boardIsland(c, d, vm.ColField, vm.Items)
		capColumns(&vm.Island, columnLimit(r), moreHref(r, columnLimit(r)))
	case boards.LayoutRoadmap:
		vm.ColField = pickField(vm.Fields, cfg.Field, boards.KindIteration)
		for _, f := range d.Fields {
			if f.Kind == boards.KindDate {
				vm.DateFields = append(vm.DateFields, f)
			}
		}
		if cfg.Dates != boards.NoDates {
			vm.DateField = pickField(vm.DateFields, cfg.Dates, boards.KindDate)
		}
		if vm.ColField != nil {
			vm.Road = roadmap(*vm.ColField, vm.Items, now)
		}
		vm.Marks = roadMarks(vm.DateField, vm.Items)
		vm.Scale = cfg.Scale
		if vm.Scale != boards.ScaleMonths {
			vm.Scale = boards.ScaleWeeks
		}
		vm.TL = boards.BuildTimeline(timelineInput(vm.Road, vm.Marks, vm.Scale, now))
		// La línea de tiempo cuenta todo; las listas de debajo se topan (tope.go).
		limit := columnLimit(r)
		vm.More = moreHref(r, limit)
		for i := range vm.Road {
			if n := len(vm.Road[i].Items) - limit; n > 0 {
				vm.Road[i].Items, vm.Road[i].Rest = vm.Road[i].Items[:limit], n
			}
		}
		if n := len(vm.Marks) - limit; n > 0 {
			vm.Marks, vm.MarksRest = vm.Marks[:limit], n
		}
	}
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
	kept := data.Cards[:0]
	for _, k := range data.Cards {
		if shown[k.Col] < limit {
			shown[k.Col]++
			kept = append(kept, k)
		} else {
			rest[k.Col]++
		}
	}
	data.Cards = kept
	for i := range data.Cols {
		if n := rest[data.Cols[i].ID]; n > 0 {
			data.Cols[i].Rest, data.Cols[i].More = n, more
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
		row.Items = append(row.Items, it)
	}
	for i := range rows {
		rows[i].Total, rows[i].Closed = boards.Totals(rows[i].Items)
	}
	none.Total, none.Closed = boards.Totals(none.Items)
	if none.Total > 0 {
		rows = append(rows, none)
	}
	return rows
}

// roadMarks son los ítems que tienen fecha en el campo de hitos, de la más próxima a la más lejana.
func roadMarks(f *boards.Field, items []boards.Item) []RoadMark {
	if f == nil {
		return nil
	}
	var out []RoadMark
	for _, it := range items {
		if v, ok := it.Values[f.ID]; ok && !v.Date.IsZero() {
			out = append(out, RoadMark{Date: v.Date, Item: it})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Date.Before(out[b].Date) })
	return out
}

// markTitle es cómo se nombra un ítem en una fila de la línea de tiempo: «acuario#12 Título», o el título de un borrador.
func markTitle(it boards.Item) string {
	if it.Draft {
		return it.Title
	}
	return it.Ref() + " " + it.Title
}

func timelineInput(road []RoadRow, marks []RoadMark, scale string, now time.Time) boards.TimelineInput {
	in := boards.TimelineInput{Scale: scale, Today: now}
	for _, r := range road {
		if !r.Start.IsZero() {
			in.Spans = append(in.Spans, boards.TLSpan{Title: r.Title, Start: r.Start, End: r.End, Current: r.Current, Total: r.Total, Closed: r.Closed})
		}
	}
	for _, m := range marks {
		in.Marks = append(in.Marks, boards.TLPoint{Title: markTitle(m.Item), Date: m.Date})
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
	vm.Page = s.liteUser(w, r, c.User, "tableros", "Ajustes de "+c.Board.Title, Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug}, Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"},
		Crumb{Label: c.Board.Title, Href: c.base()}, Crumb{Label: "Ajustes"})
	s.render(w, r, http.StatusOK, boardSettingsView(vm))
}
