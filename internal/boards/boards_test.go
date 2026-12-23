package boards_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

type env struct {
	pool  *pgxpool.Pool
	q     *store.Queries
	iss   *issues.Service
	svc   *boards.Service
	org   store.Organization
	ana   store.User
	cp    conv.Project // acuario
	cp2   conv.Project // jighub
	p1    store.Project
	p2    store.Project
	actor conv.Actor
	board boards.Board
}

func setup(t *testing.T) env {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(slug string) (store.Project, conv.Project) {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "internal"})
		if err != nil {
			t.Fatal(err)
		}
		return p, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: slug}
	}
	p1, cp1 := mk("acuario")
	p2, cp2 := mk("jighub")
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	c := conv.New(pool, q)
	l := labels.New(q, c)
	iss := issues.New(pool, q, c, l)
	svc := boards.New(pool, q, iss, l)
	svc.Hook()
	actor := conv.User(ana.ID, "ana")
	b, err := svc.Create(ctx, org.ID, actor, boards.BoardInput{Title: "Camino a v1"})
	if err != nil {
		t.Fatal(err)
	}
	return env{pool: pool, q: q, iss: iss, svc: svc, org: org, ana: ana, cp: cp1, cp2: cp2, p1: p1, p2: p2, actor: actor, board: b}
}

func (e env) issue(t *testing.T, p conv.Project, title string) issues.Issue {
	t.Helper()
	i, err := e.iss.Create(context.Background(), p, e.actor, issues.CreateInput{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func (e env) add(t *testing.T, p store.Project, number int) uuid.UUID {
	t.Helper()
	id, err := e.svc.AddIssue(context.Background(), e.board, p.ID, number, e.actor)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e env) load(t *testing.T) *boards.Data {
	t.Helper()
	d, err := e.svc.Load(context.Background(), e.board, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (e env) status(t *testing.T, d *boards.Data) boards.Field {
	t.Helper()
	f, ok := d.FieldByName("Estado")
	if !ok {
		t.Fatal("falta el campo Estado")
	}
	return f
}

func optName(f boards.Field, it boards.Item) string {
	v, ok := it.Values[f.ID]
	if !ok {
		return ""
	}
	o, _ := f.Option(v.OptionID)
	return o.Name
}

func TestCreateDefaults(t *testing.T) {
	e := setup(t)
	d := e.load(t)
	f := e.status(t, d)
	if f.Kind != boards.KindSelect || len(f.Options) != 3 || f.Options[2].Name != "Hecho" {
		t.Fatalf("campo Estado = %+v", f)
	}
	if len(d.Views) != 2 || d.Views[0].Layout != boards.LayoutTable || d.Views[1].Layout != boards.LayoutBoard || d.Views[1].Config.Field != f.ID.String() {
		t.Fatalf("vistas = %+v", d.Views)
	}
	if len(d.Rules) != 3 {
		t.Fatalf("reglas = %+v", d.Rules)
	}
	if e.board.Number != 1 || e.board.Visibility != authz.VisInternal {
		t.Fatalf("tablero = %+v", e.board)
	}
	b2, err := e.svc.Create(context.Background(), e.org.ID, e.actor, boards.BoardInput{Title: "  Otro   tablero ", Visibility: "public"})
	if err != nil || b2.Number != 2 || b2.Title != "Otro tablero" {
		t.Fatalf("segundo = %+v %v", b2, err)
	}
	if _, err := e.svc.Create(context.Background(), e.org.ID, e.actor, boards.BoardInput{Title: " "}); err != boards.ErrTitle {
		t.Fatalf("título vacío: %v", err)
	}
	if _, err := e.svc.Create(context.Background(), e.org.ID, e.actor, boards.BoardInput{Title: "x", Visibility: "secreto"}); err != boards.ErrVisibility {
		t.Fatalf("visibilidad: %v", err)
	}
}

// Un tablero con issues de dos proyectos: el estado es el vivo, y la automatización mueve a Hecho al cerrar y vuelve al reabrir.
func TestItemsAcrossProjectsAndAutomation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.issue(t, e.cp, "Subasta no cierra")
	b := e.issue(t, e.cp2, "Falla el login")
	ia := e.add(t, e.p1, a.Number)
	e.add(t, e.p2, b.Number)
	if _, err := e.svc.AddIssue(ctx, e.board, e.p1.ID, a.Number, e.actor); err != boards.ErrAlready {
		t.Fatalf("duplicado: %v", err)
	}
	if _, err := e.svc.AddIssue(ctx, e.board, e.p1.ID, 999, e.actor); err != boards.ErrIssue {
		t.Fatalf("issue inexistente: %v", err)
	}
	if _, err := e.svc.AddDraft(ctx, e.board, "  ", "", e.actor); err != boards.ErrDraftTitle {
		t.Fatalf("borrador sin título: %v", err)
	}
	if _, err := e.svc.AddDraft(ctx, e.board, "Pensar la migración", "notas", e.actor); err != nil {
		t.Fatal(err)
	}
	d := e.load(t)
	f := e.status(t, d)
	if len(d.Items) != 3 {
		t.Fatalf("ítems = %d", len(d.Items))
	}
	for _, it := range d.Items {
		if optName(f, it) != "Por hacer" {
			t.Fatalf("al añadir, Por hacer: %s = %q", it.Ref(), optName(f, it))
		}
	}
	if d.Items[0].Ref() != "acuario#1" || d.Items[1].Ref() != "jighub#1" || !d.Items[2].Draft {
		t.Fatalf("orden y referencias: %s %s", d.Items[0].Ref(), d.Items[1].Ref())
	}
	// Cerrar el issue (el hook de issues avisa): pasa a Hecho y la tabla lo ve cerrado.
	if err := e.iss.Close(ctx, e.cp, a.Number, e.actor, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	d = e.load(t)
	if it := d.Items[0]; it.State != "closed" || optName(f, it) != "Hecho" {
		t.Fatalf("cerrado: %+v %q", it.State, optName(f, it))
	}
	if err := e.iss.Reopen(ctx, e.cp, a.Number, e.actor); err != nil {
		t.Fatal(err)
	}
	d = e.load(t)
	if it := d.Items[0]; it.State != "open" || optName(f, it) != "Por hacer" {
		t.Fatalf("reabierto: %+v %q", it.State, optName(f, it))
	}
	// Una edición manual no se pisa hasta que el issue cambie otra vez.
	if err := e.svc.SetValue(ctx, e.board, ia, f.ID, "En curso", "ana"); err != nil {
		t.Fatal(err)
	}
	d = e.load(t)
	if optName(f, d.Items[0]) != "En curso" {
		t.Fatalf("manual = %q", optName(f, d.Items[0]))
	}
}

// Sin el hook (un cierre que nadie avisó), leer el tablero aplica la regla.
func TestReconcileSafetyNet(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.issue(t, e.cp, "Algo")
	e.add(t, e.p1, a.Number)
	e.iss.OnState = nil
	if err := e.iss.Close(ctx, e.cp, a.Number, e.actor, issues.NotPlanned, 0); err != nil {
		t.Fatal(err)
	}
	d := e.load(t)
	f := e.status(t, d)
	if optName(f, d.Items[0]) != "Hecho" {
		t.Fatalf("la red de seguridad no aplicó la regla: %q", optName(f, d.Items[0]))
	}
	// Leer otra vez no repite nada: el valor manual se queda.
	id := d.Items[0].ID
	if err := e.svc.SetValue(ctx, e.board, id, f.ID, "En curso", "ana"); err != nil {
		t.Fatal(err)
	}
	if optName(f, e.load(t).Items[0]) != "En curso" {
		t.Fatal("la regla se aplicó dos veces")
	}
}

func TestHiddenProjects(t *testing.T) {
	e := setup(t)
	a := e.issue(t, e.cp, "Visible")
	b := e.issue(t, e.cp2, "Secreto")
	e.add(t, e.p1, a.Number)
	e.add(t, e.p2, b.Number)
	d, err := e.svc.Load(context.Background(), e.board, func(id uuid.UUID) bool { return id == e.p1.ID })
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 1 || d.Hidden != 1 || d.Items[0].Title != "Visible" {
		t.Fatalf("items=%d hidden=%d", len(d.Items), d.Hidden)
	}
	// La lista tampoco cuenta lo que no se puede leer (los borradores sí).
	list, err := e.svc.List(context.Background(), e.board.OrgID, func(id uuid.UUID) bool { return id == e.p1.ID })
	if err != nil || len(list) != 1 || list[0].Items != 1 {
		t.Fatalf("lista: %+v %v", list, err)
	}
}

func TestFieldsAndValues(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.issue(t, e.cp, "Uno")
	it := e.add(t, e.p1, a.Number)
	prio, err := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Prioridad", Kind: boards.KindSelect, Options: []boards.OptionInput{{Name: "Alta", Color: "#C2410C"}, {Name: "Baja"}}})
	if err != nil || len(prio.Options) != 2 || prio.Options[0].Color != "c2410c" || prio.Options[1].Color == "" {
		t.Fatalf("prioridad = %+v %v", prio, err)
	}
	if _, err := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "prioridad", Kind: boards.KindText}); err != boards.ErrFieldTaken {
		t.Fatalf("nombre repetido: %v", err)
	}
	for _, bad := range []string{"Con:dos", `Con"comillas`, " "} {
		if _, err := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: bad, Kind: boards.KindText}); err != boards.ErrFieldName {
			t.Fatalf("nombre %q: %v", bad, err)
		}
	}
	if _, err := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Raro", Kind: "color"}); err != boards.ErrFieldKind {
		t.Fatalf("tipo: %v", err)
	}
	pts, _ := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Puntos", Kind: boards.KindNumber})
	due, _ := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Entrega", Kind: boards.KindDate})
	note, _ := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Notas", Kind: boards.KindText})

	set := func(f boards.Field, v string) error { return e.svc.SetValue(ctx, e.board, it, f.ID, v, "ana") }
	if err := set(prio, "alta"); err != nil {
		t.Fatal(err)
	}
	if err := set(pts, "2,5"); err != nil {
		t.Fatal(err)
	}
	if err := set(due, "2027-01-31"); err != nil {
		t.Fatal(err)
	}
	if err := set(note, "revisar con Ana"); err != nil {
		t.Fatal(err)
	}
	if set(pts, "mucho") != boards.ErrNumber || set(due, "31/01/2027") != boards.ErrDate || set(prio, "urgente") != boards.ErrOption {
		t.Fatal("valores inválidos se rechazan")
	}
	d := e.load(t)
	v := d.Items[0].Values
	if o, _ := prio.Option(v[prio.ID].OptionID); o.Name != "Alta" || v[pts.ID].Number != 2.5 || v[due.ID].Date.Format("2006-01-02") != "2027-01-31" || v[note.ID].Text != "revisar con Ana" {
		t.Fatalf("valores = %+v", v)
	}
	if err := set(pts, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.load(t).Items[0].Values[pts.ID]; ok {
		t.Fatal("vacío quita el valor")
	}
	// Borrar una opción deja al ítem sin valor en ese campo; borrar el campo borra sus valores.
	if err := e.svc.DeleteOption(ctx, e.board, authz.ActorOf(e.ana), prio.Options[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.load(t).Items[0].Values[prio.ID]; ok {
		t.Fatal("borrar la opción quita el valor")
	}
	if err := e.svc.DeleteField(ctx, e.board, authz.ActorOf(e.ana), note.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.load(t).Items[0].Values[note.ID]; ok {
		t.Fatal("borrar el campo quita sus valores")
	}
	if err := e.svc.SetValue(ctx, e.board, uuid.New(), prio.ID, "Baja", "ana"); err != boards.ErrItem {
		t.Fatalf("ítem ajeno: %v", err)
	}
}

func TestIterations(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	start := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
	f, err := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Iteración", Kind: boards.KindIteration, IterStart: start, IterDays: 14, IterCount: 3})
	if err != nil || len(f.Iterations) != 3 {
		t.Fatalf("iteraciones = %+v %v", f, err)
	}
	if !f.Iterations[1].Start.Equal(start.AddDate(0, 0, 14)) || f.Iterations[0].End().Format("2006-01-02") != "2027-01-17" || f.Iterations[2].Title != "Iteración 3" {
		t.Fatalf("consecutivas: %+v", f.Iterations)
	}
	more, err := e.svc.AddIterations(ctx, e.board, f.ID, 2)
	if err != nil || len(more) != 2 || !more[0].Start.Equal(start.AddDate(0, 0, 42)) || more[0].Title != "Iteración 4" {
		t.Fatalf("más = %+v %v", more, err)
	}
	if _, err := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Otra", Kind: boards.KindIteration, IterDays: 0}); err != boards.ErrIterDays {
		t.Fatalf("duración: %v", err)
	}
	d := e.load(t)
	fl, _ := d.FieldByName("Iteración")
	cur, ok := boards.CurrentIteration(fl, start.AddDate(0, 0, 16))
	if !ok || cur.Title != "Iteración 2" {
		t.Fatalf("actual = %+v %v", cur, ok)
	}
	if _, ok := boards.CurrentIteration(fl, start.AddDate(0, 0, -1)); ok {
		t.Fatal("antes de empezar no hay iteración actual")
	}
	if _, err := e.svc.UpdateIteration(ctx, e.board, fl.Iterations[0].ID, "Sprint 1", start, 7); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteIteration(ctx, e.board, authz.ActorOf(e.ana), fl.Iterations[2].ID); err != nil {
		t.Fatal(err)
	}
	fl2, _ := e.load(t).FieldByName("Iteración")
	if len(fl2.Iterations) != 4 || fl2.Iterations[0].Title != "Sprint 1" || fl2.Iterations[0].Days != 7 {
		t.Fatalf("tras editar = %+v", fl2.Iterations)
	}
}

func TestFilterSortGroupAndProgress(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	start := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
	iter, _ := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Iteración", Kind: boards.KindIteration, IterStart: start, IterDays: 14, IterCount: 2})
	prio, _ := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Prioridad", Kind: boards.KindSelect, Options: []boards.OptionInput{{Name: "Alta"}, {Name: "Baja"}}})
	pts, _ := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Puntos", Kind: boards.KindNumber})

	i1 := e.issue(t, e.cp, "Subasta no cierra")
	i2 := e.issue(t, e.cp, "Pujas duplicadas")
	i3 := e.issue(t, e.cp2, "Falla el login")
	id1, id2, id3 := e.add(t, e.p1, i1.Number), e.add(t, e.p1, i2.Number), e.add(t, e.p2, i3.Number)
	idD, _ := e.svc.AddDraft(ctx, e.board, "Pensar la migración", "", e.actor)
	set := func(item uuid.UUID, f boards.Field, v string) {
		t.Helper()
		if err := e.svc.SetValue(ctx, e.board, item, f.ID, v, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	set(id1, prio, "Alta")
	set(id2, prio, "Baja")
	set(id3, prio, "Alta")
	set(id1, pts, "5")
	set(id2, pts, "2")
	set(id3, pts, "8")
	set(id1, iter, "Iteración 1")
	set(id2, iter, "Iteración 1")
	set(id3, iter, "Iteración 2")
	_ = idD
	if err := e.iss.Close(ctx, e.cp, i1.Number, e.actor, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.iss.Assign(ctx, e.cp2, i3.Number, e.actor, "ana"); err != nil {
		t.Fatal(err)
	}
	d := e.load(t)
	today := start.AddDate(0, 0, 3)
	count := func(q string) int { return len(d.Apply(boards.ParseFilter(q, d.Fields), today)) }
	cases := map[string]int{
		"":                         4,
		"is:open":                  3, // 2 issues abiertos + el borrador
		"is:closed":                1,
		"prioridad:alta":           2,
		"prioridad:alta is:open":   1,
		"no:prioridad":             1, // el borrador
		"puntos:>3":                2,
		"puntos:2..5":              2,
		"puntos:<=2":               1,
		"iteración:@actual":        2,
		"iteración:@siguiente":     1,
		`iteración:"Iteración 2"`:  1,
		"proyecto:jighub":          1,
		"is:borrador":              1,
		"no:borrador":              3,
		"asignado:ana":             1,
		"no:asignado":              3, // dos issues sin asignar y el borrador
		"pujas":                    1,
		"jighub#1":                 1,
		"#2":                       1,
		"prioridad:alta puntos:>6": 1,
		"estado:Hecho":             1,
		"tipo:idea":                0,
	}
	for q, want := range cases {
		if got := count(q); got != want {
			t.Errorf("filtro %q: %d, quiero %d", q, got, want)
		}
	}
	// Orden: puntos descendente con el borrador (sin valor) al final; por proyecto y por título.
	items := d.Apply(boards.Filter{}, today)
	d.Sort(items, pts.ID.String(), true)
	if items[0].Number != 1 || items[0].ProjectSlug != "jighub" || !items[3].Draft {
		t.Fatalf("orden por puntos desc: %s %s %s %s", items[0].Ref(), items[1].Ref(), items[2].Ref(), items[3].Ref())
	}
	d.Sort(items, boards.ColTitle, false)
	if items[0].Title != "Falla el login" {
		t.Fatalf("orden por título: %s", items[0].Title)
	}
	d.Sort(items, boards.ColRef, true)
	if items[len(items)-1].Draft != true && items[0].ProjectSlug != "jighub" {
		t.Fatalf("orden por referencia: %s", items[0].Ref())
	}
	// Agrupar por prioridad: el orden de las opciones, y «Sin prioridad» al final.
	gs := d.GroupBy(d.Apply(boards.Filter{}, today), prio.ID.String())
	if len(gs) != 3 || gs[0].Title != "Alta" || len(gs[0].Items) != 2 || gs[1].Title != "Baja" || gs[2].Title != "Sin prioridad" {
		t.Fatalf("grupos = %+v", gs)
	}
	// Progreso por iteración: la 1 tiene 2 issues y 1 cerrado; la 2 tiene 1 abierto; el borrador no tiene iteración.
	pr := d.ProgressOf(d.Fields[1], d.Items) // Iteración es el segundo campo (tras Estado)
	if d.Fields[1].ID != iter.ID || len(pr) != 3 || pr[0].Total != 2 || pr[0].Closed != 1 || pr[0].Percent() != 50 || pr[1].Total != 1 || pr[1].Closed != 0 || pr[2].Total != 1 || pr[2].Title != "Sin iteración" {
		t.Fatalf("progreso = %+v", pr)
	}
	if total, closed := boards.Totals(d.Items); total != 4 || closed != 1 {
		t.Fatalf("totales = %d %d", total, closed)
	}
	// El filtro vuelve a escribirse en su forma canónica.
	if got := boards.ParseFilter(`prioridad:alta "Prioridad":Baja no:puntos is:open`, d.Fields).String(); !strings.Contains(got, "is:open") || !strings.Contains(got, "Prioridad:alta") || !strings.Contains(got, "no:Puntos") {
		t.Fatalf("canónico = %q", got)
	}
}

func TestConvertDraftAndSearch(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.issue(t, e.cp, "Subasta no cierra")
	e.issue(t, e.cp2, "Falla el login")
	id, err := e.svc.AddDraft(ctx, e.board, "Revisar tiempos de cierre", "mirar el reloj", e.actor)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UpdateDraft(ctx, e.board, id, "Revisar tiempos de cierre de la subasta", "mirar el reloj", e.actor); err != nil {
		t.Fatal(err)
	}
	iss, err := e.svc.ConvertDraft(ctx, e.board, id, e.cp, e.actor)
	if err != nil || iss.Number != 2 || iss.Title != "Revisar tiempos de cierre de la subasta" {
		t.Fatalf("convertido = %+v %v", iss, err)
	}
	d := e.load(t)
	if d.Items[0].Draft || d.Items[0].Ref() != "acuario#2" || d.Items[0].State != "open" {
		t.Fatalf("el ítem ya es el issue: %+v", d.Items[0])
	}
	if _, err := e.svc.ConvertDraft(ctx, e.board, id, e.cp, e.actor); err != boards.ErrNotDraft {
		t.Fatalf("convertir dos veces: %v", err)
	}
	if err := e.svc.UpdateDraft(ctx, e.board, id, "x", "", e.actor); err != boards.ErrNotDraft {
		t.Fatalf("editar un issue como borrador: %v", err)
	}
	projects := []store.Project{e.p1, e.p2}
	ms, err := e.svc.SearchIssues(ctx, projects, "login", 10)
	if err != nil || len(ms) != 1 || ms[0].Ref() != "jighub#1" {
		t.Fatalf("por título = %+v %v", ms, err)
	}
	ms, _ = e.svc.SearchIssues(ctx, projects, "#1", 10)
	if len(ms) != 2 {
		t.Fatalf("#1 existe en los dos proyectos: %+v", ms)
	}
	ms, _ = e.svc.SearchIssues(ctx, projects, "acuario#1", 10)
	if len(ms) != 1 || ms[0].Number != a.Number || ms[0].ProjectSlug != "acuario" {
		t.Fatalf("proyecto#n = %+v", ms)
	}
	ms, _ = e.svc.SearchIssues(ctx, projects, "http://localhost:8080/equipo/jighub/issues/1", 10)
	if len(ms) != 1 || ms[0].ProjectSlug != "jighub" {
		t.Fatalf("dirección = %+v", ms)
	}
	if ms, _ = e.svc.SearchIssues(ctx, projects, "http://localhost:8080/ajena/jighub/issues/1", 10); len(ms) != 0 {
		t.Fatalf("la dirección de otra organización nombró un issue de esta: %+v", ms)
	}
	ms, _ = e.svc.SearchIssues(ctx, projects, "equipo/acuario#1", 10)
	if len(ms) != 1 || ms[0].ProjectSlug != "acuario" {
		t.Fatalf("organización/proyecto#n = %+v", ms)
	}
	if ms, _ = e.svc.SearchIssues(ctx, projects, "ajena/acuario#1", 10); len(ms) != 0 {
		t.Fatalf("la referencia a otra organización nombró un issue de esta: %+v", ms)
	}
	if ms, _ = e.svc.SearchIssues(ctx, []store.Project{e.p1}, "jighub#1", 10); len(ms) != 0 {
		t.Fatalf("un proyecto que no puedes leer no sale: %+v", ms)
	}
	if got := e.svc.LocalRef(ctx, e.board, "equipo/acuario#1"); got != "acuario#1" {
		t.Fatalf("la organización del tablero sobra: %q", got)
	}
	if got := e.svc.LocalRef(ctx, e.board, "ajena/acuario#1"); got != "ajena/acuario#1" {
		t.Fatalf("la de otra organización no se quita: %q", got)
	}
	found, problems, err := e.svc.ResolveRefs(ctx, projects, "acuario#1, #1 jighub#1 jighub#9 texto")
	if err != nil || len(found) != 2 || len(problems) != 3 {
		t.Fatalf("refs = %+v %v %v", found, problems, err)
	}
}

func TestClosedBoardAndDelete(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a := e.issue(t, e.cp, "Uno")
	it := e.add(t, e.p1, a.Number)
	b, err := e.svc.SetClosed(ctx, e.board, true)
	if err != nil || !b.Closed() {
		t.Fatal(err)
	}
	if _, err := e.svc.AddDraft(ctx, b, "x", "", e.actor); err != boards.ErrClosed {
		t.Fatalf("añadir a uno cerrado: %v", err)
	}
	if err := e.svc.Remove(ctx, b, authz.ActorOf(e.ana), it); err != boards.ErrClosed {
		t.Fatalf("quitar en uno cerrado: %v", err)
	}
	if _, err := e.svc.Load(ctx, b, nil); err != nil {
		t.Fatalf("un cerrado se lee: %v", err)
	}
	b, _ = e.svc.SetClosed(ctx, b, false)
	if err := e.svc.Remove(ctx, b, authz.ActorOf(e.ana), it); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Remove(ctx, b, authz.ActorOf(e.ana), it); err != boards.ErrItem {
		t.Fatalf("quitar dos veces: %v", err)
	}
	if got, err := e.iss.Get(ctx, e.cp, a.Number); err != nil || !got.Open() {
		t.Fatal("quitar el ítem no toca el issue")
	}
	if err := e.svc.Delete(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Get(ctx, e.org.ID, b.Number); err != boards.ErrNotFound {
		t.Fatalf("borrado: %v", err)
	}
}

func TestViewsAndRules(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	d := e.load(t)
	f := e.status(t, d)
	v, err := e.svc.AddView(ctx, e.board, "Hoja", boards.LayoutRoadmap, boards.ViewConfig{Field: f.ID.String()})
	if err != nil || v.Layout != boards.LayoutRoadmap {
		t.Fatalf("vista = %+v %v", v, err)
	}
	if _, err := e.svc.AddView(ctx, e.board, "x", "mosaico", boards.ViewConfig{}); err != boards.ErrLayout {
		t.Fatalf("tipo: %v", err)
	}
	if _, err := e.svc.UpdateView(ctx, e.board, v.ID, "Hoja de ruta", boards.LayoutTable, boards.ViewConfig{Sort: boards.ColTitle, Desc: true, Group: f.ID.String(), Filter: "is:open"}); err != nil {
		t.Fatal(err)
	}
	d = e.load(t)
	got, _ := d.View(v.ID)
	if got.Name != "Hoja de ruta" || got.Config.Sort != boards.ColTitle || !got.Config.Desc || got.Config.Filter != "is:open" {
		t.Fatalf("vista guardada = %+v", got)
	}
	for _, vv := range d.Views[:2] {
		if err := e.svc.DeleteView(ctx, e.board, authz.ActorOf(e.ana), vv.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.DeleteView(ctx, e.board, authz.ActorOf(e.ana), v.ID); err == nil {
		t.Fatal("la última vista no se borra")
	}
	// Reglas: la opción debe ser de un campo de selección del tablero.
	txt, _ := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Notas", Kind: boards.KindText})
	if err := e.svc.SetRule(ctx, e.board, boards.TriggerClosed, txt.ID, f.Options[0].ID); err != boards.ErrRule {
		t.Fatalf("campo de texto: %v", err)
	}
	other, _ := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Prioridad", Kind: boards.KindSelect, Options: []boards.OptionInput{{Name: "Alta"}}})
	if err := e.svc.SetRule(ctx, e.board, boards.TriggerClosed, f.ID, other.Options[0].ID); err != boards.ErrRule {
		t.Fatalf("opción de otro campo: %v", err)
	}
	if err := e.svc.SetRule(ctx, e.board, "borrado", f.ID, f.Options[0].ID); err != boards.ErrTrigger {
		t.Fatalf("evento: %v", err)
	}
	if err := e.svc.ClearRule(ctx, e.board, boards.TriggerClosed); err != nil {
		t.Fatal(err)
	}
	a := e.issue(t, e.cp, "Uno")
	e.add(t, e.p1, a.Number)
	_ = e.iss.Close(ctx, e.cp, a.Number, e.actor, issues.Resolved, 0)
	d = e.load(t)
	if optName(f, d.Items[0]) != "Por hacer" {
		t.Fatalf("sin regla de cierre no cambia: %q", optName(f, d.Items[0]))
	}
}

func TestAccess(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	az := authz.New(e.q)
	acc := boards.Access{Authz: az}
	mk := func(handle, role string) authz.Actor {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		return authz.ActorOf(u)
	}
	reader, maint, outsider := mk("lola", "reader"), mk("mario", "maintainer"), mk("fuera", "")
	board := func(vis string) boards.Board {
		b, err := e.svc.Create(ctx, e.org.ID, e.actor, boards.BoardInput{Title: "T " + vis, Visibility: vis})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	pub, internal, private := board("public"), board("internal"), board("private")
	type row struct {
		who   authz.Actor
		b     boards.Board
		read  bool
		edit  bool
		label string
	}
	for _, r := range []row{
		{authz.Anonymous(), pub, true, false, "anónimo/público"},
		{authz.Anonymous(), internal, false, false, "anónimo/interno"},
		{outsider, pub, true, false, "ajeno/público"},
		{outsider, internal, false, false, "ajeno/interno"},
		{reader, internal, true, false, "lector/interno"},
		{reader, private, false, false, "lector/privado"},
		{maint, private, true, true, "mantenedor/privado"},
		{maint, internal, true, true, "mantenedor/interno"},
	} {
		if got := acc.CanRead(ctx, r.who, r.b); got != r.read {
			t.Errorf("%s leer = %v", r.label, got)
		}
		if got := acc.CanEdit(ctx, r.who, e.org.ID); got != r.edit {
			t.Errorf("%s editar = %v", r.label, got)
		}
	}
	// Un proyecto interno lo lee el lector de la organización, no el ajeno.
	if rd := acc.Readable(ctx, reader); !rd(e.p1.ID) {
		t.Error("el lector ve el proyecto interno")
	}
	if rd := acc.Readable(ctx, outsider); rd(e.p1.ID) {
		t.Error("el ajeno no ve el proyecto interno")
	}
	// Un token con alcance de solo lectura no puede editar aunque su titular sí.
	tok := maint.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.OrgRead: true}})
	if acc.CanEdit(ctx, tok, e.org.ID) {
		t.Error("el token sin org.project.create no edita")
	}
}
