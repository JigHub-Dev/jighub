package espacio_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Cada dueño cabe en su tope y la suma no cabe en el disco: lo que los proyectos de todos pueden llegar a ocupar, más los
// adjuntos, no pasa del tope de la instalación, y ninguno se queda sin poder guardar.
func TestElTopeDeLaInstalacion(t *testing.T) {
	const total = 20 * mb
	e := newEnv(t, 100)
	e.svc.Total = total
	var owners []espacio.Owner
	var orgs []store.Organization
	var projects []store.Project
	var names []string
	for _, h := range []string{"ana", "bea", "carla"} {
		u := e.person(h)
		o := e.org(h, "gratis", u)
		owners, orgs = append(owners, espacio.Person(u.ID)), append(orgs, o)
		projects, names = append(projects, e.project(o, "app")), append(names, h+"-app")
	}
	bounded := func(attachments int64) {
		t.Helper()
		_, possible := e.jig.total(names...)
		// Un tope de 1 byte es «nada más», lo menos que admite jig (0 lo quitaría): en un proyecto vacío no cuenta como hueco.
		for _, n := range names {
			if e.jig.quota[n] == 1 && e.jig.bytes[n] == 0 {
				possible--
			}
		}
		if possible+attachments > total {
			t.Fatalf("la suma de topes (%d) y adjuntos (%d) pasa de la instalación (%d)", possible, attachments, total)
		}
	}
	for range 2 {
		for _, o := range owners {
			e.balance(o)
			bounded(0)
		}
	}
	for _, n := range names {
		if e.jig.land(n, total) {
			t.Fatalf("%s pudo llenar la instalación él solo", n)
		}
		if !e.jig.land(n, 2*mb) {
			t.Fatalf("%s se quedó sin sitio habiendo de sobra", n)
		}
		bounded(0)
	}
	// A ana le cabe en su tope de 100 MB, pero no en la instalación: el rechazo lo dice y no le culpa.
	rel := e.release(projects[0])
	err := e.attach(orgs[0], rel, 15*mb)
	var full *quota.Exceeded
	if !errors.As(err, &full) || !full.Installation {
		t.Fatalf("quería el rechazo de la instalación, dio %v", err)
	}
	if why := e.svc.Explain(context.Background(), orgs[0].ID, owners[0].ID, 15*mb); !strings.Contains(why, "No es por tu cuenta") {
		t.Fatalf("no es culpa de su cuenta: %q", why)
	}
	if err := e.attach(orgs[0], rel, mb); err != nil {
		t.Fatal(err)
	}
	for _, o := range owners {
		e.balance(o)
		bounded(mb)
	}
}

// Sin tope por dueño (instalación propia) el de la instalación manda igual: los proyectos llevan tope en jig.
func TestElTopeDeLaInstalacionSinTopePorDueno(t *testing.T) {
	e := newEnv(t, 0)
	e.svc.Total = 10 * mb
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	e.project(org, "app")
	if err := e.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, possible := e.jig.total("ana-app"); possible == 0 || possible > 10*mb {
		t.Fatalf("el proyecto quedó con tope %d", possible)
	}
}

// La administración se entera antes de llegar: al 80 % y otra vez al 95 %, una sola vez cada escalón, y se rearma al bajar.
func TestAvisoAntesDeLlenarLaInstalacion(t *testing.T) {
	e := newEnv(t, 100)
	e.svc.Total = 10 * mb
	admin := e.person("raiz")
	e.exec("UPDATE users SET is_instance_admin = true WHERE id = $1", admin.ID)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	rel := e.release(e.project(org, "app"))
	sweep := func() {
		t.Helper()
		if err := e.svc.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if len(e.mail.sent) != 0 {
		t.Fatalf("sin nada guardado no se avisa: %+v", e.mail.sent)
	}
	if err := e.attach(org, rel, 8*mb); err != nil {
		t.Fatal(err)
	}
	sweep()
	sweep()
	if len(e.mail.sent) != 1 || e.mail.sent[0].to != "raiz@example.test" || e.mail.sent[0].class != notify.ClassActivity {
		t.Fatalf("un aviso a la administración: %+v", e.mail.sent)
	}
	if err := e.attach(org, rel, 3*mb/2); err != nil {
		t.Fatal(err)
	}
	sweep()
	sweep()
	if len(e.mail.sent) != 2 || e.mail.sent[1].class != notify.ClassSecurity {
		t.Fatalf("el urgente, una vez: %+v", e.mail.sent)
	}
	e.exec("DELETE FROM release_attachments")
	sweep()
	if err := e.attach(org, rel, 8*mb); err != nil {
		t.Fatal(err)
	}
	sweep()
	if len(e.mail.sent) != 3 {
		t.Fatalf("tras bajar y volver a subir, otro aviso: %+v", e.mail.sent)
	}
}

// En el tope de la instalación no entra contenido, pero se lee y se borra (también un `land` que solo quita), y al borrar vuelve
// a caber. El aviso no culpa a la persona.
func TestEnElTopeDeLaInstalacionSeLeeYSeBorra(t *testing.T) {
	e := newEnv(t, 100)
	e.svc.Total = 5 * mb
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	rel := e.release(e.project(org, "app"))
	e.jig.land("ana-app", mb)
	if err := e.attach(org, rel, 4*mb); err != nil {
		t.Fatalf("cabe justo: %v", err)
	}
	var full *quota.Exceeded
	if err := e.attach(org, rel, 1); !errors.As(err, &full) || !full.Installation {
		t.Fatalf("quería el rechazo de la instalación, dio %v", err)
	}
	e.balance(espacio.Person(ana.ID))
	if e.jig.land("ana-app", mb) {
		t.Fatal("en el tope no entra contenido")
	}
	if !e.jig.land("ana-app", 0) {
		t.Fatal("un `land` que solo borra tiene que entrar")
	}
	if why := e.svc.Explain(context.Background(), org.ID, ana.ID, 0); !strings.Contains(why, "No es por tu cuenta") {
		t.Fatalf("aviso: %q", why)
	}
	ov, err := e.svc.Overview(context.Background(), espacio.Person(ana.ID))
	if err != nil || ov.Used() != 5*mb {
		t.Fatalf("leer lo que ocupa: %+v %v", ov, err)
	}
	e.exec("DELETE FROM release_attachments")
	if err := e.attach(org, rel, mb); err != nil {
		t.Fatalf("tras borrar vuelve a caber: %v", err)
	}
}

// Recién arrancado, los topes puestos antes del de la instalación no hacen rechazar lo que cabe; si no se pueden bajar, sí.
func TestRecienArrancadoNoRechazaLoQueCabe(t *testing.T) {
	const total = 20 * mb
	e := newEnv(t, 100)
	var owners []espacio.Owner
	var orgs []store.Organization
	var projects []store.Project
	var names []string
	for _, h := range []string{"ana", "bea", "carla"} {
		u := e.person(h)
		o := e.org(h, "gratis", u)
		owners, orgs = append(owners, espacio.Person(u.ID)), append(orgs, o)
		projects, names = append(projects, e.project(o, "app")), append(names, h+"-app")
	}
	for _, o := range owners {
		e.balance(o)
	}
	e.svc.Total = total
	rel := e.release(projects[0])
	e.jig.quotaErr = errors.New("jig no contesta")
	var full *quota.Exceeded
	if err := e.attach(orgs[0], rel, mb); !errors.As(err, &full) || !full.Installation {
		t.Fatalf("sin poder bajar topes se sigue negando, dio %v", err)
	}
	e.jig.quotaErr = nil
	if err := e.attach(orgs[0], rel, mb); err != nil {
		t.Fatalf("cabe sin esperar a Sweep: %v", err)
	}
	if _, possible := e.jig.total(names...); possible+mb > total {
		t.Fatalf("la suma de topes (%d) y el adjunto pasa de la instalación", possible)
	}
}

// Un tope que jig contesta que no puso no se anota; sin respuesta se anota lo pedido.
func TestTopeQueJigRechazaNoQuedaInflado(t *testing.T) {
	e := newEnv(t, 100)
	e.svc.Total = 10 * mb
	ana := e.person("ana")
	e.project(e.org("ana", "gratis", ana), "app")
	noted := func(quotaErr error) (n int64) {
		t.Helper()
		e.jig.quotaErr = quotaErr
		if _, err := e.svc.Balance(context.Background(), espacio.Person(ana.ID), 0, nil); !errors.Is(err, espacio.ErrUnmeasured) {
			t.Fatalf("quería ErrUnmeasured, dio %v", err)
		}
		if err := e.pool.QueryRow(context.Background(), "SELECT COALESCE(sum(quota_bytes), 0)::bigint FROM project_storage").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := noted(&jigd.Error{Op: "project_quota", Code: "Busy"}); n != 0 {
		t.Fatalf("quedó anotado %d", n)
	}
	if n := noted(errors.New("sin respuesta")); n == 0 {
		t.Fatal("sin respuesta hay que anotarlo")
	}
}

// antesDeSumar corre then una vez, justo antes de la primera suma de la instalación que se pida desde que se arma.
type antesDeSumar struct {
	then atomic.Pointer[func()]
}

func (a *antesDeSumar) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.Contains(d.SQL, "AS other_headroom") {
		if f := a.then.Swap(nil); f != nil {
			(*f)()
		}
	}
	return ctx
}

func (a *antesDeSumar) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Un alta lenta no frena a los demás dueños; mientras corre, lo suyo cuenta en la instalación, y al guardarse no cuenta doble.
func TestUnAltaLentaNoFrenaALosDemas(t *testing.T) {
	const total = 20 * mb
	e := newEnv(t, 100)
	hook := &antesDeSumar{}
	cfg := dbtest.CloudPool(t, e.pool).Config()
	cfg.ConnConfig.Tracer = hook
	traced, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	e.svc = espacio.New(traced, e.jig, e.qs)
	e.svc.Total = total

	ana, bea := e.person("ana"), e.person("bea")
	a, b := e.org("ana", "gratis", ana), e.org("bea", "gratis", bea)
	ra, rb := e.release(e.project(a, "app")), e.release(e.project(b, "app"))
	if err := e.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}

	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once atomic.Bool
	soltar := func() {
		if once.CompareAndSwap(false, true) {
			close(release)
		}
	}
	defer soltar()
	go func() {
		done <- e.svc.ReserveStorage(rls.WithOrg(context.Background(), a.ID), e.q, a.ID, 12*mb, func(ctx context.Context, q store.Querier) error {
			close(entered)
			<-release
			_, err := q.InsertReleaseAttachment(ctx, store.InsertReleaseAttachmentParams{ID: uuid.New(), ReleaseID: ra, Name: "grande",
				Mime: "application/octet-stream", Size: 12 * mb, Sha256: "x", StorageKey: "x", UploadedBy: "ana", MaxTotal: 1 << 40})
			return err
		})
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("no llegó al alta: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("no llegó al alta")
	}

	other := make(chan error, 1)
	go func() { other <- e.attach(b, rb, mb) }()
	select {
	case err := <-other:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("bea esperó al alta de ana")
	}
	var full *quota.Exceeded
	if err := e.attach(b, rb, 10*mb); !errors.As(err, &full) || !full.Installation {
		t.Fatalf("lo de ana aún sin guardar tiene que contar: %v", err)
	}

	// ana guarda justo entre que bea mira lo prometido y suma la base.
	var saved error
	guardar := func() { soltar(); saved = <-done }
	hook.then.Store(&guardar)
	if err := e.svc.FitsPerson(context.Background(), bea.ID, 3*mb); err != nil {
		t.Fatalf("lo de ana contó dos veces: %v", err)
	}
	if hook.then.Load() != nil || saved != nil {
		t.Fatalf("no se guardó a mitad de la suma: %v", saved)
	}
}

// «Plan y facturación» cuenta las subidas que todavía no entraron; si jig no contesta, enseña lo anotado.
func TestElPlanCuentaLasSubidasSinEntrar(t *testing.T) {
	e := newEnv(t, 10)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	e.project(org, "app")
	e.jig.bytes["ana-app"] = 2 * mb
	e.balance(espacio.Person(ana.ID))
	e.jig.uploads = map[string]int64{"ana-app": 4 * mb}
	used := func() int {
		t.Helper()
		sum, err := e.qs.SummarizeOrg(context.Background(), org.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, ln := range sum.Lines {
			if ln.Resource == quota.StorageMB {
				return ln.Used
			}
		}
		t.Fatal("sin línea de espacio")
		return 0
	}
	if got := used(); got != 6 {
		t.Fatalf("con las subidas son 6 MB, dio %d", got)
	}
	e.jig.usageErr = errors.New("jig no contesta")
	if got := used(); got != 2 {
		t.Fatalf("sin jig queda lo anotado, dio %d", got)
	}
}

// Los fragmentos de una persona ocupan sitio de la instalación: a los demás les queda lo que quede.
func TestLosFragmentosCuentanEnLaInstalacion(t *testing.T) {
	e := newEnv(t, 100)
	e.svc.Total = 10 * mb
	ana, bea := e.person("ana"), e.person("bea")
	org := e.org("bea", "gratis", bea)
	rel := e.release(e.project(org, "app"))
	var snippet uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO snippets (key, owner_id, created_by_name, visibility)
		VALUES (repeat('a', 22), $1, 'ana', 'privado') RETURNING id`, ana.ID).Scan(&snippet); err != nil {
		t.Fatal(err)
	}
	e.exec("INSERT INTO snippet_versions (snippet_id, rev, files, bytes, by_name) VALUES ($1, 1, '[]', $2::int, 'ana')", snippet, 9*mb)
	err := e.attach(org, rel, 5*mb)
	var full *quota.Exceeded
	if !errors.As(err, &full) || !full.Installation {
		t.Fatalf("quería el rechazo de la instalación, dio %v", err)
	}
}
