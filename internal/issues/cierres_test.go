package issues_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Sin separador no hay cierre: «close#3» no lo escribió nadie para cerrar el #3.
func TestFixesNeedsSeparator(t *testing.T) {
	for in, want := range map[string]bool{
		"close#3": false, "fixes#3": false, "cierra#3": false, // «fixes close#3» sí cierra: es el #3 del proyecto close
		"close #3": true, "fixes:#3": true, "fixes : #3": true, "Cierra:\t#3": true,
	} {
		ms := issues.Mentions(in, "jighub", "equipo")
		if len(ms) != 1 || ms[0].Fixes != want {
			t.Errorf("%q = %+v, quería fixes=%v", in, ms, want)
		}
	}
}

// Lo que escribe jighub no se analiza: cierra solo lo confirmado, la marca vale para un @N y una inventada no engaña a nadie.
func TestChangeWrittenByJighub(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for _, title := range []string{"Uno", "Dos", "Tres"} {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	sync := func(tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	open := func(n int) bool {
		t.Helper()
		i, err := e.svc.Get(ctx, e.cp, n)
		if err != nil {
			t.Fatal(err)
		}
		return i.Open()
	}
	sync(0)
	e.svc.Jig = &motorFijo{shows: map[uint64]jigd.Show{1: {Record: jigd.Record{Agent: "ana"}}}}
	mark, err := issues.Marcar(ctx, e.q, e.proj.ID, e.ana.ID, 9, []issues.Confirmado{{Project: e.proj.ID, Number: 2}}, issues.Entra{Agent: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	// No consta autoría del cambio (se retuvo en una zona y entra después): basta la marca.
	land := func(tx int64, motive string) {
		t.Helper()
		if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: e.proj.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "fixes #3",
			Motive: motive, Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Second), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	land(1, "fixes #1 "+mark+" (propuesta #9 de @x)")
	sync(1)
	if !open(1) || open(2) || !open(3) {
		t.Fatalf("solo lo confirmado: %v %v %v", open(1), open(2), open(3))
	}
	// Copiar la marca ya usada no cierra nada, ni por lo confirmado ni por el texto.
	if err := e.svc.Reopen(ctx, e.cp, 2, ana); err != nil {
		t.Fatal(err)
	}
	e.land(t, 2, "land", "fixes #1 "+mark, "", nil)
	sync(2)
	if !open(1) || !open(2) {
		t.Fatal("la marca vale para un solo cambio")
	}
	// Una marca que jighub no apuntó es texto: el cambio es directo y vale el permiso de quien lo entró.
	e.land(t, 3, "land", "fixes #3 [jh-0123456789ab]", "", nil)
	sync(3)
	if open(3) {
		t.Fatal("un cambio directo sigue cerrando lo que dice")
	}
}

// motorFijo es lo que jig sabe de cada @N y de cada aprobación.
type motorFijo struct {
	shows     map[uint64]jigd.Show
	approvals map[string]jigd.Approval
	diffs     map[uint64]jigd.Diff // la lista entera, cuando `show` la recorta
	diffErr   error
	showErr   map[uint64]error
}

func (m *motorFijo) Show(_ context.Context, _ string, tx uint64) (jigd.Show, error) {
	return m.shows[tx], m.showErr[tx]
}

func (m *motorFijo) DiffStat(_ context.Context, _ string, tx uint64) (jigd.Diff, error) {
	return m.diffs[tx], m.diffErr
}

func (m *motorFijo) Approval(_ context.Context, _, id string) (jigd.Approval, error) {
	a, ok := m.approvals[id]
	if !ok {
		return a, &jigd.Error{Op: "approval", Code: "NotFound"}
	}
	return a, nil
}

// La marca se lee antes de que el cambio entre: un @N que no es el de la unión no la gasta, queda auditado y la unión sigue
// cerrando lo confirmado cuando entra.
func TestMarkOnlyForItsOwnChange(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	m := &motorFijo{shows: map[uint64]jigd.Show{}, approvals: map[string]jigd.Approval{}}
	e.svc.Jig = m
	sync := func(tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	issue := func() int {
		t.Helper()
		i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "x"})
		if err != nil {
			t.Fatal(err)
		}
		return i.Number
	}
	open := func(n int) bool {
		t.Helper()
		i, err := e.svc.Get(ctx, e.cp, n)
		if err != nil {
			t.Fatal(err)
		}
		return i.Open()
	}
	mark := func(n int, entra issues.Entra, approval string) string {
		t.Helper()
		mk, err := issues.Marcar(ctx, e.q, e.proj.ID, e.ana.ID, 9, []issues.Confirmado{{Project: e.proj.ID, Number: n}}, entra)
		if err != nil {
			t.Fatal(err)
		}
		if err := issues.Retenida(ctx, e.q, e.proj.ID, mk, approval); err != nil {
			t.Fatal(err)
		}
		return mk
	}
	tx := int64(0)
	land := func(motive string, show jigd.Show) uint64 {
		t.Helper()
		tx++
		m.shows[uint64(tx)] = show
		e.land(t, tx, "land", motive, "", nil)
		sync(uint64(tx))
		return uint64(tx)
	}
	by := func(agent string) jigd.Show { return jigd.Show{Record: jigd.Record{Agent: agent}} }
	graft := func(agent, trunk string, to uint64) jigd.Show {
		s := by(agent)
		s.ServerSaw.GraftedFrom = &jigd.GraftFrom{Trunk: trunk, To: to}
		return s
	}
	changes := func(agent string, paths ...string) jigd.Show {
		s := by(agent)
		for _, p := range paths {
			s.Changes = append(s.Changes, jigd.Change{Path: p})
		}
		return s
	}
	sync(0)

	n := issue()
	mk := mark(n, issues.Entra{Agent: "ana", Responsible: "user:ana", Trunk: "propuesta/9", To: 3}, "")
	sha := "abc"
	fromGit := graft("ana", "propuesta/9", 3)
	fromGit.OriginCommit = &sha
	other := graft("ana", "propuesta/9", 3)
	other.Responsible = &jigd.Responsibility{ID: "user:eva", Verified: true}
	for what, s := range map[string]jigd.Show{"otra cuenta": graft("eva", "propuesta/9", 3), "land suelto": by("ana"),
		"otro tronco": graft("ana", "propuesta/8", 3), "otra punta": graft("ana", "propuesta/9", 4), "de git": fromGit, "otro responsable": other} {
		if land(mk, s); !open(n) {
			t.Fatalf("%s: gastó la marca", what)
		}
	}
	var audited int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'change.mark.refused'").Scan(&audited); err != nil || audited != 6 {
		t.Fatalf("auditados = %d %v", audited, err)
	}
	mirrored := graft("ana", "propuesta/9", 3)
	mirrored.GitCommit = &sha // el espejo lo exportó antes de que pasara el vigilante: sigue siendo la unión
	if land(mk, mirrored); open(n) {
		t.Fatal("el injerto de la unión cierra lo confirmado, también ya exportado al espejo")
	}

	n = issue()
	mk = mark(n, issues.Entra{Agent: "ana", Paths: []string{"a", "b"}}, "")
	land(mk, changes("ana", "a", "z"))
	if !open(n) {
		t.Fatal("un land con otras rutas gastó la marca")
	}
	if land(mk, changes("ana", "a")); open(n) {
		t.Fatal("la unión por land cierra lo confirmado")
	}

	// Retenida: ni la misma cuenta con las mismas rutas la gasta si no entra por su aprobación.
	n = issue()
	mk = mark(n, issues.Entra{Agent: "ana", Paths: []string{"a"}}, "A1")
	m.approvals["A1"] = jigd.Approval{ID: "A1", State: "pending"}
	land(mk, changes("ana", "a"))
	if !open(n) {
		t.Fatal("entró por fuera de la aprobación y gastó la marca")
	}
	// jig ya escribió el @N y todavía no lo anota en la aprobación: se espera, y los de detrás también.
	m.approvals["A1"] = jigd.Approval{ID: "A1", State: "approved"}
	at := land(mk, changes("ana", "a"))
	if !open(n) {
		t.Fatal("decidió antes de saber")
	}
	m.approvals["A1"] = jigd.Approval{ID: "A1", State: "landed", Tx: &at}
	if sync(at); open(n) {
		t.Fatal("la unión aprobada cierra lo confirmado")
	}
}

// `show` de jig recorta la lista de rutas (a 1000; aquí a una): un archivo ajeno detrás del recorte no gasta la marca, y sin la
// lista entera tampoco se da por buena.
func TestMarkChecksEveryPath(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	m := &motorFijo{shows: map[uint64]jigd.Show{}, diffs: map[uint64]jigd.Diff{}}
	e.svc.Jig = m
	reconcile := func(tip uint64) error {
		return e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: tip})
	}
	if err := reconcile(0); err != nil {
		t.Fatal(err)
	}
	i, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno"})
	if err != nil {
		t.Fatal(err)
	}
	open := func() bool {
		t.Helper()
		got, err := e.svc.Get(ctx, e.cp, i.Number)
		if err != nil {
			t.Fatal(err)
		}
		return got.Open()
	}
	mark, err := issues.Marcar(ctx, e.q, e.proj.ID, e.ana.ID, 9, []issues.Confirmado{{Project: e.proj.ID, Number: i.Number}},
		issues.Entra{Agent: "ana", Paths: []string{"a", "old", "new"}})
	if err != nil {
		t.Fatal(err)
	}
	// Tres rutas, de las que `show` solo enseña una.
	land := func(tx int64, files ...jigd.FileDiff) {
		t.Helper()
		m.shows[uint64(tx)] = jigd.Show{Record: jigd.Record{Agent: "ana", Files: 3}, Changes: []jigd.Change{{Path: "a"}}}
		m.diffs[uint64(tx)] = jigd.Diff{Files: files}
		e.land(t, tx, "land", mark, "", nil)
	}
	a, renamed := jigd.FileDiff{Path: "a"}, jigd.FileDiff{Path: "new", OldPath: "old", Op: "rename"}
	land(1, a, jigd.FileDiff{Path: "new"}, jigd.FileDiff{Path: "ajeno"}) // el archivo de otro va detrás del recorte
	land(2, a, jigd.FileDiff{Path: "new"})                               // jig no da todas
	if err := reconcile(2); err != nil || !open() {
		t.Fatalf("gastó la marca sin ver todas las rutas: %v", err)
	}
	m.diffErr = errors.New("jig no contesta")
	land(3, a, renamed)
	// El cambio que jig no da a leer queda apartado sin decidir nada, y la pasada siguiente lo vuelve a mirar.
	if err := reconcile(3); err != nil || !open() {
		t.Fatalf("sin la lista no se decide: %v", err)
	}
	m.diffErr = nil
	if err := reconcile(3); err != nil || open() {
		t.Fatalf("con la lista entera, la unión cierra lo confirmado: %v", err)
	}
}

// Un commit de git sin quien lo una: el correo del autor lo escribe cualquiera, así que enlaza y no cierra.
func TestGitAuthorDoesNotClose(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Uno"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO identities (user_id, provider, subject, email, email_verified) VALUES ($1, 'oidc', 's', 'ana@example.com', true)", e.ana.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: 0}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: e.proj.ID, Tx: 1, Kind: "land", Agent: "git", Motive: "fixes #1",
		Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Second), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddImportedAuthors(ctx, store.AddImportedAuthorsParams{ProjectID: e.proj.ID, Txs: []int64{1}, Emails: []string{"ana@example.com"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	lands, err := e.svc.Lands(ctx, e.cp, i.Number)
	if got, _ := e.svc.Get(ctx, e.cp, i.Number); err != nil || !got.Open() || len(lands) != 1 || lands[0].NotClosed != issues.DeGit {
		t.Fatalf("enlazar, no cerrar: %+v %v", lands, err)
	}
}

// Un `fixes` en el texto es una propuesta: vale el permiso de quien entró el cambio, también en un issue bloqueado.
func TestFixesNeedPermissionOfWhoEnters(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for _, title := range []string{"Uno", "Dos"} {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.Lock(ctx, e.cp, 1, ana, "ruido"); err != nil {
		t.Fatal(err)
	}
	e.svc.MayCloseFrom = func(_ context.Context, u store.User, _ uuid.UUID) (bool, error) { return u.ID == e.ana.ID, nil }
	sync := func(tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	state := func(n int, open bool, rel string) {
		t.Helper()
		i, err := e.svc.Get(ctx, e.cp, n)
		if err != nil || i.Open() != open {
			t.Fatalf("#%d abierto = %v (%v)", n, i.Open(), err)
		}
		lands, err := e.svc.Lands(ctx, e.cp, n)
		if err != nil || len(lands) == 0 || lands[len(lands)-1].Rel != rel && lands[0].Rel != rel {
			t.Fatalf("#%d enlaces = %+v %v", n, lands, err)
		}
	}
	// «robot» tiene cuenta, pero no puede cerrar: queda la mención.
	e.land(t, 1, "land", "errata, fixes #1", "", nil)
	sync(1)
	state(1, true, "refs")

	// Sin saber de qué cuenta es el cambio se espera un momento, y después es una mención.
	if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{
		ProjectID: e.proj.ID, Tx: 2, Parent: 1, Kind: "land", Agent: "fantasma", Motive: "fixes #2", Task: "t", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	sync(2)
	state(2, true, "fixes")
	e.svc.Now = func() time.Time { return time.Now().Add(time.Hour) }
	sync(2)
	state(2, true, "refs")

	list, err := e.svc.Cierres(ctx, e.cp, e.bot, "fixes #1, #2")
	if err != nil || len(list) != 2 || list[0].May || list[1].May {
		t.Fatalf("quien no puede cerrar lo ve: %+v %v", list, err)
	}
	if list, err = e.svc.Cierres(ctx, e.cp, e.ana, "fixes #1, #9 y menciona #2"); err != nil || len(list) != 1 || !list[0].May || list[0].Ref() != "#1" {
		t.Fatalf("lista = %+v %v", list, err)
	}
}

// En lo bloqueado nadie sin triaje edita sus comentarios, ni siquiera por conv; borrarlos sí.
func TestLockedIssueComments(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	caro := conv.User(e.newUser(t, "caro").ID, "caro")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Uno"})
	if err != nil {
		t.Fatal(err)
	}
	sub := issues.Subject(e.cp, i.Number)
	c, err := e.conv.AddComment(ctx, sub, caro, conv.CommentInput{Body: "- [ ] paso"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(ctx, e.cp, i.Number, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Lock(ctx, e.cp, i.Number, ana, "ruido"); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]error{
		"comentar":    func() error { _, err := e.conv.AddComment(ctx, sub, caro, conv.CommentInput{Body: "x"}); return err }(),
		"editar":      func() error { _, err := e.conv.EditComment(ctx, c.ID, caro, "x"); return err }(),
		"casilla":     func() error { _, err := e.conv.ToggleTask(ctx, c.ID, caro, 1, int(c.Rev)); return err }(),
		"descripción": e.conv.SetDescription(ctx, sub, caro, "x"),
	} {
		if !errors.Is(got, conv.ErrLocked) {
			t.Errorf("%s en bloqueado: %v", name, got)
		}
	}
	if _, err := e.conv.EditComment(conv.WithModerator(ctx), c.ID, ana, "corregido"); err != nil {
		t.Fatal(err)
	}
	if err := e.conv.DeleteComment(ctx, c.ID, caro); err != nil {
		t.Fatal("borrar lo propio sí: ", err)
	}
	if err := e.svc.ReopenAs(ctx, e.cp, i.Number, ana, false, true); !errors.Is(err, issues.ErrAuthorLocked) {
		t.Fatalf("reabrir bloqueado: %v", err)
	}
	if err := e.svc.SetTitleAs(ctx, e.cp, i.Number, ana, false, "Otro"); !errors.Is(err, issues.ErrAuthorLocked) {
		t.Fatalf("retitular bloqueado: %v", err)
	}
	guard := conv.WithGuard(conv.WithModerator(ctx), e.svc.TextGuard(e.cp, i.Number, ana, false, false))
	if err := e.conv.SetDescription(guard, sub, ana, "x"); !errors.Is(err, issues.ErrAuthorLocked) {
		t.Fatalf("la comprobación va en la escritura: %v", err)
	}
}

// El `fixes` que no cerró dice por qué; quien puede lo cierra por ese cambio, y revertirlo reabre.
func TestCloseForChange(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for _, title := range []string{"Uno", "Dos"} {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	e.svc.MayCloseFrom = func(_ context.Context, u store.User, _ uuid.UUID) (bool, error) { return u.ID == e.ana.ID, nil }
	sync := func(tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	link := func(n int) issues.LandLink {
		t.Helper()
		lands, err := e.svc.Lands(ctx, e.cp, n)
		if err != nil || len(lands) == 0 {
			t.Fatalf("#%d enlaces = %+v %v", n, lands, err)
		}
		return lands[0]
	}
	e.land(t, 1, "land", "fixes #1", "", nil) // «robot» tiene cuenta y no puede cerrar
	if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{
		ProjectID: e.proj.ID, Tx: 2, Parent: 1, Kind: "land", Agent: "fantasma", Motive: "fixes #2", Task: "t", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Second), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	e.svc.Now = func() time.Time { return time.Now().Add(time.Hour) }
	sync(2)
	if l := link(1); l.Rel != "refs" || l.NotClosed != issues.SinPermiso {
		t.Fatalf("sin permiso: %+v", l)
	}
	if l := link(2); l.Rel != "refs" || l.NotClosed != issues.SinCuenta {
		t.Fatalf("sin cuenta: %+v", l)
	}
	if err := e.svc.CloseForChange(ctx, e.cp, 2, ana, e.proj.ID, 2); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, e.cp, 2); i.Open() {
		t.Fatal("no se cerró")
	}
	if l := link(2); l.Rel != "fixes" || l.State != "closed" || l.CloseWhen != issues.CierraAMano {
		t.Fatalf("atado al cambio: %+v", l)
	}
	of := int64(2)
	e.landIn(t, e.proj.ID, 3, "revert", "revierte @2", &of)
	sync(3)
	if i, _ := e.svc.Get(ctx, e.cp, 2); !i.Open() {
		t.Fatal("revertir @2 debía reabrirlo")
	}
	if l := link(2); l.State != "reverted" {
		t.Fatalf("enlace = %+v", l)
	}
}

// La lista de una propuesta tiene tope: cada `fixes` son consultas, y la ve también quien no tiene cuenta.
func TestCierresHasACap(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	text := ""
	for n := 1; n <= 60; n++ {
		if _, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno"}); err != nil {
			t.Fatal(err)
		}
		text += "fixes #" + strconv.Itoa(n) + "\n"
	}
	got, err := e.svc.Cierres(ctx, e.cp, e.ana, text)
	if err != nil || len(got) != 50 {
		t.Fatalf("%d %v", len(got), err)
	}
}

// Si no se puede comprobar si quien entró podía cerrar, el `fixes` no se queda en mención ni un arreglo repuesto reabre el
// issue: se vuelve a mirar.
func TestFixesRetryWhenPermissionCannotBeRead(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	down := true
	e.svc.MayCloseFrom = func(context.Context, store.User, uuid.UUID) (bool, error) {
		if down {
			return false, errors.New("base caída")
		}
		return true, nil
	}
	sync := func() error {
		return e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano})
	}
	open := func(want bool) {
		t.Helper()
		if i, err := e.svc.Get(ctx, e.cp, 1); err != nil || i.Open() != want {
			t.Fatalf("abierto = %v (%v), quería %v", i.Open(), err, want)
		}
	}
	e.land(t, 1, "land", "arreglo, fixes #1", "", nil)
	later := time.Now().Add(time.Hour) // pasada la espera de la autoría
	e.svc.Now = func() time.Time { return later }
	if err := sync(); err == nil {
		t.Fatal("el fallo tiene que salir")
	}
	open(true)
	down = false
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	open(false)

	// El arreglo vuelve a entrar antes de mirar la reversión, y no se puede comprobar quién lo entró.
	e.revertedOf(t, 2, 1)
	e.land(t, 3, "land", "arreglo, fixes #1", "", nil)
	down = true
	if err := sync(); err == nil {
		t.Fatal("el fallo tiene que salir")
	}
	open(false)
	down = false
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	e.assertClosedOutOfQueue(t, 1)
}
