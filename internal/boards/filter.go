package boards

import (
	"context"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/issues"
	"jighub/internal/labels"
)

// Filter es el filtro de una vista: la sintaxis de búsqueda de issues (`is:open etiqueta:bug asignado:ana hito:v1 texto`)
// más `campo:valor` para los campos propios (`prioridad:alta`, `iteración:@actual`, `puntos:>3`, `entrega:2027-01-01..2027-02-01`),
// `no:campo` (sin valor), `proyecto:acuario` y `is:borrador`. Un valor con espacios va entre comillas.
type Filter struct {
	Query    issues.Query
	Projects []string
	Drafts   string // "" (todo) | "only" | "none"
	Fields   []FieldCond
}

// FieldCond es una condición sobre un campo propio.
type FieldCond struct {
	Field string // nombre tal como lo escribió la persona
	Value string // vacío con Empty
	Empty bool   // no:campo
}

func splitTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inq := false
	for _, r := range s {
		switch {
		case r == '"':
			inq = !inq
			cur.WriteRune(r)
		case (r == ' ' || r == '\t' || r == '\n') && !inq:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	return strings.TrimSpace(v)
}

func quoteIf(v string) string {
	if strings.ContainsAny(v, " \t") {
		return strconv.Quote(v)
	}
	return v
}

// ParseFilter lee el filtro. Los nombres de los campos propios mandan sobre las palabras clave de issues.
func ParseFilter(text string, fields []Field) Filter {
	var f Filter
	names := map[string]string{} // en minúsculas -> nombre real
	for _, fl := range fields {
		names[strings.ToLower(fl.Name)] = fl.Name
	}
	var rest []string
	for _, tok := range splitTokens(text) {
		name, val, ok := strings.Cut(tok, ":")
		if !ok || val == "" {
			rest = append(rest, tok)
			continue
		}
		low := strings.ToLower(unquote(name))
		v := unquote(val)
		switch {
		case names[low] != "":
			f.Fields = append(f.Fields, FieldCond{Field: names[low], Value: v})
		case (low == "no" || low == "sin") && names[strings.ToLower(v)] != "":
			f.Fields = append(f.Fields, FieldCond{Field: names[strings.ToLower(v)], Empty: true})
		case low == "proyecto" || low == "project":
			f.Projects = append(f.Projects, strings.ToLower(v))
		case (low == "is" || low == "es") && (strings.EqualFold(v, "borrador") || strings.EqualFold(v, "draft")):
			f.Drafts = "only"
		case (low == "no" || low == "sin") && (strings.EqualFold(v, "borrador") || strings.EqualFold(v, "draft")):
			f.Drafts = "none"
		default:
			rest = append(rest, tok)
		}
	}
	f.Query = issues.ParseQuery(strings.Join(rest, " "))
	return f
}

// noOne es un nombre que ninguna persona tiene: `asignado:yo` sin sesión no encuentra nada en vez de no filtrar.
const noOne = "\x00"

// isSelf dice si el valor se refiere a quien mira: `yo`, `me` o `@actual`.
func isSelf(v string) bool {
	switch strings.ToLower(v) {
	case "yo", "me", "actual", "current":
		return true
	}
	return false
}

// ResolveMe cambia `asignado:yo`, `asignado:@actual` (y lo mismo en `autor:`) por el nombre de quien mira. Sin sesión (me vacío)
// no coincide ningún ítem. La caja de filtro sigue mostrando lo que la persona escribió: se llama después de String.
func (f Filter) ResolveMe(me string) Filter {
	if me == "" {
		me = noOne
	}
	if isSelf(f.Query.Assignee) {
		f.Query.Assignee = me
	}
	if isSelf(f.Query.Author) {
		f.Query.Author = me
	}
	all := func(vs []string) []string { // copia: f es una copia, pero sus listas no
		var out []string
		for _, v := range vs {
			if isSelf(v) {
				v = me
			}
			out = append(out, v)
		}
		return out
	}
	f.Query.Authors, f.Query.Assignees = all(f.Query.Authors), all(f.Query.Assignees)
	f.Query.NotAuthors, f.Query.NotAssignees = all(f.Query.NotAuthors), all(f.Query.NotAssignees)
	return f
}

// CurrentNames cambia en el filtro los nombres de antes por los de hoy (issues.CurrentNames): una vista guardada no se queda
// vacía porque alguien cambió de nombre.
func (s *Service) CurrentNames(ctx context.Context, f Filter) Filter {
	f.Query = issues.CurrentNames(ctx, s.q, f.Query)
	return f
}

// Mine deja solo los ítems asignados a me («Mis ítems»), sea cual sea el filtro de asignado que hubiera.
func (f Filter) Mine(me string) Filter {
	if me == "" {
		me = noOne
	}
	f.Query.Assignee, f.Query.Assignees, f.Query.AssigneeKind = me, nil, ""
	return f
}

// Empty dice si el filtro no restringe nada.
func (f Filter) Empty() bool {
	q := f.Query
	return len(f.Projects) == 0 && f.Drafts == "" && len(f.Fields) == 0 && q.State == "" && q.Reason == "" && q.Kind == "" && q.TypeName == "" && q.Status == "" &&
		q.Author == "" && q.AuthorKind == "" && q.Assignee == "" && q.AssigneeKind == "" && q.Milestone == "" && len(q.Labels) == 0 && len(q.NotLabels) == 0 && !q.NoLabel && q.Text == "" && q.Commenter == "" && q.Involves == "" && q.Response == "" && q.Queued == "" && !q.Accepted &&
		len(q.AnyLabels)+len(q.Authors)+len(q.Assignees)+len(q.NotAuthors)+len(q.NotAssignees)+len(q.NotMilestones) == 0 &&
		len(q.Estimate) == 0 && q.Estimated == "" && !q.UsesDue() &&
		q.Created.IsZero() && q.Updated.IsZero() && q.Closed.IsZero()
}

// Match dice si el ítem pasa el filtro. today sirve para `@actual`, `@anterior` y `@siguiente` en las iteraciones.
func (f Filter) Match(d *Data, it Item, today time.Time) bool {
	q := f.Query
	// El tablero no lee los comentarios: `comenta:`, `participa:` y `respuesta:` no encuentran nada, mejor que no filtrar.
	if q.Commenter != "" || q.Involves != "" || q.Response != "" || q.Queued != "" { // ni la cola: `cola:`
		return false
	}
	if !q.MatchEstimate(it.Estimate) || !q.MatchDue(it.Due, it.State == "open", today) {
		return false
	}
	if it.Draft {
		if f.Drafts == "none" {
			return false
		}
		// Un borrador no tiene nada de lo que filtra un issue salvo el texto, «abierto», «sin asignado/hito/etiqueta» y sus campos propios.
		if q.State == "closed" || q.Accepted || q.Reason != "" || q.Kind != "" || q.Status != "" || q.Author != "" || q.AuthorKind != "" || q.AssigneeKind != "" ||
			len(q.Labels) > 0 || len(f.Projects) > 0 || len(q.AnyLabels) > 0 || len(q.Authors) > 0 || len(q.Assignees) > 0 ||
			!q.Created.IsZero() || !q.Updated.IsZero() || !q.Closed.IsZero() {
			return false
		}
		if q.Assignee != "" && q.Assignee != "ninguno" {
			return false
		}
		if q.Milestone != "" && q.Milestone != "ninguno" {
			return false
		}
		if q.TypeName != "" && q.TypeName != issues.NoType {
			return false
		}
		if q.Text != "" && !strings.Contains(strings.ToLower(it.Title+" "+it.Body), strings.ToLower(q.Text)) {
			return false
		}
		return f.matchFields(d, it, today)
	}
	if f.Drafts == "only" {
		return false
	}
	if q.State != "" && it.State != q.State {
		return false
	}
	if q.Reason != "" && it.CloseReason != q.Reason {
		return false
	}
	if q.Accepted && !it.Accepted {
		return false
	}
	if q.Kind != "" && it.Kind != q.Kind {
		return false
	}
	switch q.TypeName {
	case "":
	case issues.NoType:
		if it.Type != "" {
			return false
		}
	default:
		if !strings.EqualFold(it.Type, q.TypeName) {
			return false
		}
	}
	if q.Status != "" && (it.State != "open" || it.Status != q.Status) {
		return false
	}
	if q.Author != "" && !strings.EqualFold(it.Author, q.Author) {
		return false
	}
	if q.AuthorKind != "" && it.AuthorKind != q.AuthorKind {
		return false
	}
	if len(f.Projects) > 0 {
		ok := false
		for _, p := range f.Projects {
			if strings.EqualFold(p, it.ProjectSlug) {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	if !matchAssignee(it, q) || !matchQualifiers(it, q) {
		return false
	}
	switch q.Milestone {
	case "":
	case "*":
		if it.Milestone == "" {
			return false
		}
	case "ninguno":
		if it.Milestone != "" {
			return false
		}
	default:
		if !strings.EqualFold(it.Milestone, q.Milestone) {
			return false
		}
	}
	if q.NoLabel && len(it.Labels) > 0 {
		return false
	}
	for _, not := range q.NotLabels {
		for _, l := range it.Labels {
			if l.Is(not) {
				return false
			}
		}
	}
	for _, want := range q.Labels {
		found := false
		for _, l := range it.Labels {
			if l.Is(want) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	if q.Text != "" {
		t := strings.ToLower(q.Text)
		if !strings.Contains(strings.ToLower(it.Title), t) && !strings.EqualFold(strings.TrimPrefix(q.Text, "#"), strconv.Itoa(it.Number)) &&
			!strings.Contains(strings.ToLower(it.Ref()), t) {
			return false
		}
	}
	return f.matchFields(d, it, today)
}

// matchQualifiers son los varios valores, las negaciones y las fechas de la búsqueda de issues.
func matchQualifiers(it Item, q issues.Query) bool {
	among := func(v string, vs []string) bool {
		return slices.ContainsFunc(vs, func(x string) bool { return strings.EqualFold(x, v) })
	}
	for _, group := range q.AnyLabels {
		names := strings.Split(group, ",")
		if !slices.ContainsFunc(it.Labels, func(l labels.Label) bool { return slices.ContainsFunc(names, l.Is) }) {
			return false
		}
	}
	if len(q.Authors) > 0 && !among(it.Author, q.Authors) || among(it.Author, q.NotAuthors) {
		return false
	}
	assigned := func(vs []string) bool {
		return slices.ContainsFunc(it.Assignees, func(a issues.Assignee) bool { return among(a.Name, vs) })
	}
	if len(q.Assignees) > 0 && !assigned(q.Assignees) || assigned(q.NotAssignees) {
		return false
	}
	if it.Milestone != "" && among(it.Milestone, q.NotMilestones) {
		return false
	}
	var closed time.Time
	if it.ClosedAt != nil {
		closed = *it.ClosedAt
	}
	return q.Created.Has(it.CreatedAt) && q.Updated.Has(it.UpdatedAt) && q.Closed.Has(closed)
}

func matchAssignee(it Item, q issues.Query) bool {
	switch q.Assignee {
	case "":
	case "ninguno":
		if len(it.Assignees) > 0 {
			return false
		}
	case "*":
		if len(it.Assignees) == 0 {
			return false
		}
	default:
		found := false
		for _, a := range it.Assignees {
			if strings.EqualFold(a.Name, q.Assignee) && (q.AssigneeKind == "" || a.Kind == q.AssigneeKind) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	if q.AssigneeKind != "" && q.Assignee == "" {
		for _, a := range it.Assignees {
			if a.Kind == q.AssigneeKind {
				return true
			}
		}
		return false
	}
	return true
}

func (f Filter) matchFields(d *Data, it Item, today time.Time) bool {
	for _, c := range f.Fields {
		fl, ok := d.FieldByName(c.Field)
		if !ok {
			return false
		}
		v, has := it.Values[fl.ID]
		if c.Empty {
			if has {
				return false
			}
			continue
		}
		if !has || !matchValue(fl, v, c.Value, today) {
			return false
		}
	}
	return true
}

// matchValue compara un valor con lo que escribió la persona.
func matchValue(fl Field, v Value, want string, today time.Time) bool {
	switch fl.Kind {
	case KindSelect:
		if o, ok := fl.Option(v.OptionID); ok {
			return strings.EqualFold(o.Name, want)
		}
	case KindIteration:
		it, ok := fl.Iteration(v.IterationID)
		if !ok {
			return false
		}
		switch strings.ToLower(want) {
		case "@actual", "@current":
			return it.Contains(today)
		case "@siguiente", "@next":
			cur, ok := currentIteration(fl, today)
			return ok && cur.After().Equal(it.Start)
		case "@anterior", "@previous":
			cur, ok := currentIteration(fl, today)
			return ok && it.After().Equal(cur.Start)
		}
		return strings.EqualFold(it.Title, want)
	case KindText:
		return strings.Contains(strings.ToLower(v.Text), strings.ToLower(want))
	case KindNumber:
		return matchRange(v.Number, want, func(s string) (float64, bool) {
			n, err := ParseNumber(s)
			return n, err == nil
		})
	case KindDate:
		return matchRange(float64(v.Date.Unix()), want, func(s string) (float64, bool) {
			t, err := ParseDate(s)
			return float64(t.Unix()), err == nil
		})
	}
	return false
}

// matchRange entiende `5`, `>5`, `>=5`, `<5`, `<=5` y `3..8` (con extremos abiertos: `3..`, `..8`).
func matchRange(v float64, want string, parse func(string) (float64, bool)) bool {
	want = strings.TrimSpace(want)
	if lo, hi, ok := strings.Cut(want, ".."); ok {
		if lo != "" {
			if n, ok := parse(lo); !ok || v < n {
				return false
			}
		}
		if hi != "" {
			if n, ok := parse(hi); !ok || v > n {
				return false
			}
		}
		return true
	}
	for _, op := range []string{">=", "<=", ">", "<"} {
		if strings.HasPrefix(want, op) {
			n, ok := parse(strings.TrimPrefix(want, op))
			if !ok {
				return false
			}
			switch op {
			case ">=":
				return v >= n
			case "<=":
				return v <= n
			case ">":
				return v > n
			}
			return v < n
		}
	}
	n, ok := parse(want)
	return ok && v == n
}

// currentIteration es la iteración de hoy; si hoy cae entre dos, la siguiente que empieza; si ya pasaron todas, la última.
func currentIteration(f Field, today time.Time) (Iteration, bool) {
	for _, it := range f.Iterations {
		if it.Contains(today) {
			return it, true
		}
	}
	return Iteration{}, false
}

// CurrentIteration es la iteración que cubre hoy.
func CurrentIteration(f Field, today time.Time) (Iteration, bool) { return currentIteration(f, today) }

// Apply devuelve los ítems que pasan el filtro, en el mismo orden.
func (d *Data) Apply(f Filter, today time.Time) []Item {
	out := make([]Item, 0, len(d.Items))
	for _, it := range d.Items {
		if f.Match(d, it, today) {
			out = append(out, it)
		}
	}
	return out
}

// String vuelve a escribir el filtro en su forma canónica (la que se muestra en la caja).
func (f Filter) String() string {
	var p []string
	if s := f.Query.String(); s != "" {
		p = append(p, s)
	}
	for _, pr := range f.Projects {
		p = append(p, "proyecto:"+quoteIf(pr))
	}
	switch f.Drafts {
	case "only":
		p = append(p, "is:borrador")
	case "none":
		p = append(p, "no:borrador")
	}
	for _, c := range f.Fields {
		if c.Empty {
			p = append(p, "no:"+quoteIf(c.Field))
		} else {
			p = append(p, quoteIf(c.Field)+":"+quoteIf(c.Value))
		}
	}
	return strings.Join(p, " ")
}

// ---------- orden y agrupación ----------

// sortKey devuelve algo comparable: un número (si lo hay) y un texto, y si el ítem tiene valor.
func (d *Data) sortKey(it Item, key string) (num float64, txt string, set bool) {
	switch key {
	case ColTitle:
		return 0, strings.ToLower(it.Title), true
	case ColRef:
		return float64(it.Number), strings.ToLower(it.ProjectSlug), !it.Draft
	case ColStatus:
		if it.Draft {
			return 0, "", true
		}
		if it.State == "open" {
			return 0, "", true
		}
		return 1, "", true
	case ColAssignees:
		if len(it.Assignees) == 0 {
			return 0, "", false
		}
		return 0, strings.ToLower(it.Assignees[0].Name), true
	case ColLabels:
		if len(it.Labels) == 0 {
			return 0, "", false
		}
		return 0, strings.ToLower(it.Labels[0].Name), true
	case ColMilestone:
		return 0, strings.ToLower(it.Milestone), it.Milestone != ""
	case ColProject:
		return 0, strings.ToLower(it.ProjectSlug), !it.Draft
	case ColKind:
		return 0, it.Kind, !it.Draft
	case ColType:
		return 0, strings.ToLower(it.Type), it.Type != ""
	case ColColumn:
		for i, s := range issues.Statuses {
			if it.Status == s && it.State == "open" {
				return float64(i), "", true
			}
		}
		return 0, "", false
	}
	id, err := uuid.Parse(key)
	if err != nil {
		return 0, "", false
	}
	fl, ok := d.Field(id)
	if !ok {
		return 0, "", false
	}
	v, ok := it.Values[id]
	if !ok {
		return 0, "", false
	}
	switch fl.Kind {
	case KindNumber:
		return v.Number, "", true
	case KindDate:
		return float64(v.Date.Unix()), "", true
	case KindText:
		return 0, strings.ToLower(v.Text), true
	case KindSelect:
		if o, ok := fl.Option(v.OptionID); ok {
			return float64(o.Position), "", true
		}
	case KindIteration:
		if i, ok := fl.Iteration(v.IterationID); ok {
			return float64(i.Start.Unix()), "", true
		}
	}
	return 0, "", false
}

// Sort ordena los ítems por una columna (integrada o el id de un campo propio). Los que no tienen valor van siempre al final.
// Sin clave deja el orden manual del tablero.
func (d *Data) Sort(items []Item, key string, desc bool) {
	if key == "" {
		sort.SliceStable(items, func(a, b int) bool { return items[a].Position < items[b].Position })
		return
	}
	sort.SliceStable(items, func(a, b int) bool {
		na, ta, sa := d.sortKey(items[a], key)
		nb, tb, sb := d.sortKey(items[b], key)
		if sa != sb {
			return sa
		}
		c := 0
		switch {
		case na < nb:
			c = -1
		case na > nb:
			c = 1
		case ta < tb:
			c = -1
		case ta > tb:
			c = 1
		}
		if c == 0 {
			return false
		}
		if desc {
			return c > 0
		}
		return c < 0
	})
}

// Group es un grupo de filas de la tabla. Color es el de la opción (vacío si no tiene).
type Group struct {
	Key   string
	Title string
	Color string
	Items []Item
	// All son todos los ítems del grupo cuando Items es solo una tanda (GroupPage).
	All []Item
	// Load es la carga de la persona del grupo; solo se calcula al agrupar por asignado.
	Load *Load
}

// Load es lo que una persona (o un agente) tiene a su cargo en el tablero: sus ítems abiertos y cerrados y la suma del campo
// de esfuerzo de los abiertos. Sin campo numérico en el tablero, Effort no significa nada (EffortName vacío).
type Load struct {
	Open        int
	Closed      int
	Effort      float64
	EffortName  string
	Unestimated int // abiertos sin valor en el campo de esfuerzo
}

var effortNames = []string{"puntos", "points", "esfuerzo", "estimación", "estimacion", "horas", "tamaño", "tamano"}

// EffortField es el campo numérico que mide el esfuerzo: uno con nombre como «Puntos» o «Esfuerzo», y si no, el primer número.
func (d *Data) EffortField() (Field, bool) {
	var first *Field
	for i, f := range d.Fields {
		if f.Kind != KindNumber {
			continue
		}
		if first == nil {
			first = &d.Fields[i]
		}
		for _, n := range effortNames {
			if strings.EqualFold(f.Name, n) {
				return f, true
			}
		}
	}
	if first != nil {
		return *first, true
	}
	return Field{}, false
}

// loadOf cuenta la carga de un grupo de ítems.
func (d *Data) loadOf(items []Item) *Load {
	l := &Load{EffortName: d.EffortName(items)}
	for _, it := range items {
		if !it.Open() {
			l.Closed++
			continue
		}
		l.Open++
		if l.EffortName == "" || it.Draft && !d.hasEffortField() {
			continue
		}
		if v, ok := d.EffortOf(it); ok {
			l.Effort += v
		} else {
			l.Unestimated++
		}
	}
	return l
}

// PointsName es cómo se llama el esfuerzo cuando sale de la estimación de los issues y no de un campo del tablero.
const PointsName = "Puntos"

func (d *Data) hasEffortField() bool {
	_, ok := d.EffortField()
	return ok
}

// EffortOf es el esfuerzo de un ítem: el del campo numérico del tablero si lo tiene, y si no, la estimación de su issue.
func (d *Data) EffortOf(it Item) (float64, bool) {
	if f, ok := d.EffortField(); ok {
		v, has := it.Values[f.ID]
		return v.Number, has
	}
	if it.Estimate == nil {
		return 0, false
	}
	return float64(*it.Estimate), true
}

// EffortName es el nombre de lo que se suma en estos ítems; vacío si no hay nada que sumar (ni campo ni estimaciones).
func (d *Data) EffortName(items []Item) string {
	if f, ok := d.EffortField(); ok {
		return f.Name
	}
	for _, it := range items {
		if it.Estimate != nil {
			return PointsName
		}
	}
	return ""
}

// SumEffort suma el esfuerzo de unos ítems y, de él, lo de los cerrados.
func (d *Data) SumEffort(items []Item) (total, done float64) {
	for _, it := range items {
		if v, ok := d.EffortOf(it); ok {
			total += v
			if !it.Open() {
				done += v
			}
		}
	}
	return total, done
}

// GroupBy reparte los ítems en grupos por una columna. Un ítem con varias etiquetas va al grupo de la primera. Al agrupar por
// asignado, un ítem con varios asignados sale en el grupo de cada uno (es la carga de cada persona) y cada grupo trae su Load.
// Los grupos de una selección o iteración siguen el orden de sus opciones; «Sin valor» va al final.
func (d *Data) GroupBy(items []Item, key string) []Group {
	if key == "" {
		return []Group{{Items: items}}
	}
	var groups []Group
	idx := map[string]int{}
	add := func(k, title, color string, it Item) {
		i, ok := idx[k]
		if !ok {
			i = len(groups)
			idx[k] = i
			groups = append(groups, Group{Key: k, Title: title, Color: color})
		}
		groups[i].Items = append(groups[i].Items, it)
	}
	none := "Sin valor"
	var order []string // claves en el orden en que deben salir, si el campo lo impone
	if id, err := uuid.Parse(key); err == nil {
		if fl, ok := d.Field(id); ok {
			none = "Sin " + strings.ToLower(fl.Name)
			switch fl.Kind {
			case KindSelect:
				for _, o := range fl.Options {
					order = append(order, o.ID.String())
					idx[o.ID.String()] = len(groups)
					groups = append(groups, Group{Key: o.ID.String(), Title: o.Name, Color: o.Color})
				}
			case KindIteration:
				for _, i := range fl.Iterations {
					order = append(order, i.ID.String())
					idx[i.ID.String()] = len(groups)
					groups = append(groups, Group{Key: i.ID.String(), Title: i.Title})
				}
			}
			for _, it := range items {
				v, ok := it.Values[id]
				switch fl.Kind {
				case KindSelect:
					if o, found := fl.Option(v.OptionID); ok && found {
						add(o.ID.String(), o.Name, o.Color, it)
						continue
					}
				case KindIteration:
					if i, found := fl.Iteration(v.IterationID); ok && found {
						add(i.ID.String(), i.Title, "", it)
						continue
					}
				case KindText:
					if ok && v.Text != "" {
						add("t:"+strings.ToLower(v.Text), v.Text, "", it)
						continue
					}
				case KindNumber:
					if ok {
						k := strconv.FormatFloat(v.Number, 'f', -1, 64)
						add("n:"+k, k, "", it)
						continue
					}
				case KindDate:
					if ok {
						k := v.Date.Format("2006-01-02")
						add("d:"+k, k, "", it)
						continue
					}
				}
				add("", none, "", it)
			}
			out := finishGroups(groups, order, d, key)
			if fl.Kind == KindNumber {
				sort.SliceStable(out, func(a, b int) bool { return numberRank(out[a].Key) < numberRank(out[b].Key) })
			}
			return out
		}
	}
	for _, it := range items {
		switch key {
		case ColStatus:
			if it.Open() {
				add("open", "Abiertos", "", it)
			} else {
				add("closed", "Cerrados", "", it)
			}
		case ColAssignees:
			if len(it.Assignees) > 0 {
				for _, a := range it.Assignees {
					add(strings.ToLower(a.Name), a.Name, "", it)
				}
			} else {
				add("", "Sin asignar", "", it)
			}
		case ColLabels:
			if len(it.Labels) > 0 {
				add(strings.ToLower(it.Labels[0].Name), it.Labels[0].Name, it.Labels[0].Color, it)
			} else {
				add("", "Sin etiqueta", "", it)
			}
		case ColMilestone:
			if it.Milestone != "" {
				add(strings.ToLower(it.Milestone), it.Milestone, "", it)
			} else {
				add("", "Sin hito", "", it)
			}
		case ColProject:
			if !it.Draft {
				add(it.ProjectSlug, it.ProjectName, "", it)
			} else {
				add("", "Borradores", "", it)
			}
		case ColKind:
			if !it.Draft {
				add(it.Kind, it.Kind, "", it)
			} else {
				add("", "Borradores", "", it)
			}
		case ColType:
			if it.Type != "" {
				add(strings.ToLower(it.Type), it.Type, it.TypeColor, it)
			} else {
				add("", "Sin tipo", "", it)
			}
		case ColColumn:
			if it.Draft {
				add("", "Borradores", "", it)
			} else if it.State != "open" {
				add("closed", "Cerrados", "", it)
			} else {
				add(it.Status, statusTitle(it.Status), "", it)
			}
		default:
			add("", none, "", it)
		}
	}
	out := finishGroups(groups, nil, d, key)
	if key == ColAssignees {
		for i := range out {
			out[i].Load = d.loadOf(out[i].Items)
		}
	}
	return out
}

// GroupPage agrupa todos los ítems y deja como filas (Items) solo las de los limit primeros. All y Load de cada grupo son de
// todos sus ítems, se pinten o no: por eso un grupo puede salir todavía sin filas.
func (d *Data) GroupPage(items []Item, key string, limit int) []Group {
	groups := d.GroupBy(items, key)
	shown := map[uuid.UUID]bool{}
	for _, it := range items[:min(len(items), limit)] {
		shown[it.ID] = true
	}
	for i := range groups {
		all := groups[i].Items
		groups[i].All, groups[i].Items = all, nil
		for _, it := range all {
			if shown[it.ID] {
				groups[i].Items = append(groups[i].Items, it)
			}
		}
	}
	return groups
}

// numberRank ordena los grupos de un campo numérico por su valor y no por su texto; «Sin valor» va al final.
func numberRank(key string) float64 {
	n, err := strconv.ParseFloat(strings.TrimPrefix(key, "n:"), 64)
	if err != nil {
		return math.Inf(1)
	}
	return n
}

func statusTitle(s string) string {
	switch s {
	case "doing":
		return "En curso"
	case "review":
		return "Para revisar"
	}
	return "Por hacer"
}

// StatusTitle es el nombre de una columna del issue en la interfaz.
func StatusTitle(s string) string { return statusTitle(s) }

// finishGroups quita los grupos vacíos que sobran del orden impuesto y deja «Sin valor» al final.
func finishGroups(groups []Group, order []string, d *Data, key string) []Group {
	var out, empty []Group
	for _, g := range groups {
		switch {
		case g.Key == "" && len(g.Items) > 0:
			empty = append(empty, g)
		case len(g.Items) > 0:
			out = append(out, g)
		}
	}
	if order == nil {
		// Sin orden impuesto: alfabético, salvo el estado (abiertos antes) y la columna (la del flujo).
		sort.SliceStable(out, func(a, b int) bool {
			if key == ColStatus || key == ColColumn {
				return groupRank(out[a].Key) < groupRank(out[b].Key)
			}
			return strings.ToLower(out[a].Title) < strings.ToLower(out[b].Title)
		})
	}
	return append(out, empty...)
}

func groupRank(k string) int {
	switch k {
	case "open", "todo":
		return 0
	case "doing":
		return 1
	case "review":
		return 2
	}
	return 3
}
