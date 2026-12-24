package issues_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/store"
)

type env struct {
	pool *pgxpool.Pool
	svc  *issues.Service
	q    *store.Queries
	proj store.Project
	cp   conv.Project
	ana  store.User
	bot  store.User
	conv *conv.Service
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
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	bot, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "robot", DisplayName: "Robot"})
	if _, err := pool.Exec(ctx, "UPDATE users SET kind = 'agent', responsible_user_id = $1 WHERE id = $2", ana.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	// Los lands por socket de «robot» son de esa cuenta porque alguien vinculó el nombre.
	if _, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{"robot"}, UserID: bot.ID, CreatedBy: bot.ID}); err != nil {
		t.Fatal(err)
	}
	c := conv.New(pool, q)
	return env{pool: pool, svc: issues.New(pool, q, c, labels.New(q, c)), q: q, proj: p, ana: ana, bot: bot, conv: c,
		cp: conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}}
}

func (e env) land(t *testing.T, tx int64, kind, motive, task string, of *int64) {
	t.Helper()
	if err := e.q.UpsertTrunkRecord(context.Background(), store.UpsertTrunkRecordParams{
		ProjectID: e.proj.ID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: of, Agent: "robot", Motive: motive, Task: task, Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCreateCloseReopenAndNumbers(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	a, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "  Falla   el login ", Body: "Pasa con @robot, mira #99"})
	if err != nil || a.Number != 1 || a.Title != "Falla el login" {
		t.Fatalf("a = %+v %v", a, err)
	}
	b, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Segundo", Assignees: []string{"robot"}})
	if err != nil || b.Number != 2 {
		t.Fatalf("b = %+v %v", b, err)
	}
	if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: " "}); err != issues.ErrTitle {
		t.Fatalf("título vacío: %v", err)
	}
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.Duplicate, 0); err != issues.ErrDuplicate {
		t.Fatalf("duplicado sin original: %v", err)
	}
	for _, of := range []int{2, 99} { // él mismo y uno que no está: el «no» nombra el número
		if err := e.svc.Close(ctx, e.cp, 2, ana, issues.Duplicate, of); !errors.Is(err, issues.ErrDuplicate) || !strings.Contains(err.Error(), "#"+strconv.Itoa(of)) {
			t.Fatalf("duplicado de #%d: %v", of, err)
		}
	}
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.Duplicate, 1); err != nil {
		t.Fatal(err)
	}
	got, _ := e.svc.Load(ctx, e.cp, 2)
	if got.Open() || got.CloseReason != issues.Duplicate || got.DuplicateOf != 1 || len(got.Assignees) != 1 || got.Assignees[0].Kind != "agent" {
		t.Fatalf("cerrado = %+v", got)
	}
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.Resolved, 0); err != issues.ErrState {
		t.Fatalf("doble cierre: %v", err)
	}
	if err := e.svc.Reopen(ctx, e.cp, 2, ana); err != nil {
		t.Fatal(err)
	}
	// el #1 menciona a #99, que no existe: no se enlaza; la conversación del #2 tiene sus eventos
	cv, err := e.conv.Load(ctx, issues.Subject(e.cp, 2), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, en := range cv.Entries {
		if en.Event != nil {
			kinds = append(kinds, en.Event.Kind)
		}
	}
	if !reflect.DeepEqual(kinds, []string{"assigned", "closed", "reopened"}) {
		t.Fatalf("eventos = %v", kinds)
	}
}

func TestFixesCloseOnGreenAndReopenOnRevert(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Uno", Assignees: []string{"ana"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Dos"}); err != nil {
		t.Fatal(err)
	}
	// El escaneo arranca en la punta de cuando se abrió el primer issue (0): estos lands son posteriores.
	e.land(t, 1, "land", "refactor sin relación", "limpiar", nil)
	e.land(t, 2, "land", "arregla el login, fixes #1 y #2", "autenticación #1", nil)
	e.land(t, 3, "land", "menciona #2 sin cerrar", "otra", nil)
	proj := e.proj
	sync := func(green *uint64, tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Green: green, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	one := uint64(1)
	sync(&one, 3) // el @2 todavía no está en verde: nada se cierra
	if i, _ := e.svc.Get(ctx, e.cp, 1); !i.Open() {
		t.Fatal("#1 se cerró antes de @verde")
	}
	two := uint64(2)
	sync(&two, 3)
	for _, n := range []int{1, 2} {
		i, _ := e.svc.Get(ctx, e.cp, n)
		if i.Open() || i.CloseReason != issues.Resolved || i.ClosedByTx != 2 {
			t.Fatalf("#%d = %+v", n, i)
		}
	}
	// Avisos: ana (autora y asignada) no se avisa a sí misma… el sistema sí le avisa porque actúa jighub.
	notes, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 10})
	if len(notes) == 0 || notes[0].Kind != "closed" {
		t.Fatalf("avisos de ana = %+v", notes)
	}
	lands, lerr := e.svc.Lands(ctx, e.cp, 2)
	if lerr != nil {
		t.Fatal(lerr)
	}
	if len(lands) != 2 || lands[0].Tx != 3 || lands[0].Rel != "refs" || lands[1].Tx != 2 || lands[1].Rel != "fixes" || lands[1].State != "closed" {
		t.Fatalf("lands del #2 = %+v", lands)
	}
	// El servidor revierte @2 con el @4: los dos issues se reabren con un evento.
	of := int64(2)
	e.land(t, 4, "revert", "revierte @2", "", &of)
	sync(&two, 4)
	for _, n := range []int{1, 2} {
		i, _ := e.svc.Get(ctx, e.cp, n)
		if !i.Open() {
			t.Fatalf("#%d sigue cerrado tras la reversión", n)
		}
	}
	cv, _ := e.conv.Load(ctx, issues.Subject(e.cp, 1), conv.Viewer{})
	last := cv.Entries[len(cv.Entries)-1]
	// la línea de tiempo cierra con "reopened" por land (puede haber una referencia entrante después)
	var reopened *conv.Event
	for _, en := range cv.Entries {
		if en.Event != nil && en.Event.Kind == "reopened" {
			reopened = en.Event
		}
	}
	_ = last
	if reopened == nil || reopened.Actor.Kind != "system" || reopened.Data["revert"] == nil {
		t.Fatalf("falta el evento de reapertura: %+v", reopened)
	}
	// jig reapply @2 → otro land con el mismo motivo; vuelve a cerrar cuando esté en verde
	e.land(t, 5, "land", "arregla el login, fixes #1", "", nil)
	five := uint64(5)
	sync(&five, 5)
	if i, _ := e.svc.Get(ctx, e.cp, 1); i.Open() || i.ClosedByTx != 5 {
		t.Fatalf("#1 tras reapply = %+v", i)
	}
	// Idempotente: otra pasada no cambia nada.
	sync(&five, 5)
}

func TestNoVerifierClosesOnLanding(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	_, _ = e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Uno"})
	e.land(t, 1, "land", "Closes #1", "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, e.cp, 1); i.Open() {
		t.Fatal("sin quien pruebe, el issue se cierra al entrar el cambio")
	}
}

// fixesEnv es un proyecto con el issue #1 y la forma de pasar el vigilante y mirar cómo quedó.
func fixesEnv(t *testing.T) (env, func(quien jigd.Pruebas, green, tip uint64) issues.Issue) {
	t.Helper()
	e := setup(t)
	ctx := context.Background()
	if _, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno"}); err != nil {
		t.Fatal(err)
	}
	return e, func(quien jigd.Pruebas, green, tip uint64) issues.Issue {
		t.Helper()
		v := issues.Verde{Pruebas: quien, Tip: tip}
		if green > 0 {
			v.Green = &green
		}
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, v); err != nil {
			t.Fatal(err)
		}
		i, err := e.svc.Get(ctx, e.cp, 1)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
}

// Lo que entró esperando el verde no se cierra sin probar, aunque después desaparezca la máquina o se apague la verificación.
func TestFixesDecidedOnEntryKeepWaiting(t *testing.T) {
	e, sync := fixesEnv(t)
	e.land(t, 1, "land", "fixes #1", "", nil)
	for _, quien := range []jigd.Pruebas{jigd.PruebasSolas, jigd.PruebasAlConectar, jigd.PruebasNadie, jigd.PruebasAMano, jigd.PruebasNoSeSabe} {
		if i := sync(quien, 0, 1); !i.Open() {
			t.Fatalf("quién %d: se cerró sin @verde", quien)
		}
	}
	if i := sync(jigd.PruebasNadie, 1, 1); i.Open() || i.ClosedByTx != 1 {
		t.Fatalf("con @verde se cierra: %+v", i)
	}
}

// Encender la verificación después de entrar no reabre lo cerrado al entrar, y una reversión sí.
func TestFixesDecidedOnEntryStayClosed(t *testing.T) {
	e, sync := fixesEnv(t)
	e.land(t, 1, "land", "fixes #1", "", nil)
	if i := sync(jigd.PruebasNadie, 0, 1); i.Open() {
		t.Fatal("sin quien pruebe se cierra al entrar")
	}
	if i := sync(jigd.PruebasSolas, 0, 1); i.Open() {
		t.Fatal("encender la verificación no reabre lo cerrado")
	}
	of := int64(1)
	e.land(t, 2, "revert", "revierte @1", "", &of)
	if i := sync(jigd.PruebasSolas, 0, 2); !i.Open() {
		t.Fatal("la reversión reabre lo que se cerró al entrar")
	}
}

// Con jighub parado no se decide nada: al arrancar se decide con quién prueba en ese momento, no con quién probaba al entrar.
func TestFixesDecidedAtStartup(t *testing.T) {
	for name, c := range map[string]struct {
		alArrancar jigd.Pruebas
		cerrado    bool
	}{
		"entró con pruebas y arranca sin quien pruebe": {jigd.PruebasNadie, true},
		"entró sin quien pruebe y arranca con pruebas": {jigd.PruebasSolas, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, sync := fixesEnv(t)
			e.land(t, 1, "land", "fixes #1", "", nil) // entró sin que nadie mirara
			if i := sync(c.alArrancar, 0, 1); i.Open() == c.cerrado {
				t.Fatalf("abierto = %t", i.Open())
			}
		})
	}
}

// Cerrar sin esperar las pruebas es por ese cambio: si se revierte, el issue se reabre y dice quién lo había cerrado.
func TestRevertReopensCloseWithoutTests(t *testing.T) {
	e, sync := fixesEnv(t)
	ctx := context.Background()
	e.land(t, 1, "land", "fixes #1", "", nil)
	sync(jigd.PruebasSolas, 0, 1)
	if err := e.svc.CloseWithoutTests(ctx, e.cp, 1, conv.User(e.ana.ID, "ana")); err != nil {
		t.Fatal(err)
	}
	of := int64(1)
	e.land(t, 2, "revert", "revierte @1", "", &of)
	if i := sync(jigd.PruebasSolas, 0, 2); !i.Open() {
		t.Fatal("la reversión no reabrió lo cerrado sin pruebas")
	}
	cv, err := e.conv.Load(ctx, issues.Subject(e.cp, 1), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	for _, en := range cv.Entries {
		if en.Event != nil && en.Event.Kind == "reopened" {
			data = en.Event.Data
		}
	}
	if data["closed_by"] != "ana" || data["revert"] == nil || data["tx"] == nil {
		t.Fatalf("el evento no dice quién lo cerró y qué se revirtió: %v", data)
	}
	notes, err := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, n := range notes {
		found = found || n.Kind == "reopened" && strings.Contains(n.Excerpt, "lo había cerrado ana; @1 se revirtió en @2")
	}
	if !found {
		t.Fatalf("aviso: %+v", notes)
	}
}

// Si después alguien lo reabrió y lo volvió a cerrar a mano, la reversión no lo toca.
func TestRevertLeavesALaterManualClose(t *testing.T) {
	e, sync := fixesEnv(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	e.land(t, 1, "land", "fixes #1", "", nil)
	sync(jigd.PruebasSolas, 0, 1)
	if err := e.svc.CloseWithoutTests(ctx, e.cp, 1, ana); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reopen(ctx, e.cp, 1, ana); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(ctx, e.cp, 1, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	of := int64(1)
	e.land(t, 2, "revert", "revierte @1", "", &of)
	if i := sync(jigd.PruebasSolas, 0, 2); i.Open() {
		t.Fatal("la reversión reabrió un cierre posterior hecho a mano")
	}
}

// Sin saber quién prueba queda sin decidir, y se decide en la pasada siguiente.
func TestFixesUndecidedAreDecidedLater(t *testing.T) {
	e, sync := fixesEnv(t)
	e.land(t, 1, "land", "fixes #1", "", nil)
	if i := sync(jigd.PruebasNoSeSabe, 1, 1); !i.Open() {
		t.Fatal("se cerró sin saber quién prueba")
	}
	if i := sync(jigd.PruebasAMano, 0, 1); i.Open() {
		t.Fatal("lo que quedó sin decidir se decide después")
	}
}

// Los vínculos anteriores a la decisión por vínculo no se barren: siguen esperando @verde.
func TestOldFixLinksAreNotSwept(t *testing.T) {
	e, sync := fixesEnv(t)
	e.land(t, 1, "land", "fixes #1", "", nil)
	if err := e.q.InsertIssueLandLink(context.Background(), store.InsertIssueLandLinkParams{
		ProjectID: e.cp.ID, IssueProjectID: e.cp.ID, IssueNumber: 1, Tx: 1, Rel: "fixes", CloseWhen: issues.CierraPrevio,
	}); err != nil {
		t.Fatal(err)
	}
	for _, quien := range []jigd.Pruebas{jigd.PruebasNadie, jigd.PruebasAMano} {
		if i := sync(quien, 0, 1); !i.Open() {
			t.Fatalf("quién %d: se barrió un vínculo antiguo", quien)
		}
	}
	if i := sync(jigd.PruebasNadie, 1, 1); i.Open() {
		t.Fatal("un vínculo antiguo se cierra con @verde")
	}
}

func TestMentions(t *testing.T) {
	got := issues.Mentions("Fixes #12, #13 y jighub#14; relates to #15 y otro#16. Corrige: #17, equipo/otro#18 y ajena/otro#19", "jighub", "equipo")
	want := []issues.Mention{
		{Number: 12, Fixes: true}, {Number: 13, Fixes: true}, {Number: 14, Fixes: true}, {Number: 15}, {Number: 16, Project: "otro"},
		{Number: 17, Fixes: true}, {Number: 18, Fixes: true, Project: "otro"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if m := issues.Mentions("la ref a otra/otro#1 no cuenta, ni equipo/#2", "jighub", "equipo"); len(m) != 0 {
		t.Fatalf("de otra organización: %+v", m)
	}
}

func TestParseQueryRoundTrip(t *testing.T) {
	q := issues.ParseQuery(`is:open label:"buen primer cambio" asignado:@ana hito:v1 agent:robot autor:beto no:hito orden:comentados el login`)
	if q.State != "open" || len(q.Labels) != 1 || q.Labels[0] != "buen primer cambio" || q.AssigneeKind != "agent" || q.Assignee != "robot" || q.Author != "beto" || q.Milestone != "ninguno" || q.Sort != "comentados" || q.Text != "el login" {
		t.Fatalf("q = %+v", q)
	}
	again := issues.ParseQuery(q.String())
	if !reflect.DeepEqual(q, again) {
		t.Fatalf("no es estable:\n%+v\n%+v\n%s", q, again, q.String())
	}
}

func TestListFiltersAndMilestones(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	bug, err := e.svc.Labels().Create(ctx, e.cp, false, labels.Input{Name: "bug", Color: "dc2626"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := e.svc.CreateMilestone(ctx, e.cp, ana, issues.MilestoneInput{Title: "v1", Due: "2027-01-31"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateMilestone(ctx, e.cp, ana, issues.MilestoneInput{Title: "V1"}); err != issues.ErrMilestoneDup {
		t.Fatalf("hito duplicado: %v", err)
	}
	a, _ := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Login roto", LabelIDs: []uuid.UUID{bug.ID}, MilestoneID: &m.ID, Assignees: []string{"robot"}})
	b, _ := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Idea de tema oscuro", Kind: "idea", Body: "usa el login actual"})
	_, _ = e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Otro", Assignees: []string{"ana"}})
	_ = e.svc.Close(ctx, e.cp, 3, ana, issues.NotPlanned, 0)

	list := func(q string) []int {
		t.Helper()
		r, err := e.svc.List(ctx, e.cp, issues.ParseQuery(q))
		if err != nil {
			t.Fatal(err)
		}
		var ns []int
		for _, i := range r.Items {
			ns = append(ns, i.Number)
		}
		return ns
	}
	cases := map[string][]int{
		"is:open":                {2, 1},
		"is:closed":              {3},
		"label:bug":              {1},
		"label:nope":             nil,
		"agent:robot":            {1},
		"agent:*":                {1},
		"asignado:ana is:closed": {3},
		"no:asignado is:open":    {2},
		"hito:v1":                {1},
		"hito:v1 is:closed":      nil,
		"tipo:idea":              {2},
		"autor:ana":              {3, 2, 1},
		"login":                  {2, 1}, // el título de #1 y la descripción de #2
		"#2":                     {2},
		"is:open orden:antiguos": {1, 2},
	}
	for q, want := range cases {
		if got := list(q); !reflect.DeepEqual(got, want) {
			t.Errorf("%q = %v, quiero %v", q, got, want)
		}
	}
	r, _ := e.svc.List(ctx, e.cp, issues.ParseQuery("is:open"))
	if r.Open != 2 || r.Closed != 1 || r.Total != 2 {
		t.Fatalf("totales = %+v", r)
	}
	// progreso del hito: se cierra el #1 y queda al 100 %
	_ = e.svc.Close(ctx, e.cp, a.Number, ana, issues.Resolved, 0)
	ms, _ := e.svc.Milestones(ctx, e.cp)
	if len(ms) != 1 || ms[0].Closed != 1 || ms[0].Open != 0 || ms[0].Percent() != 100 {
		t.Fatalf("hitos = %+v", ms)
	}
	_ = b
}

func TestTemplatesParse(t *testing.T) {
	tpl := issues.ParseTemplate("fallo", "---\nname: Algo falla\nabout: \"Cuenta qué pasó\"\ntitle: \"[fallo] \"\nkind: idea\nlabels: bug, \"apto para agentes\"\n---\n## Qué pasó\n")
	if tpl.Name != "Algo falla" || tpl.Title != "[fallo] " || tpl.Kind != "idea" || !reflect.DeepEqual(tpl.Labels, []string{"bug", "apto para agentes"}) || tpl.Body != "## Qué pasó\n" {
		t.Fatalf("tpl = %+v", tpl)
	}
	if tpl := issues.ParseTemplate("x", "solo cuerpo"); tpl.Name != "x" || tpl.Body != "solo cuerpo" {
		t.Fatalf("sin encabezado: %+v", tpl)
	}
}

func TestBulk(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for _, ti := range []string{"a", "b", "c"} {
		_, _ = e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: ti})
	}
	_ = e.svc.Close(ctx, e.cp, 3, ana, issues.Resolved, 0)
	res := e.svc.Bulk(ctx, e.cp, []int{1, 2, 3, 9}, ana, issues.BulkAction{Do: "close", Value: issues.NotPlanned})
	if !reflect.DeepEqual(res.Done, []int{1, 2}) || !reflect.DeepEqual(res.Skipped, []int{3}) || len(res.Failed) != 1 {
		t.Fatalf("bulk = %+v", res)
	}
	if got := issues.ParseNumbers([]string{"#1, 2", "2 7"}); !reflect.DeepEqual(got, []int{1, 2, 7}) {
		t.Fatalf("números = %v", got)
	}
}

func TestWorkingOn(t *testing.T) {
	str := func(s string) *string { return &s }
	f := jigd.Folders{Folders: []jigd.Folder{
		{Folder: "jighub-02", Agent: str("robot"), State: "busy", Task: str("arreglar el login #12"), BusySinceMs: 1000},
		{Folder: "jighub-03", Agent: str("beta"), State: "busy", Task: str("otra cosa")},
		{Folder: "jighub-04", Agent: str("gamma"), State: "busy", Task: str("limpieza")},
		{Folder: "jighub-05", Agent: str("gamma"), State: "free"},
		{Folder: "jighub-06", Agent: str("otro"), State: "busy", Task: str("ver #120 y otro#12")},
	}}
	got := issues.WorkingOn(f, "jighub", 12, []issues.Assignee{{Name: "gamma", Kind: "agent"}, {Name: "ana", Kind: "person"}})
	if len(got) != 2 || got[0].Folder != "jighub-02" || !got[0].Certain || got[1].Folder != "jighub-04" || got[1].Certain {
		t.Fatalf("working = %+v", got)
	}
}

// Search recorre varios proyectos con la misma consulta de un proyecto: etiquetas por nombre, menciones, alcance y cuentas.
func TestSearchAcrossProjects(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p2, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "acuario", Name: "acuario", JigdProject: "acuario", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	cp2 := conv.Project{ID: p2.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "acuario"}
	ana := conv.User(e.ana.ID, "ana")
	robot := conv.Actor{Kind: "agent", UserID: &e.bot.ID, Name: "robot"}
	a, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Falla el login", Assignees: []string{"robot"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, cp2, robot, issues.CreateInput{Title: "Subasta lenta", Body: "ping @ana", Assignees: []string{"ana"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, cp2, ana, issues.CreateInput{Title: "Otro del acuario"}); err != nil {
		t.Fatal(err)
	}
	all := []conv.Project{e.cp, cp2}

	res, err := e.svc.Search(ctx, all, issues.ParseQuery("is:open"))
	if err != nil || res.Total != 3 || res.Open != 3 || res.Closed != 0 {
		t.Fatalf("todos: %+v %v", res, err)
	}
	for _, i := range res.Items {
		if i.ProjectID != e.cp.ID && i.ProjectID != cp2.ID {
			t.Fatalf("cada issue trae su proyecto: %+v", i)
		}
	}
	// solo ve los proyectos que se le pasan: sin el segundo, no sale nada suyo
	if res, _ = e.svc.Search(ctx, []conv.Project{e.cp}, issues.ParseQuery("is:open")); res.Total != 1 || res.Items[0].Number != a.Number {
		t.Fatalf("un solo proyecto: %+v", res)
	}
	if res, _ = e.svc.Search(ctx, nil, issues.ParseQuery("is:open")); res.Total != 0 || len(res.Items) != 0 {
		t.Fatalf("sin proyectos: %+v", res)
	}
	// alcance: proyecto:, org: y su canonización
	q := issues.ParseQuery("is:open proyecto:acuario")
	if res, _ = e.svc.Search(ctx, all, q); res.Total != 2 || q.String() != "is:open proyecto:acuario" {
		t.Fatalf("proyecto:acuario: %+v %q", res, q.String())
	}
	if res, _ = e.svc.Search(ctx, all, issues.ParseQuery("org:otra")); res.Total != 0 {
		t.Fatalf("org:otra: %+v", res)
	}
	if res, _ = e.svc.Search(ctx, all, issues.ParseQuery("org:equipo proyecto:equipo/jighub")); res.Total != 1 {
		t.Fatalf("org/proyecto: %+v", res)
	}
	// yo: asignados a ana, abiertos por ana, mencionados
	me := func(s string) issues.Query { return issues.ParseQuery(s).Resolve("ana") }
	if res, _ = e.svc.Search(ctx, all, me("asignado:yo")); res.Total != 1 || res.Items[0].Title != "Subasta lenta" {
		t.Fatalf("asignados a ana: %+v", res)
	}
	if res, _ = e.svc.Search(ctx, all, me("autor:yo")); res.Total != 2 {
		t.Fatalf("abiertos por ana: %+v", res)
	}
	if !issues.ParseQuery("menciona:yo").UsesMe() || issues.ParseQuery("is:open").UsesMe() {
		t.Fatal("UsesMe")
	}
	// La mención de @ana en el cuerpo del issue de acuario deja un aviso para ana; es lo que busca «Mencionados».
	if res, err = e.svc.Search(ctx, all, me("menciona:yo")); err != nil || res.Total != 1 || res.Items[0].Title != "Subasta lenta" {
		t.Fatalf("mencionados: %+v %v", res, err)
	}
	if res, _ = e.svc.Search(ctx, all, issues.ParseQuery("menciona:nadie")); res.Total != 0 {
		t.Fatalf("persona inexistente: %+v", res)
	}
	// etiquetas: por nombre, en los dos proyectos a la vez
	for _, p := range all {
		if _, err := e.q.CreateLabel(ctx, store.CreateLabelParams{OrgID: p.OrgID, ProjectID: &p.ID, Name: "urgente", Color: "ff0000"}); err != nil {
			t.Fatal(err)
		}
	}
	lbls := labels.New(e.q, e.conv)
	for _, x := range []struct {
		p conv.Project
		n int
	}{{e.cp, 1}, {cp2, 2}} {
		eff, _ := lbls.Effective(ctx, x.p)
		for _, l := range eff {
			if l.Name == "urgente" {
				if _, err := lbls.Apply(ctx, conv.Subject{Project: x.p, Kind: "issue", Key: itoa(x.n)}, l.ID, ana); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	res, err = e.svc.Search(ctx, all, issues.ParseQuery("etiqueta:urgente"))
	if err != nil || res.Total != 2 {
		t.Fatalf("etiqueta en dos proyectos: %+v %v", res, err)
	}
	for _, i := range res.Items {
		if len(i.Labels) != 1 || i.Labels[0].Name != "urgente" {
			t.Fatalf("las etiquetas vienen de cada proyecto: %+v", i)
		}
	}
	if res, _ = e.svc.Search(ctx, all, issues.ParseQuery("etiqueta:no-existe")); res.Total != 0 {
		t.Fatalf("etiqueta inexistente: %+v", res)
	}
	// cuentas por pestaña
	if o, c, err := e.svc.Counts(ctx, all, me("asignado:yo")); err != nil || o != 1 || c != 0 {
		t.Fatalf("Counts = %d %d %v", o, c, err)
	}
	// paginación: más de una página
	for i := 0; i < issues.PerPage; i++ {
		_, _ = e.svc.Create(ctx, cp2, ana, issues.CreateInput{Title: "relleno"})
	}
	q = issues.ParseQuery("is:open")
	q.Page = 2
	if res, _ = e.svc.Search(ctx, all, q); res.Pages != 2 || len(res.Items) != 3 || res.Total != 3+issues.PerPage {
		t.Fatalf("página 2: %+v", res)
	}
	// El total sale igual con la página llena, a medias o más allá del final.
	for _, skip := range []int{0, issues.PerPage, 10 * issues.PerPage} {
		if _, n, err := e.svc.SearchPage(ctx, all, issues.ParseQuery("is:open"), skip, issues.PerPage); err != nil || n != 3+issues.PerPage {
			t.Errorf("total desde %d: %d %v", skip, n, err)
		}
	}
	// Con un solo proyecto y varios, los mismos issues en el mismo orden.
	one, n, err := e.svc.Column(ctx, cp2, issues.ParseQuery("is:open orden:antiguos"), 2)
	if err != nil || len(one) != 2 || n < 2 || one[0].Number > one[1].Number {
		t.Errorf("columna: %+v de %d %v", one, n, err)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestLiveOf(t *testing.T) {
	str := func(s string) *string { return &s }
	f := jigd.Folders{Folders: []jigd.Folder{
		{Folder: "jighub-02", Agent: str("robot"), State: "busy", Task: str("login #12"), BusySinceMs: 1000},
	}}
	open := issues.Issue{Number: 12, State: "open", Assignees: []issues.Assignee{{Name: "robot", Kind: "agent"}, {Name: "ana", Kind: "person"}}}
	lands := []issues.LandLink{
		{Tx: 90, Rel: "fixes", State: "pending", Agent: "robot", Motive: "arregla"},
		{Tx: 80, Rel: "refs", State: "pending", Agent: "robot", Motive: "prepara"},
		{Tx: 70, Rel: "fixes", State: "reverted", RevertedBy: 71, Agent: "robot", Motive: "primer intento"},
		{Tx: 60, Rel: "refs", State: "pending", Agent: "otra", Motive: "ajeno"},
		{Tx: 50, Rel: "refs", State: "pending", Agent: "robot", Motive: "antiguo"},
	}
	concerns := []jigd.Concern{{ID: "c1", By: "ana", Text: "falta una prueba", Tx: 90}, {ID: "c2", By: "ana", Text: "otro cambio", Tx: 5}}
	l := issues.LiveOf(f, concerns, 75, true, "jighub", open, lands)
	if !l.Delivered || l.AwaitingGreen() {
		t.Fatalf("el vínculo sin decidir está entregado y no promete el verde: %+v", l)
	}
	lands[0].CloseWhen = issues.CierraConVerde
	if m := issues.LiveOf(f, nil, 75, true, "jighub", open, lands); !m.AwaitingGreen() || m.Idle() {
		t.Fatalf("esperando @verde: %+v", m)
	}
	if !l.Visible() || !l.Busy() || len(l.Agents) != 1 || l.Agents[0] != "robot" {
		t.Fatalf("live = %+v", l)
	}
	// 3 lands del agente (no el ajeno); sin verde: 90 y 80 (70 se revirtió, 50 y 60 ya están cubiertos o son de otro... 60 sí es de otro pero cuenta como sin verde si > green)
	if len(l.Recent) != 3 || l.Recent[0].Tx != 90 || l.Recent[2].Tx != 70 {
		t.Fatalf("recientes = %+v", l.Recent)
	}
	var un []uint64
	for _, k := range l.Unverified {
		un = append(un, k.Tx)
	}
	if !reflect.DeepEqual(un, []uint64{90, 80}) {
		t.Fatalf("sin verde = %v", un)
	}
	if len(l.Concerns) != 1 || l.Concerns[0].ID != "c1" {
		t.Fatalf("reparos = %+v", l.Concerns)
	}
	// sin verificador, un land cuenta como verde al entrar
	if l = issues.LiveOf(f, nil, 0, false, "jighub", open, lands); len(l.Unverified) != 0 {
		t.Fatalf("sin verificador no hay pendientes: %+v", l.Unverified)
	}
	// un agente asignado sin carpeta ocupada: se ve el panel, sin «trabajando»
	if l = issues.LiveOf(jigd.Folders{}, nil, 0, true, "jighub", open, nil); !l.Visible() || l.Busy() {
		t.Fatalf("asignado sin carpeta: %+v", l)
	}
	// solo personas y nadie trabajando: nada que enseñar; cerrado: tampoco
	if l = issues.LiveOf(jigd.Folders{}, nil, 0, true, "jighub", issues.Issue{Number: 3, State: "open", Assignees: []issues.Assignee{{Name: "ana", Kind: "person"}}}, nil); l.Visible() {
		t.Fatalf("solo personas: %+v", l)
	}
	if l = issues.LiveOf(f, nil, 0, true, "jighub", issues.Issue{Number: 12, State: "closed"}, lands); l.Visible() || len(l.Recent) != 0 {
		t.Fatalf("cerrado: %+v", l)
	}
	// una tarea que nombra el issue lo marca trabajando aunque nadie lo tenga asignado
	if l = issues.LiveOf(f, nil, 0, true, "jighub", issues.Issue{Number: 12, State: "open"}, nil); !l.Busy() || !l.Working[0].Certain {
		t.Fatalf("la tarea lo nombra: %+v", l)
	}
	// WorkingSet marca por proyecto y número
	i1 := issues.Issue{ProjectID: uuid.New(), Number: 12, State: "open"}
	i2 := issues.Issue{ProjectID: uuid.New(), Number: 12, State: "open"}
	set := issues.WorkingSet(func(id uuid.UUID) (jigd.Folders, string, bool) {
		if id == i1.ProjectID {
			return f, "jighub", true
		}
		return jigd.Folders{}, "otro", true
	}, []issues.Issue{i1, i2})
	if !set[issues.WorkingKey(i1)] || set[issues.WorkingKey(i2)] {
		t.Fatalf("working set = %v", set)
	}
}
