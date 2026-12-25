package boards

// El SQL de la lectura por tandas (tanda.go). Cada condición y cada clave de orden repite en la base lo que filter.go hace en
// memoria:
//
//   - Los textos se pasan a minúsculas como strings.ToLower (con su misma tabla de Unicode, no con la del servidor de la
//     base) y se comparan byte a byte (COLLATE "C"), que es como compara Go.
//   - Quién o qué coincide con un nombre (autor, asignado, hito, tipo, proyecto, etiqueta, opción, iteración) se decide en Go,
//     con las mismas funciones, sobre los valores que hay en el tablero; a la base llegan los valores ya elegidos.

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/issues"
	"jighub/internal/labels"
)

// baseSQL son los ítems que quien mira puede ver, con lo que se filtra, ordena y agrupa. $1 es el tablero y $2 los proyectos
// que puede leer (Head ya quitó los que tienen los issues apagados).
const baseSQL = `WITH v AS (
SELECT bi.id, bi.position, bi.added_at, bi.project_id, bi.project_id IS NULL AS draft, i.id AS issue_id, bi.issue_number AS number,
       CASE WHEN bi.project_id IS NULL THEN bi.title ELSE coalesce(i.title, '') END AS title,
       CASE WHEN bi.project_id IS NULL THEN bi.body ELSE '' END AS body,
       coalesce(bi.project_id IS NULL OR i.state = 'open', false) AS is_open,
       coalesce(i.state, '') AS state, coalesce(i.close_reason, '') AS reason, coalesce(i.kind, '') AS kind, coalesce(i.status, '') AS status,
       coalesce(i.accepted, false) AS accepted, coalesce(i.author_name, '') AS author, coalesce(i.author_kind, '') AS author_kind,
       coalesce(m.title, '') AS milestone, coalesce(p.slug, '') AS slug, coalesce(p.name, '') AS project_name,
       coalesce(ty.name, '') AS type, coalesce(ty.color, '') AS type_color,
       CASE WHEN pe.scale IS NOT NULL THEN i.estimate END AS estimate, i.due_on AS due, i.created_at, i.updated_at, i.closed_at
FROM board_items bi
LEFT JOIN issues i ON i.project_id = bi.project_id AND i.number = bi.issue_number
LEFT JOIN milestones m ON m.id = i.milestone_id AND m.project_id = i.project_id
LEFT JOIN projects p ON p.id = bi.project_id
LEFT JOIN issue_types ty ON ty.id = i.type_id AND ty.org_id = p.org_id
LEFT JOIN project_estimates pe ON pe.project_id = bi.project_id
WHERE bi.board_id = $1::uuid AND bi.archived_at IS NULL AND (bi.project_id IS NULL OR bi.project_id = ANY($2::uuid[]))
)`

// Las etiquetas de un ítem, como las lee labels.ForSubjects.
func labelsOf(alias string) string {
	return "FROM label_applications x JOIN labels l ON l.id = x.label_id WHERE x.project_id = " + alias +
		".project_id AND x.subject_kind = 'issue' AND x.subject_key = " + alias + ".number::text"
}

// firstLabel es la primera etiqueta del ítem, en el mismo orden en que se enseñan (LabelsForSubjects).
func firstLabel(alias string) string {
	return " LEFT JOIN LATERAL (SELECT l.name, l.color " + labelsOf(alias) + " ORDER BY lower(l.name), l.id LIMIT 1) fl ON true"
}

// maxSQLConditions: un filtro con más condiciones que estas se resuelve en memoria y la base recibe los ítems que pasan.
const maxSQLConditions = 40

type boardSQL struct {
	d     *Data
	args  []any
	cond  string // sobre v
	lower []string
}

// arg añade un parámetro y devuelve cómo se nombra en la consulta.
func (b *boardSQL) arg(v any, kind string) string {
	b.args = append(b.args, v)
	return "$" + strconv.Itoa(len(b.args)) + "::" + kind
}

// clone deja seguir añadiendo parámetros a una consulta sin tocar esta.
func (b boardSQL) clone() *boardSQL {
	b.args, b.lower = slices.Clone(b.args), slices.Clone(b.lower)
	return &b
}

// ranked son los ítems que pasan el filtro (r), numerados (rn) en el orden de la vista.
func (b *boardSQL) ranked(key string, desc bool) string {
	join, by := b.order(key, desc)
	return baseSQL + ",\nr AS (SELECT v.*, row_number() OVER (ORDER BY " + by + ") AS rn FROM v" + join + " WHERE " + b.cond + ")"
}

// lowerTables son los pares de strings.ToLower fuera de ASCII, partidos en los de Latin-1 (Á, É, Ñ…) y el resto: casi ningún
// texto necesita el resto y translate recorre la tabla entera por cada carácter que no está en ella.
var lowerTables = sync.OnceValue(func() (t struct{ latinClass, latinFrom, latinTo, restClass, from, to string }) {
	var from, to, latinFrom, latinTo, rest strings.Builder
	start, last := rune(-1), rune(-1)
	flush := func() {
		switch {
		case start < 0:
		case start == last:
			rest.WriteRune(start)
		default:
			rest.WriteRune(start)
			rest.WriteByte('-')
			rest.WriteRune(last)
		}
	}
	for r := rune(utf8.RuneSelf); r <= unicode.MaxRune; r++ {
		low := unicode.ToLower(r)
		if low == r {
			continue
		}
		from.WriteRune(r)
		to.WriteRune(low)
		if r <= 0xff {
			latinFrom.WriteRune(r)
			latinTo.WriteRune(low)
			continue
		}
		if r != last+1 || start < 0 {
			flush()
			start = r
		}
		last = r
	}
	flush()
	t.latinClass, t.latinFrom, t.latinTo = "["+latinFrom.String()+"]", latinFrom.String(), latinTo.String()
	t.restClass, t.from, t.to = "["+rest.String()+"]", from.String(), to.String()
	return t
})

// low es strings.ToLower(x) en SQL, con el orden y la comparación de Go.
func (b *boardSQL) low(x string) string {
	if b.lower == nil {
		t := lowerTables()
		for _, v := range []string{t.restClass, t.from, t.to, t.latinClass, t.latinFrom, t.latinTo} {
			b.lower = append(b.lower, b.arg(v, "text"))
		}
	}
	p, ascii := b.lower, "lower(("+x+`) COLLATE "C")`
	return "(CASE WHEN (" + x + ") ~ " + p[0] + " THEN translate(" + ascii + ", " + p[1] + ", " + p[2] + ")" +
		" WHEN (" + x + ") ~ " + p[3] + " THEN translate(" + ascii + ", " + p[4] + ", " + p[5] + ")" +
		" ELSE " + ascii + ` END COLLATE "C")`
}

// dbText dice si la base admite el texto como parámetro; el que no, no coincide con nada de lo que ella guarda.
func dbText(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// equals es `col = v`.
func (b *boardSQL) equals(col, v string) string {
	if !dbText(v) {
		return "false"
	}
	return col + " = " + b.arg(v, "text")
}

// contains es strings.Contains(strings.ToLower(x), strings.ToLower(want)): sin comodines.
func (b *boardSQL) contains(x, want string) string {
	want = strings.ToLower(want)
	if !dbText(want) {
		return "false"
	}
	return "strpos(" + b.low(x) + ", " + b.arg(want, "text") + ") > 0"
}

// query prepara la condición del filtro.
func (s *Service) query(ctx context.Context, d *Data, q ViewQuery) (*boardSQL, error) {
	b := &boardSQL{d: d, args: []any{d.Board.ID, d.visible}}
	f := q.Filter
	if len(f.Fields)+len(f.Projects)+len(f.Query.Labels)+len(f.Query.NotLabels)+len(f.Query.AnyLabels) > maxSQLConditions {
		full := *d
		full.Items = nil
		if err := s.loadItems(ctx, &full, nil, d.sees); err != nil {
			return nil, err
		}
		ids := []uuid.UUID{}
		for _, it := range full.Apply(f, q.Today) {
			ids = append(ids, it.ID)
		}
		b.cond = "v.id = ANY(" + b.arg(ids, "uuid[]") + ")"
		return b, nil
	}
	names, err := s.filterNames(ctx, d, f)
	if err != nil {
		return nil, err
	}
	b.cond = b.where(f, names, q.Today)
	return b, nil
}

// boardNames son los nombres que hay en el tablero, para decidir en Go cuáles coinciden con lo que pide el filtro.
type boardNames struct {
	authors, assignees, milestones, types, slugs []string
	labels                                       []boardLabel
}

type boardLabel struct {
	project uuid.UUID
	labels.Label
}

func (s *Service) filterNames(ctx context.Context, d *Data, f Filter) (boardNames, error) {
	var n boardNames
	q := f.Query
	if q.Author+q.Assignee+q.Milestone+q.TypeName != "" || len(f.Projects)+len(q.Authors)+len(q.Assignees)+len(q.NotAuthors)+len(q.NotAssignees)+len(q.NotMilestones) > 0 {
		err := s.pool.QueryRow(ctx, baseSQL+`
SELECT ARRAY(SELECT DISTINCT author FROM v WHERE NOT draft), ARRAY(SELECT DISTINCT x.name FROM v JOIN issue_assignees x ON x.issue_id = v.issue_id),
       ARRAY(SELECT DISTINCT milestone FROM v WHERE milestone <> ''), ARRAY(SELECT DISTINCT type FROM v WHERE type <> ''),
       ARRAY(SELECT DISTINCT slug FROM v WHERE NOT draft)`, d.Board.ID, d.visible).Scan(&n.authors, &n.assignees, &n.milestones, &n.types, &n.slugs)
		if err != nil {
			return n, err
		}
	}
	if len(q.Labels)+len(q.NotLabels)+len(q.AnyLabels) == 0 {
		return n, nil
	}
	rows, err := s.pool.Query(ctx, baseSQL+`
SELECT DISTINCT v.project_id, l.id, l.name FROM v
JOIN label_applications x ON x.project_id = v.project_id AND x.subject_kind = 'issue' AND x.subject_key = v.number::text
JOIN labels l ON l.id = x.label_id`, d.Board.ID, d.visible)
	if err != nil {
		return n, err
	}
	defer rows.Close()
	byProject := map[uuid.UUID][]uuid.UUID{}
	for rows.Next() {
		var l boardLabel
		if err := rows.Scan(&l.project, &l.ID, &l.Name); err != nil {
			return n, err
		}
		n.labels = append(n.labels, l)
		byProject[l.project] = append(byProject[l.project], l.ID)
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	for project, ids := range byProject {
		former, err := s.labels.FormerByLabel(ctx, project, ids)
		if err != nil {
			return n, err
		}
		for i := range n.labels {
			if n.labels[i].project == project {
				n.labels[i].Formerly = former[n.labels[i].ID]
			}
		}
	}
	return n, nil
}

// folded son los valores que strings.EqualFold iguala a alguno de want.
func folded(values []string, want ...string) []string {
	out := []string{}
	for _, v := range values {
		if slices.ContainsFunc(want, func(w string) bool { return strings.EqualFold(v, w) }) {
			out = append(out, v)
		}
	}
	return out
}

// labelled es «lleva alguna de las etiquetas que se llaman así».
func (b *boardSQL) labelled(n boardNames, names ...string) string {
	projects, ids := []uuid.UUID{}, []uuid.UUID{}
	for _, l := range n.labels {
		if slices.ContainsFunc(names, l.Is) {
			projects, ids = append(projects, l.project), append(ids, l.ID)
		}
	}
	return "EXISTS (SELECT 1 " + labelsOf("v") + " AND (x.project_id, x.label_id) IN (SELECT w.p, w.l FROM unnest(" +
		b.arg(projects, "uuid[]") + ", " + b.arg(ids, "uuid[]") + ") w(p, l)))"
}

// assigned es «tiene un asignado que cumple cond».
func assigned(cond string) string {
	if cond != "" {
		cond = " AND " + cond
	}
	return "EXISTS (SELECT 1 FROM issue_assignees x WHERE x.issue_id = v.issue_id" + cond + ")"
}

func allOf(conds []string) string {
	if len(conds) == 0 {
		return "true"
	}
	return "(" + strings.Join(conds, ") AND (") + ")"
}

// where es Filter.Match.
func (b *boardSQL) where(f Filter, n boardNames, today time.Time) string {
	q := f.Query
	if q.Commenter != "" || q.Involves != "" || q.Response != "" || q.Queued != "" {
		return "false"
	}
	var all []string
	and := func(c ...string) { all = append(all, c...) }
	// all va con lo que vale para issues y borradores; al llegar a lo que es solo de issues se aparta y se empieza otra lista.
	switch q.Estimated {
	case "*":
		and("v.estimate IS NOT NULL")
	case issues.NoEstimate:
		and("v.estimate IS NULL")
	}
	lo, hi := q.EstimateBounds()
	if lo != nil {
		and("v.estimate >= " + b.arg(*lo, "bigint"))
	}
	if hi != nil {
		and("v.estimate <= " + b.arg(*hi, "bigint"))
	}
	switch q.Dated {
	case "*":
		and("v.due IS NOT NULL")
	case issues.NoDue:
		and("v.due IS NULL")
	}
	if q.Overdue {
		and("v.state = 'open'", "v.due < "+b.arg(today.UTC().Format(time.DateOnly), "text")+"::date")
	}
	between := func(col, kind string, r issues.DateRange) {
		if r.IsZero() {
			return
		}
		and(col + " IS NOT NULL")
		if !r.From.IsZero() {
			and(col + " >= " + b.arg(r.From, kind))
		}
		if !r.To.IsZero() {
			and(col + " < " + b.arg(r.To, kind))
		}
	}
	between("v.due", "date", q.Due)
	var draft, issue []string
	// Un borrador no tiene nada de lo que filtra un issue salvo el texto, «abierto», «sin asignado/hito/etiqueta» y sus campos.
	if f.Drafts == "none" || q.State == "closed" || q.Accepted || q.Reason != "" || q.Kind != "" || q.Status != "" || q.Author != "" ||
		q.AuthorKind != "" || q.AssigneeKind != "" || len(q.Labels) > 0 || len(f.Projects) > 0 || len(q.AnyLabels) > 0 || len(q.Authors) > 0 ||
		len(q.Assignees) > 0 || !q.Created.IsZero() || !q.Updated.IsZero() || !q.Closed.IsZero() ||
		q.Assignee != "" && q.Assignee != "ninguno" || q.Milestone != "" && q.Milestone != "ninguno" ||
		q.TypeName != "" && q.TypeName != issues.NoType {
		draft = []string{"false"}
	} else if q.Text != "" {
		draft = []string{b.contains("v.title || ' ' || v.body", q.Text)}
	}
	common := all
	all = nil // desde aquí, solo de issues
	if f.Drafts == "only" {
		and("false")
	} else {
		if q.State != "" {
			and(b.equals("v.state", q.State))
		}
		if q.Reason != "" {
			and(b.equals("v.reason", q.Reason))
		}
		if q.Accepted {
			and("v.accepted")
		}
		if q.Kind != "" {
			and(b.equals("v.kind", q.Kind))
		}
		switch q.TypeName {
		case "":
		case issues.NoType:
			and("v.type = ''")
		default:
			and("v.type = ANY(" + b.arg(folded(n.types, q.TypeName), "text[]") + ")")
		}
		if q.Status != "" {
			and("v.state = 'open'", b.equals("v.status", q.Status))
		}
		if q.Author != "" {
			and("v.author = ANY(" + b.arg(folded(n.authors, q.Author), "text[]") + ")")
		}
		if q.AuthorKind != "" {
			and(b.equals("v.author_kind", q.AuthorKind))
		}
		if len(f.Projects) > 0 {
			and("v.slug = ANY(" + b.arg(folded(n.slugs, f.Projects...), "text[]") + ")")
		}
		switch q.Assignee {
		case "":
		case "ninguno":
			and("NOT " + assigned(""))
		case "*":
			and(assigned(""))
		default:
			c := "x.name = ANY(" + b.arg(folded(n.assignees, q.Assignee), "text[]") + ")"
			if q.AssigneeKind != "" {
				c += " AND " + b.equals("x.kind", q.AssigneeKind)
			}
			and(assigned(c))
		}
		if q.AssigneeKind != "" && q.Assignee == "" {
			and(assigned(b.equals("x.kind", q.AssigneeKind)))
		}
		for _, group := range q.AnyLabels {
			and(b.labelled(n, strings.Split(group, ",")...))
		}
		if len(q.Authors) > 0 {
			and("v.author = ANY(" + b.arg(folded(n.authors, q.Authors...), "text[]") + ")")
		}
		if len(q.NotAuthors) > 0 {
			and("v.author <> ALL(" + b.arg(folded(n.authors, q.NotAuthors...), "text[]") + ")")
		}
		if len(q.Assignees) > 0 {
			and(assigned("x.name = ANY(" + b.arg(folded(n.assignees, q.Assignees...), "text[]") + ")"))
		}
		if len(q.NotAssignees) > 0 {
			and("NOT " + assigned("x.name = ANY("+b.arg(folded(n.assignees, q.NotAssignees...), "text[]")+")"))
		}
		if len(q.NotMilestones) > 0 {
			and("v.milestone <> ALL(" + b.arg(folded(n.milestones, q.NotMilestones...), "text[]") + ")")
		}
		between("v.created_at", "timestamptz", q.Created)
		between("v.updated_at", "timestamptz", q.Updated)
		between("v.closed_at", "timestamptz", q.Closed)
		switch q.Milestone {
		case "":
		case "*":
			and("v.milestone <> ''")
		case "ninguno":
			and("v.milestone = ''")
		default:
			and("v.milestone = ANY(" + b.arg(folded(n.milestones, q.Milestone), "text[]") + ")")
		}
		if q.NoLabel {
			and("NOT EXISTS (SELECT 1 " + labelsOf("v") + ")")
		}
		for _, not := range q.NotLabels {
			and("NOT " + b.labelled(n, not))
		}
		for _, want := range q.Labels {
			and(b.labelled(n, want))
		}
		if q.Text != "" {
			and("(" + b.contains("v.title", q.Text) + ") OR (" + b.equals("v.number::text", strings.TrimPrefix(q.Text, "#")) +
				") OR (" + b.contains("v.slug || '#' || v.number::text", q.Text) + ")")
		}
	}
	issue = all
	all = append(common, "CASE WHEN v.draft THEN "+allOf(draft)+" ELSE "+allOf(issue)+" END")
	for _, c := range f.Fields {
		all = append(all, b.field(c, today))
	}
	return allOf(all)
}

// field es matchFields para una condición.
func (b *boardSQL) field(c FieldCond, today time.Time) string {
	fl, ok := b.d.FieldByName(c.Field)
	if !ok {
		return "false"
	}
	exists := "EXISTS (SELECT 1 FROM board_values w WHERE w.item_id = v.id AND w.field_id = " + b.arg(fl.ID, "uuid")
	if c.Empty {
		return "NOT " + exists + ")"
	}
	var value string
	switch fl.Kind {
	case KindSelect:
		ids := []uuid.UUID{}
		for _, o := range fl.Options {
			if matchValue(fl, Value{OptionID: o.ID}, c.Value, today) {
				ids = append(ids, o.ID)
			}
		}
		value = "w.option_id = ANY(" + b.arg(ids, "uuid[]") + ")"
	case KindIteration:
		ids := []uuid.UUID{}
		for _, i := range fl.Iterations {
			if matchValue(fl, Value{IterationID: i.ID}, c.Value, today) {
				ids = append(ids, i.ID)
			}
		}
		value = "w.iteration_id = ANY(" + b.arg(ids, "uuid[]") + ")"
	case KindText:
		value = b.contains("coalesce(w.text_value, '')", c.Value)
	case KindNumber:
		value = b.inRange("coalesce(w.number_value, 0)", c.Value, parseNumberBound, func(n float64) string { return b.arg(n, "float8") })
	case KindDate:
		value = b.inRange("coalesce(w.date_value, date '0001-01-01')", c.Value, parseDateBound, func(n float64) string {
			return b.arg(time.Unix(int64(n), 0).UTC().Format(time.DateOnly), "text") + "::date"
		})
	default:
		value = "false"
	}
	return exists + " AND (" + value + "))"
}

// inRange es matchRange.
func (b *boardSQL) inRange(col, want string, parse func(string) (float64, bool), param func(float64) string) string {
	bounds, ok := parseRange(want, parse)
	if !ok {
		return "false"
	}
	var conds []string
	for _, x := range bounds {
		conds = append(conds, col+" "+x.op+" "+param(x.v))
	}
	return allOf(conds)
}

// order es Data.Sort: los que no tienen valor van al final en los dos sentidos y los empates quedan en el orden manual.
func (b *boardSQL) order(key string, desc bool) (join, by string) {
	const manual = "v.position, v.added_at, v.id"
	var set string
	var keys []string
	switch key {
	case "":
		return "", manual
	case ColTitle:
		keys = []string{b.low("v.title")}
	case ColRef:
		set, keys = "NOT v.draft", []string{"v.number", b.low("v.slug")}
	case ColStatus:
		keys = []string{"CASE WHEN v.is_open THEN 0 ELSE 1 END"}
	case ColAssignees:
		join = " LEFT JOIN LATERAL (SELECT x.name FROM issue_assignees x WHERE x.issue_id = v.issue_id ORDER BY x.assigned_at, x.name LIMIT 1) fa ON true"
		set, keys = "fa.name IS NOT NULL", []string{b.low("fa.name")}
	case ColLabels:
		join = firstLabel("v")
		set, keys = "fl.name IS NOT NULL", []string{b.low("fl.name")}
	case ColMilestone:
		set, keys = "v.milestone <> ''", []string{b.low("v.milestone")}
	case ColProject:
		set, keys = "NOT v.draft", []string{b.low("v.slug")}
	case ColKind:
		set, keys = "NOT v.draft", []string{`v.kind COLLATE "C"`}
	case ColType:
		set, keys = "v.type <> ''", []string{b.low("v.type")}
	case ColColumn:
		statuses := b.arg(issues.Statuses, "text[]")
		set, keys = "v.state = 'open' AND v.status = ANY("+statuses+")", []string{"array_position(" + statuses + ", v.status)"}
	default:
		id, err := uuid.Parse(key)
		if err != nil {
			return "", manual
		}
		fl, ok := b.d.Field(id)
		if !ok {
			return "", manual
		}
		join = " LEFT JOIN board_values sv ON sv.item_id = v.id AND sv.field_id = " + b.arg(id, "uuid")
		set = "sv.item_id IS NOT NULL"
		switch fl.Kind {
		case KindNumber:
			keys = []string{"coalesce(sv.number_value, 0)"}
		case KindDate:
			keys = []string{"coalesce(sv.date_value, date '0001-01-01')"}
		case KindText:
			keys = []string{b.low("coalesce(sv.text_value, '')")}
		case KindSelect:
			join += " LEFT JOIN board_options so ON so.id = sv.option_id AND so.field_id = sv.field_id"
			set, keys = "so.id IS NOT NULL", []string{"so.position"}
		case KindIteration:
			join += " LEFT JOIN board_iterations si ON si.id = sv.iteration_id AND si.field_id = sv.field_id"
			set, keys = "si.id IS NOT NULL", []string{"si.start_on"}
		}
	}
	var terms []string
	if set != "" {
		terms = append(terms, "("+set+") DESC")
	}
	for _, k := range keys {
		if set != "" {
			k = "CASE WHEN " + set + " THEN " + k + " END"
		}
		if desc {
			k += " DESC"
		}
		terms = append(terms, k)
	}
	return join, strings.Join(append(terms, manual), ", ")
}

// effort es Data.EffortOf del ítem alias.
func (b *boardSQL) effort(alias string) string {
	if f, ok := b.d.EffortField(); ok {
		return "(SELECT coalesce(y.number_value, 0) FROM board_values y WHERE y.item_id = " + alias + ".id AND y.field_id = " + b.arg(f.ID, "uuid") + ")"
	}
	return alias + ".estimate::float8"
}

// groupRows cuenta los grupos de Data.GroupBy sobre todo lo que pasa el filtro, en el orden en que aparecen en la tabla.
func (s *Service) groupRows(ctx context.Context, d *Data, q ViewQuery, b *boardSQL, key string) ([]groupRow, error) {
	ranked := b.ranked(q.Sort, q.Desc)
	k, title, color, join, within, effort := "''", "''", "''", "", "", "NULL::float8"
	switch key {
	case ColStatus:
		k = "CASE WHEN r.is_open THEN 'open' ELSE 'closed' END"
	case ColAssignees:
		join = " LEFT JOIN issue_assignees a ON a.issue_id = r.issue_id"
		k, title, within = "CASE WHEN a.name IS NULL THEN '' ELSE "+b.low("a.name")+" END", "coalesce(a.name, '')", ", a.assigned_at, a.name"
		effort = b.effort("r")
	case ColLabels:
		join = firstLabel("r")
		k, title, color = "CASE WHEN fl.name IS NULL THEN '' ELSE "+b.low("fl.name")+" END", "coalesce(fl.name, '')", "coalesce(fl.color, '')"
	case ColMilestone:
		k, title = "CASE WHEN r.milestone <> '' THEN "+b.low("r.milestone")+" ELSE '' END", "r.milestone"
	case ColProject:
		k, title = "CASE WHEN r.draft THEN '' ELSE r.slug END", "r.project_name"
	case ColKind:
		k, title = "CASE WHEN r.draft THEN '' ELSE r.kind END", "r.kind"
	case ColType:
		k, title, color = "CASE WHEN r.type <> '' THEN "+b.low("r.type")+" ELSE '' END", "r.type", "r.type_color"
	case ColColumn:
		k = "CASE WHEN r.draft THEN '' WHEN r.state <> 'open' THEN 'closed' ELSE r.status END"
	default:
		id, err := uuid.Parse(key)
		if err != nil {
			break
		}
		fl, ok := d.Field(id)
		if !ok {
			break
		}
		join = " LEFT JOIN board_values sv ON sv.item_id = r.id AND sv.field_id = " + b.arg(id, "uuid")
		switch fl.Kind {
		case KindSelect:
			join += " LEFT JOIN board_options so ON so.id = sv.option_id AND so.field_id = sv.field_id"
			k = "coalesce(so.id::text, '')"
		case KindIteration:
			join += " LEFT JOIN board_iterations si ON si.id = sv.iteration_id AND si.field_id = sv.field_id"
			k = "coalesce(si.id::text, '')"
		case KindText:
			k = "CASE WHEN sv.text_value <> '' THEN 't:' || " + b.low("sv.text_value") + " ELSE '' END"
			title = "coalesce(sv.text_value, '')"
		case KindNumber:
			k = "CASE WHEN sv.item_id IS NULL THEN '' ELSE 'n:' || coalesce(sv.number_value, 0)::text END"
		case KindDate:
			k = "CASE WHEN sv.item_id IS NULL THEN '' ELSE 'd:' || to_char(coalesce(sv.date_value, date '0001-01-01'), 'YYYY-MM-DD') END"
		}
	}
	// Sin campo de esfuerzo un borrador no queda «sin estimar»: no tiene dónde estarlo.
	countable := "NOT draft"
	if _, ok := d.EffortField(); ok {
		countable = "true"
	}
	rows, err := s.pool.Query(ctx, ranked+`,
g AS (SELECT `+k+` AS key, `+title+` AS title, `+color+` AS color, r.is_open, r.draft, r.estimate, `+effort+` AS effort,
             row_number() OVER (ORDER BY r.rn`+within+`) AS ord FROM r`+join+`)
SELECT key, (array_agg(title ORDER BY ord))[1], (array_agg(color ORDER BY ord))[1], count(*), count(*) FILTER (WHERE NOT is_open),
       bool_or(estimate IS NOT NULL), coalesce(sum(effort ORDER BY ord) FILTER (WHERE is_open), 0),
       count(*) FILTER (WHERE is_open AND effort IS NULL AND `+countable+`)
FROM g GROUP BY key ORDER BY min(ord)`, b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []groupRow
	for rows.Next() {
		var g groupRow
		if err := rows.Scan(&g.Key, &g.Title, &g.Color, &g.Total, &g.Closed, &g.Estimated, &g.Effort, &g.Unestimated); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
