package boards_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/boards"
	"jighub/internal/store"
)

// La lectura por tandas (Table, Cards) dice lo mismo que leer el tablero entero y filtrar, ordenar y agrupar en memoria.

type tandas struct {
	env
	readable func(uuid.UUID) bool
	full     *boards.Data
	head     *boards.Data
	rng      *rand.Rand
}

var (
	tandaTitles = []string{"Árbol de NAVIDAD", "árbol de navidad", "Arbol de navidad", "Ñandú corre", "ñandú CORRE", "nandu corre",
		"100% seguro", "100x seguro", "a_b", "aXb", `a\b`, "Emoji 🎉 final", "emoji 🎉", "ΣΟΦΙΑ σοφίας", "İstanbul", "istanbul",
		"Kelvin \u212a", "𐐀 deseret", "straße", "STRASSE", "Zeta", "zeta", "éxito", "Exito", "ver #3 aquí", "Último", "último paso"}
	tandaNames = []string{"ana", "Ana", "beto", "Beto", "Ángel", "ángel", "ſam", "Sam", "Zoe", "robot-1", "ñu"}
	tandaTexts = []string{"10", "9", "2", "2026-01-02", "2026-12-01", "Web", "web", "WEB", "Ñandú", "ñandú", "100%", "a_b", "🎉", "Árbol", "zz"}
)

func pickOne[T any](r *rand.Rand, xs []T) T { return xs[r.IntN(len(xs))] }

func seedTandas(t *testing.T) *tandas {
	t.Helper()
	ctx := context.Background()
	e := tandas{env: setup(t), rng: rand.New(rand.NewPCG(7, 11))}
	r := e.rng
	e.svc.Now = func() time.Time { return time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC) }
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	project := func(slug string) store.Project {
		t.Helper()
		p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: strings.ToUpper(slug[:1]) + slug[1:], JigdProject: slug, Visibility: "internal"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	secret, off := project("secreto"), project("apagado")
	exec(`INSERT INTO project_estimates (project_id, scale) VALUES ($1, 'points')`, e.p1.ID)
	milestones := map[uuid.UUID][]uuid.UUID{}
	for p, titles := range map[uuid.UUID][]string{e.p1.ID: {"V1", "Última"}, e.p2.ID: {"v1", "alfa"}} {
		for _, title := range titles {
			var id uuid.UUID
			if err := e.pool.QueryRow(ctx, `INSERT INTO milestones (project_id, title, created_by) VALUES ($1, $2, 'ana') RETURNING id`, p, title).Scan(&id); err != nil {
				t.Fatal(err)
			}
			milestones[p] = append(milestones[p], id)
		}
	}
	var types []uuid.UUID
	for _, name := range []string{"Épica", "defecto fino", "Zona"} {
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, `INSERT INTO issue_types (org_id, name, color) VALUES ($1, $2, 'aa0000') RETURNING id`, e.org.ID, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		types = append(types, id)
	}
	labels := map[uuid.UUID][]uuid.UUID{}
	label := func(owner *uuid.UUID, name, color string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, `INSERT INTO labels (org_id, project_id, name, color) VALUES ($1, $2, $3, $4) RETURNING id`, e.org.ID, owner, name, color).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	common := label(nil, "Urgente", "111111")
	for i, p := range []uuid.UUID{e.p1.ID, e.p2.ID, secret.ID} {
		bug := label(&p, []string{"bug", "Bug", "bug"}[i], fmt.Sprintf("22000%d", i))
		labels[p] = []uuid.UUID{common, bug, label(&p, []string{"Ñu", "ñu", "Ñu"}[i], "333333"), label(&p, "Área: web", "444444")}
		if p == e.p1.ID {
			exec(`INSERT INTO label_merges (project_id, old_name, label_id) VALUES ($1, 'Fallo', $2)`, p, bug)
		}
	}
	day := func(base string, spread int) time.Time {
		d, _ := time.Parse(time.DateOnly, base)
		return d.AddDate(0, 0, r.IntN(spread)).Add(time.Duration(r.IntN(3)) * 8 * time.Hour)
	}
	maybe := func(v any) any {
		if r.IntN(3) == 0 {
			return v
		}
		return nil
	}
	position := func() float64 { return float64(r.IntN(40)) } // empates a propósito
	var items []uuid.UUID
	for _, p := range []store.Project{e.p1, e.p2, secret, off} {
		n := map[uuid.UUID]int{e.p1.ID: 60, e.p2.ID: 60, secret.ID: 14, off.ID: 6}[p.ID]
		for number := 100; number < 100+n; number++ {
			state, reason, closed := "open", any(nil), any(nil)
			if r.IntN(3) == 0 {
				state, reason, closed = "closed", pickOne(r, []string{"resolved", "not_planned", "duplicate"}), day("2026-09-01", 60)
			}
			var milestone, kind, due any
			if ms := milestones[p.ID]; len(ms) > 0 {
				milestone = maybe(pickOne(r, ms))
			}
			kind = maybe(pickOne(r, types))
			due = maybe(day("2026-10-01", 80))
			var issue uuid.UUID
			err := e.pool.QueryRow(ctx, `INSERT INTO issues (project_id, number, title, kind, state, close_reason, status, accepted, author_kind, author_name,
				milestone_id, type_id, estimate, due_on, created_at, updated_at, closed_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) RETURNING id`,
				p.ID, number, pickOne(r, tandaTitles), pickOne(r, []string{"issue", "pregunta", "idea"}), state, reason, pickOne(r, []string{"todo", "doing", "review"}),
				r.IntN(4) == 0, pickOne(r, []string{"user", "agent"}), pickOne(r, tandaNames), milestone, kind, maybe(r.IntN(9)), due,
				day("2026-08-01", 60), day("2026-10-01", 40), closed).Scan(&issue)
			if err != nil {
				t.Fatal(err)
			}
			assigned := day("2026-10-01", 3)
			for _, i := range r.Perm(len(tandaNames))[:r.IntN(4)] {
				exec(`INSERT INTO issue_assignees (issue_id, name, kind, assigned_by, assigned_at) VALUES ($1, $2, $3, 'ana', $4)`,
					issue, tandaNames[i], pickOne(r, []string{"person", "agent"}), assigned.Add(time.Duration(r.IntN(2))*time.Minute))
			}
			if ls := labels[p.ID]; len(ls) > 0 {
				for _, i := range r.Perm(len(ls))[:r.IntN(3)] {
					exec(`INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by) VALUES ($1, $2, 'issue', $3, 'ana')`, ls[i], p.ID, fmt.Sprint(number))
				}
			}
			var item uuid.UUID
			if err := e.pool.QueryRow(ctx, `INSERT INTO board_items (board_id, project_id, issue_number, position, added_by, added_at, seen_state, archived_at)
				VALUES ($1, $2, $3, $4, 'ana', $5, $6, $7) RETURNING id`, e.board.ID, p.ID, number, position(), day("2026-10-01", 2), state,
				map[bool]any{true: time.Now(), false: nil}[r.IntN(25) == 0]).Scan(&item); err != nil {
				t.Fatal(err)
			}
			items = append(items, item)
		}
	}
	exec(`UPDATE projects SET issues_off = true WHERE id = $1`, off.ID)
	for range 30 {
		var item uuid.UUID
		if err := e.pool.QueryRow(ctx, `INSERT INTO board_items (board_id, title, body, position, added_by, added_at) VALUES ($1, $2, $3, $4, 'ana', $5) RETURNING id`,
			e.board.ID, pickOne(r, tandaTitles), pickOne(r, []string{"", "notas del ÁRBOL", "100% _b", "🎉 Σ"}), position(), day("2026-10-01", 2)).Scan(&item); err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}

	add := func(in boards.FieldInput) boards.Field {
		t.Helper()
		f, err := e.svc.AddField(ctx, e.board, in)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	fields := []boards.Field{
		add(boards.FieldInput{Name: "Prioridad", Kind: boards.KindSelect, Options: []boards.OptionInput{{Name: "Álta"}, {Name: "media"}, {Name: "Baja"}, {Name: "Sin usar"}}}),
		add(boards.FieldInput{Name: "Puntos", Kind: boards.KindNumber}),
		add(boards.FieldInput{Name: "Área", Kind: boards.KindText}),
		add(boards.FieldInput{Name: "Entrega", Kind: boards.KindDate}),
		add(boards.FieldInput{Name: "Sprint", Kind: boards.KindIteration, IterStart: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), IterDays: 14, IterCount: 6}),
	}
	all, err := e.svc.Fields(ctx, e.board)
	if err != nil {
		t.Fatal(err)
	}
	fields = append(fields, all[0]) // Estado
	for _, item := range items {
		for _, f := range fields {
			if r.IntN(4) == 0 {
				continue
			}
			var raw string
			switch f.Kind {
			case boards.KindSelect:
				raw = pickOne(r, f.Options[:min(3, len(f.Options))]).ID.String()
			case boards.KindIteration:
				raw = pickOne(r, f.Iterations).ID.String()
			case boards.KindNumber:
				raw = pickOne(r, []string{"0", "1", "2,5", "3", "8", "-1", "10", "0.1", "0.2", "1000000000000000"})
			case boards.KindDate:
				raw = day("2026-10-01", 30).Format(time.DateOnly)
			case boards.KindText:
				raw = pickOne(r, tandaTexts)
			}
			if err := e.svc.SetValue(ctx, e.board, item, f.ID, raw, "ana"); err != nil {
				t.Fatal(err)
			}
		}
	}
	visible := []uuid.UUID{e.p1.ID, e.p2.ID, off.ID}
	e.readable = func(id uuid.UUID) bool { return slices.Contains(visible, id) }
	e.reload(t)
	return &e
}

func (e *tandas) reload(t *testing.T) {
	t.Helper()
	var err error
	if e.full, err = e.svc.Load(context.Background(), e.board, e.readable); err != nil {
		t.Fatal(err)
	}
	if e.head, err = e.svc.Head(context.Background(), e.board, e.readable); err != nil {
		t.Fatal(err)
	}
	if e.head.Hidden != e.full.Hidden || e.full.Hidden == 0 {
		t.Fatalf("ocultos: %d por tandas, %d leyendo todo", e.head.Hidden, e.full.Hidden)
	}
}

func (e *tandas) filter(text, me string) boards.Filter {
	return e.svc.CurrentNames(context.Background(), boards.ParseFilter(text, e.full.Fields)).ResolveMe(me)
}

func ids(items []boards.Item) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID.String())
	}
	return out
}

func refs(items []boards.Item) string {
	var out []string
	for _, it := range items {
		out = append(out, fmt.Sprintf("%s «%s» %s", it.Ref(), it.Title, it.ID.String()[:4]))
	}
	return strings.Join(out, "\n")
}

// table compara una tabla y devuelve cuántos ítems pasan el filtro.
func (e *tandas) table(t *testing.T, text, sortKey string, desc bool, group string, limit int) int {
	t.Helper()
	name := fmt.Sprintf("filtro %q orden %q desc %v grupo %q tanda %d", text, sortKey, desc, group, limit)
	f := e.filter(text, "Ana")
	want := e.full.Apply(f, e.svc.Today())
	e.full.Sort(want, sortKey, desc)
	got, err := e.svc.Table(context.Background(), e.head, boards.ViewQuery{Filter: f, Today: e.svc.Today(), Sort: sortKey, Desc: desc}, group, limit)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	total, closed := boards.Totals(want)
	if got.Total != total || got.Closed != closed {
		t.Fatalf("%s: totales %d/%d, no %d/%d", name, got.Total, got.Closed, total, closed)
	}
	page := want[:min(len(want), limit)]
	if !slices.Equal(ids(got.Items), ids(page)) {
		t.Fatalf("%s: filas\n%s\nno\n%s", name, refs(got.Items), refs(page))
	}
	if len(page) > 0 && !reflect.DeepEqual(got.Items, page) {
		for i := range page {
			if !reflect.DeepEqual(got.Items[i], page[i]) {
				t.Fatalf("%s: el ítem %d es\n%+v\nno\n%+v", name, i, got.Items[i], page[i])
			}
		}
	}
	groups := e.full.GroupBy(want, group)
	if len(got.Groups) != len(groups) {
		t.Fatalf("%s: %d grupos, no %d", name, len(got.Groups), len(groups))
	}
	shown := map[uuid.UUID]bool{}
	for _, it := range page {
		shown[it.ID] = true
	}
	for i, w := range groups {
		g := got.Groups[i]
		n, c := boards.Totals(w.Items)
		rows := slices.DeleteFunc(slices.Clone(w.Items), func(it boards.Item) bool { return !shown[it.ID] })
		if g.Key != w.Key || g.Title != w.Title || g.Color != w.Color || g.Total != n || g.Closed != c {
			t.Fatalf("%s: grupo %d es %q «%s» %s %d/%d, no %q «%s» %s %d/%d", name, i, g.Key, g.Title, g.Color, g.Total, g.Closed, w.Key, w.Title, w.Color, n, c)
		}
		if !reflect.DeepEqual(g.Load, w.Load) {
			t.Fatalf("%s: carga del grupo «%s» %+v, no %+v", name, w.Title, g.Load, w.Load)
		}
		if !slices.Equal(ids(g.Items), ids(rows)) {
			t.Fatalf("%s: filas del grupo «%s»\n%s\nno\n%s", name, w.Title, refs(g.Items), refs(rows))
		}
	}
	return total
}

// cards compara las tarjetas con columnas por el campo.
func (e *tandas) cards(t *testing.T, text string, field boards.Field, limit int) {
	t.Helper()
	name := fmt.Sprintf("filtro %q columnas %q tanda %d", text, field.Name, limit)
	f := e.filter(text, "Ana")
	want := e.full.Apply(f, e.svc.Today())
	e.full.Sort(want, "", false)
	got, err := e.svc.Cards(context.Background(), e.head, boards.ViewQuery{Filter: f, Today: e.svc.Today()}, &field, limit)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	column := func(it boards.Item) string {
		v, ok := it.Values[field.ID]
		switch {
		case !ok:
			return ""
		case field.Kind == boards.KindSelect:
			return v.OptionID.String()
		}
		return v.IterationID.String()
	}
	columns := map[string]boards.ColumnTally{}
	for _, it := range e.full.Items {
		c := columns[column(it)]
		c.All++
		columns[column(it)] = c
	}
	var page []boards.Item
	projects := map[uuid.UUID]bool{}
	for _, it := range want {
		c := columns[column(it)]
		c.Matching++
		if c.Matching <= limit {
			page = append(page, it)
		} else if v, ok := e.full.EffortOf(it); ok {
			c.RestPoints += v
		}
		columns[column(it)] = c
		if !it.Draft {
			projects[it.ProjectID] = true
		}
	}
	total, closed := boards.Totals(want)
	if got.Total != total || got.Closed != closed || got.Unit != e.full.EffortName(want) {
		t.Fatalf("%s: %d/%d %q, no %d/%d %q", name, got.Total, got.Closed, got.Unit, total, closed, e.full.EffortName(want))
	}
	if !slices.Equal(ids(got.Items), ids(page)) {
		t.Fatalf("%s: tarjetas\n%s\nno\n%s", name, refs(got.Items), refs(page))
	}
	if !reflect.DeepEqual(got.Columns, columns) {
		t.Fatalf("%s: columnas %+v, no %+v", name, got.Columns, columns)
	}
	if len(got.Projects) != len(projects) || slices.ContainsFunc(got.Projects, func(p uuid.UUID) bool { return !projects[p] }) {
		t.Fatalf("%s: proyectos %v, no %v", name, got.Projects, projects)
	}
}

var tandaFilters = []string{
	"", "is:open", "is:closed", "motivo:resuelto", "motivo:no-se-hara", "is:aceptado", "tipo:idea", "is:pregunta", "tipo:épica", "tipo:DEFECTO", `tipo:"Defecto Fino"`, "tipo:ninguno",
	"columna:doing", "autor:ana", "autor:ÁNGEL", "autor:sam", "autor:ana,beto", "-autor:ana", "is:agent", "is:persona",
	"asignado:ana", "asignado:ÁNGEL", "asignado:sam", "asignado:yo", "asignado:*", "asignado:ninguno", "no:asignado", "agente:*", "agente:ana", "asignado:ana,ñu", "-asignado:ana", "-asignado:ÑU",
	"proyecto:ACUARIO", "proyecto:jighub", "proyecto:secreto", "proyecto:apagado", "proyecto:acuario proyecto:jighub",
	"hito:v1", "hito:ÚLTIMA", "hito:*", "hito:ninguno", "-hito:v1", "-hito:última",
	"no:etiqueta", "etiqueta:bug", "etiqueta:BUG", "etiqueta:fallo", "-etiqueta:fallo", "etiqueta:ñu", "-etiqueta:Ñu", `etiqueta:"área: web"`, "etiqueta:urgente etiqueta:bug", "etiqueta:fallo,ñu", "-etiqueta:urgente,ñu", "etiqueta:no-existe",
	"árbol", "ÁRBOL", "arbol", "ñandú", "NANDU", "100%", "%", "_", "a_b", `\`, `a\b`, "🎉", "σοφίας", "ΣΟΦΊΑ", "istanbul", "İSTANBUL", "kelvin k", "straße", "#103", "103", "#3", "acuario#10", "JIGHUB#1", "borrador", "notas", "nada-de-nada",
	"is:borrador", "no:borrador", "is:borrador árbol", "is:borrador is:open", "is:borrador is:closed",
	"estimacion:*", "sin:estimacion", "estimacion:>3", "estimacion:<=3", "estimacion:2..5", "estimacion:4",
	"vence:*", "sin:vencimiento", "is:vencido", "vence:<2026-11-01", "vence:2026-10-15..2026-11-15", "vence:>=2026-12-01",
	"creado:>2026-09-01", "actualizado:<=2026-10-20", "cerrado:2026-09-15..2026-10-15", "cerrado:>2026-10-01",
	"comenta:ana", "participa:ana", "cola:si",
	"Prioridad:álta", "prioridad:MEDIA", "Prioridad:nada", "no:Prioridad", "Estado:\"En curso\"",
	"Puntos:3", "Puntos:2,5", "Puntos:>2", "Puntos:>=2,5", "Puntos:<0", "Puntos:<=1", "Puntos:1..3", "Puntos:..1", "Puntos:8..", "Puntos:..", "Puntos:abc", "Puntos:0.1..0.2", "no:Puntos",
	"Área:web", "Área:ñ", "Área:ÁRBOL", "Área:%", "Área:_", "Área:1", "no:Área", `Área:""`,
	"Entrega:2026-10-15", "Entrega:>2026-10-15", "Entrega:2026-10-05..2026-10-20", "Entrega:mal", "no:Entrega",
	`Sprint:"Iteración 2"`, "Sprint:@actual", "Sprint:@anterior", "Sprint:@siguiente", "no:Sprint",
	"is:open etiqueta:bug asignado:ana,beto Puntos:>1", "proyecto:acuario is:closed no:Área hito:*",
	"autor:\x00", "\x00", "a\xffb", "asignado:\x00",
	strings.Repeat("Puntos:>0 ", 45),
}

func (e *tandas) keys() []string {
	keys := []string{"", boards.ColTitle, boards.ColRef, boards.ColStatus, boards.ColAssignees, boards.ColLabels, boards.ColMilestone, boards.ColProject, boards.ColKind, boards.ColType, boards.ColColumn, "no-es-columna", uuid.Nil.String()}
	for _, f := range e.full.Fields {
		keys = append(keys, f.ID.String())
	}
	return keys
}

func TestTandasComoEnMemoria(t *testing.T) {
	e := seedTandas(t)
	keys := e.keys()
	run := func(t *testing.T) {
		t.Helper()
		// Cada orden en los dos sentidos y cada agrupación, con todo y con un filtro.
		for _, k := range keys {
			for _, text := range []string{"", "is:open"} {
				for _, desc := range []bool{false, true} {
					e.table(t, text, k, desc, "", 1000)
					e.table(t, text, k, desc, "", 9)
				}
				e.table(t, text, "", false, k, 13)
				e.table(t, text, boards.ColTitle, true, k, 1000)
			}
		}
		// Cada filtro, con un orden, un grupo y una tanda cualesquiera.
		some := 0
		for _, text := range tandaFilters {
			if e.table(t, text, pickOne(e.rng, keys), e.rng.IntN(2) == 0, pickOne(e.rng, keys), pickOne(e.rng, []int{1, 7, 1000})) > 0 {
				some++
			}
			e.table(t, text, "", false, boards.ColAssignees, 5)
			for _, f := range e.full.Fields {
				if f.Selectable() {
					e.cards(t, text, f, pickOne(e.rng, []int{1, 4, 1000}))
				}
			}
		}
		// Que los filtros no pasen por comparar dos listas vacías.
		if some < len(tandaFilters)*2/3 {
			t.Fatalf("solo %d de %d filtros dejan algo", some, len(tandaFilters))
		}
	}
	t.Run("con campo de esfuerzo", run)

	// Sin ningún campo numérico lo que se suma es la estimación de los issues.
	e.full.Fields = slices.DeleteFunc(e.full.Fields, func(f boards.Field) bool {
		if f.Kind != boards.KindNumber {
			return false
		}
		if _, err := e.pool.Exec(context.Background(), `DELETE FROM board_fields WHERE id = $1`, f.ID); err != nil {
			t.Fatal(err)
		}
		return true
	})
	e.reload(t)
	keys = e.keys()
	t.Run("con estimaciones", func(t *testing.T) {
		for _, text := range []string{"", "is:open", "is:borrador", "proyecto:jighub", "estimacion:>2"} {
			e.table(t, text, "", false, boards.ColAssignees, 6)
			e.table(t, text, boards.ColAssignees, true, boards.ColAssignees, 1000)
			e.cards(t, text, e.full.Fields[0], 3)
		}
	})
}
