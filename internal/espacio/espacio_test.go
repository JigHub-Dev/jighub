package espacio_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const mb = 1 << 20

// jigMemoria hace de jigd: guarda lo que ocupa cada proyecto y su tope, y como jig no deja entrar lo que lo pasaría.
type jigMemoria struct {
	mu       sync.Mutex
	bytes    map[string]int64
	quota    map[string]int64
	changes  map[string]uint64
	usageErr error
	quotaErr error
	gone     map[string]bool // proyectos que jig ya no tiene
	uploads  map[string]int64
	mirrors  map[string]int64 // la copia para `git clone`: jig la cuenta contra el tope
}

func (j *jigMemoria) Usage(_ context.Context, p string) (jigd.ProjectUsage, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.usageErr != nil {
		return jigd.ProjectUsage{}, j.usageErr
	}
	if j.gone[p] {
		return jigd.ProjectUsage{}, &jigd.Error{Op: "usage", Code: "NotFound", Message: p}
	}
	u := jigd.ProjectUsage{Project: p, Bytes: j.bytes[p], Changes: j.changes[p], UploadBytes: j.uploads[p],
		MirrorBytes: j.mirrors[p], UsedBytes: j.bytes[p] + j.uploads[p] + j.mirrors[p]}
	if q := j.quota[p]; q > 0 {
		u.QuotaBytes = &q
	}
	return u, nil
}

func (j *jigMemoria) SetProjectQuota(_ context.Context, p string, bytes int64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.quotaErr != nil {
		return j.quotaErr
	}
	if j.gone[p] {
		return &jigd.Error{Op: "project_quota", Code: "NotFound", Message: p}
	}
	j.quota[p] = bytes
	return nil
}

// land mete n bytes si el tope del proyecto lo permite (las borradas no ocupan más: n negativo siempre entra).
func (j *jigMemoria) land(p string, n int64) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if q := j.quota[p]; q > 0 && n > 0 && j.bytes[p]+j.uploads[p]+j.mirrors[p]+n > q {
		return false
	}
	j.bytes[p] += n
	j.changes[p]++
	return true
}

func (j *jigMemoria) total(projects ...string) (bytes, quotas int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, p := range projects {
		bytes += j.bytes[p]
		quotas += max(j.quota[p], j.bytes[p])
	}
	return bytes, quotas
}

type correo struct {
	mu   sync.Mutex
	sent []struct {
		class notify.Class
		to    string
	}
	err error
}

func (c *correo) Deliver(_ context.Context, class notify.Class, to, _, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	c.sent = append(c.sent, struct {
		class notify.Class
		to    string
	}{class, to})
	return nil
}

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	q    *store.Queries
	jig  *jigMemoria
	mail *correo
	qs   *quota.Service
	svc  *espacio.Service
}

// newEnv es una nube con tope de capMB por dueño. El servicio usa un pool como el del modo cloud (rol sin superusuario, con la
// seguridad por filas puesta); la siembra y las comprobaciones van con el de administración.
func newEnv(t *testing.T, capMB int64) *env {
	t.Helper()
	return newEnvWith(t, capMB, nil)
}

// newEnvWith usa ese jig en vez del de memoria.
func newEnvWith(t *testing.T, capMB int64, real espacio.Jig) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	e := &env{t: t, pool: pool, q: store.New(pool), mail: &correo{},
		jig: &jigMemoria{bytes: map[string]int64{}, quota: map[string]int64{}, changes: map[string]uint64{}}}
	app := dbtest.CloudPool(t, pool)
	e.qs = quota.New(app, true)
	e.qs.StorageBaseMB = capMB
	if real == nil {
		real = e.jig
	}
	e.svc = espacio.New(app, real, e.qs)
	e.svc.Mail, e.svc.BaseURL = e.mail, "https://jighub.test"
	return e
}

func (e *env) person(handle string) store.User {
	e.t.Helper()
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		e.t.Fatal(err)
	}
	e.exec("UPDATE users SET email = $2 WHERE id = $1", u.ID, handle+"@example.test")
	return u
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) org(slug, plan string, creator store.User) store.Organization {
	e.t.Helper()
	ctx := context.Background()
	o, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.qs.Provision(ctx, e.q, o.ID); err != nil {
		e.t.Fatal(err)
	}
	e.exec("UPDATE org_subscriptions SET plan_key = $2 WHERE org_id = $1", o.ID, plan)
	e.exec("INSERT INTO org_origins (organization_id, created_by, personal) VALUES ($1, $2, false)", o.ID, creator.ID)
	e.exec("INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'owner')", o.ID, creator.ID)
	return o
}

func (e *env) project(o store.Organization, slug string) store.Project {
	e.t.Helper()
	p, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: o.ID, Slug: slug, Name: slug, JigdProject: o.Slug + "-" + slug, Visibility: "private"})
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) release(p store.Project) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(), "INSERT INTO releases (project_id, tag, tx, title, created_by) VALUES ($1, 'v1', 1, 'v1', 'ana') RETURNING id", p.ID).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) attach(o store.Organization, rel uuid.UUID, size int64) error {
	ctx := rls.WithOrg(context.Background(), o.ID) // como la petición que sube el archivo
	return e.svc.ReserveStorage(ctx, e.q, o.ID, size, func(ctx context.Context, q store.Querier) error {
		_, err := q.InsertReleaseAttachment(ctx, store.InsertReleaseAttachmentParams{ID: uuid.New(), ReleaseID: rel, Name: uuid.NewString(),
			Mime: "application/octet-stream", Size: size, Sha256: "x", StorageKey: "x", UploadedBy: "ana", MaxTotal: 1 << 40})
		return err
	})
}

func (e *env) balance(o espacio.Owner) espacio.State {
	e.t.Helper()
	st, err := e.svc.Balance(context.Background(), o, 0, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

// assertBounded comprueba el invariante: lo que los proyectos pueden llegar a ocupar, más los adjuntos, no pasa del tope.
func (e *env) assertBounded(limit, attachments int64, projects ...string) {
	e.t.Helper()
	used, possible := e.jig.total(projects...)
	if used+attachments > limit || possible+attachments > limit {
		e.t.Fatalf("pasa del tope: ocupa %d, podría llegar a %d, adjuntos %d, tope %d", used, possible, attachments, limit)
	}
}

func wantFull(t *testing.T, err error) {
	t.Helper()
	var full *quota.Exceeded
	if !errors.As(err, &full) || full.Resource != quota.StorageMB {
		t.Fatalf("quería «no queda espacio», dio %v", err)
	}
}

// El espacio personal y las organizaciones gratis de una persona suman contra un solo tope; la de pago y la que tiene un límite a
// mano van aparte.
func TestElTopeEsDeLaPersona(t *testing.T) {
	e := newEnv(t, 10)
	ana, bea := e.person("ana"), e.person("bea")
	mine := e.org("ana", "gratis", ana)
	extra := e.org("ana-lab", "gratis", ana)
	third := e.org("ana-otro", "gratis", ana)
	paid := e.org("ana-pro", "equipo", ana)
	hand := e.org("ana-manual", "gratis", ana)
	e.exec("INSERT INTO org_quota_overrides (org_id, resource, limit_value, note) VALUES ($1, 'storage_mb', 3, 'x')", hand.ID)
	other := e.org("bea", "gratis", bea)
	for _, o := range []store.Organization{mine, extra, third} {
		e.project(o, "app")
	}
	e.project(paid, "app")
	e.project(hand, "app")
	e.project(other, "app")
	e.jig.land("ana-app", 4*mb)
	e.jig.land("ana-lab-app", 4*mb)

	for _, o := range []store.Organization{mine, extra, third} {
		owner, err := e.svc.OwnerOf(context.Background(), o.ID)
		if err != nil || owner != espacio.Person(ana.ID) {
			t.Fatalf("%s: dueño %+v %v", o.Slug, owner, err)
		}
	}
	for _, o := range []store.Organization{paid, hand} {
		owner, err := e.svc.OwnerOf(context.Background(), o.ID)
		if err != nil || owner != (espacio.Owner{ID: o.ID}) {
			t.Fatalf("%s va aparte: %+v %v", o.Slug, owner, err)
		}
	}
	st := e.balance(espacio.Person(ana.ID))
	if st.Used() != 8*mb || len(st.Projects) != 3 || st.Limit == nil || *st.Limit != 10*mb {
		t.Fatalf("estado de ana: %+v", st)
	}
	e.assertBounded(10*mb, 0, "ana-app", "ana-lab-app", "ana-otro-app")
	// Crear otra organización gratis no da sitio: la tercera solo puede llegar a lo que queda.
	if e.jig.land("ana-otro-app", 3*mb) {
		t.Fatal("la tercera organización no puede pasar el total de ana")
	}
	// Los adjuntos de cualquiera cuentan en el mismo total.
	rel := e.release(e.project(third, "web"))
	wantFull(t, e.attach(third, rel, 3*mb))
	if err := e.attach(third, rel, mb); err != nil {
		t.Fatal(err)
	}
	// bea no comparte nada con ana.
	if err := e.svc.CheckRoom(context.Background(), other.ID, 9*mb); err != nil {
		t.Fatalf("a bea le cabe: %v", err)
	}
	ov, err := e.svc.Overview(context.Background(), espacio.Person(bea.ID))
	if err != nil || ov.Used() != 0 || len(ov.Projects) != 1 || len(ov.Releases) != 0 {
		t.Fatalf("lo de bea: %+v %v", ov, err)
	}
}

// Lo subido que no entró cuenta, una sola vez con lo apartado para el `land` que lo sube, y sin el dato no se dice nada.
func TestLasSubidasSinEntrarCuentan(t *testing.T) {
	e := newEnv(t, 10)
	ctx := context.Background()
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	p := e.project(org, "app")
	e.svc.CanRead = func(context.Context, uuid.UUID, store.Project) bool { return true }
	owner := espacio.Person(ana.ID)
	e.jig.bytes["ana-app"] = 2 * mb

	if why := e.svc.Explain(ctx, org.ID, ana.ID, 0); strings.Contains(why, "subidas que todavía no entraron") {
		t.Fatalf("sin subidas no se dice cuánto: %s", why)
	}
	done, err := e.svc.HoldLand(ctx, org.ID, p.ID, 4*mb)
	if err != nil {
		t.Fatal(err)
	}
	e.jig.uploads = map[string]int64{"ana-app": 4 * mb}
	if st := e.balance(owner); st.Used() != 6*mb || st.Uploads() != 0 {
		t.Fatalf("lo apartado y lo subido son lo mismo: %d %d", st.Used(), st.Uploads())
	}
	done(false) // el cambio no entró y lo subido sigue en jig
	st := e.balance(owner)
	if st.Used() != 6*mb || st.Uploads() != 4*mb {
		t.Fatalf("lo que no entró sigue contando: %d %d", st.Used(), st.Uploads())
	}
	if q := e.jig.quota["ana-app"]; q != 10*mb {
		t.Fatalf("el tope del proyecto incluye sus subidas: %d", q)
	}
	wantFull(t, e.svc.CheckRoom(ctx, org.ID, 5*mb))
	why := e.svc.Explain(ctx, org.ID, ana.ID, 5*mb)
	for _, want := range []string{"ocupa 6 MB de 10 MB", "4 MB son subidas que todavía no entraron", espacio.UploadsRule} {
		if !strings.Contains(why, want) {
			t.Fatalf("falta %q: %s", want, why)
		}
	}
	e.svc.CanRead = func(context.Context, uuid.UUID, store.Project) bool { return false }
	if why := e.svc.Explain(ctx, org.ID, ana.ID, 5*mb); strings.Contains(why, "subidas que todavía") {
		t.Fatalf("de lo que no se puede ver no se da detalle: %s", why)
	}
	e.jig.uploads = nil // caducaron
	if st := e.balance(owner); st.Used() != 2*mb {
		t.Fatalf("al caducar dejan de contar: %d", st.Used())
	}
}

// En el tope no entra nada nuevo y borrar libera; nada se borra solo.
func TestEnElTope(t *testing.T) {
	e := newEnv(t, 5)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	p := e.project(org, "app")
	rel := e.release(p)
	if err := e.attach(org, rel, 5*mb); err != nil {
		t.Fatalf("cabe justo: %v", err)
	}
	wantFull(t, e.attach(org, rel, 1))
	wantFull(t, e.svc.CheckRoom(context.Background(), org.ID, 0))
	e.balance(espacio.Person(ana.ID))
	if e.jig.land("ana-app", 1) && e.jig.bytes["ana-app"] > 1 {
		t.Fatal("en el tope no entran cambios")
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM release_attachments").Scan(&n); err != nil || n != 1 {
		t.Fatalf("nada se borra solo: %d %v", n, err)
	}
	e.exec("DELETE FROM release_attachments")
	if err := e.attach(org, rel, mb); err != nil {
		t.Fatalf("tras borrar vuelve a caber: %v", err)
	}
}

// Varios proyectos subiendo a la vez, con adjuntos y repartos en medio: la suma nunca pasa del tope.
func TestSubidasALaVez(t *testing.T) {
	const limit = 20 * mb
	e := newEnv(t, 20)
	ana := e.person("ana")
	one, two := e.org("ana", "gratis", ana), e.org("ana-lab", "gratis", ana)
	names := []string{"ana-a", "ana-b", "ana-lab-c", "ana-lab-d"}
	e.project(one, "a")
	e.project(one, "b")
	e.project(two, "c")
	rel := e.release(e.project(two, "d"))
	owner := espacio.Person(ana.ID)
	e.balance(owner)

	var attached sync.Map
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 300 {
				e.jig.land(name, rand.Int64N(200<<10))
				used, _ := e.jig.total(names...)
				if used > limit {
					t.Errorf("la suma pasó del tope: %d", used)
					return
				}
			}
		}()
	}
	for i := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 15 {
				if _, err := e.svc.Balance(context.Background(), owner, 0, nil); err != nil {
					t.Error(err)
					return
				}
				if i == 0 {
					continue
				}
				err := e.attach(two, rel, 256<<10)
				var full *quota.Exceeded
				switch {
				case err == nil:
					attached.Store(uuid.New(), true)
				case !errors.As(err, &full):
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	var files int64
	attached.Range(func(_, _ any) bool { files += 256 << 10; return true })
	e.balance(owner)
	e.assertBounded(limit, files, names...)
}

// El hueco se reparte: el proyecto que se está moviendo recibe más, y ninguno se queda sin nada habiendo sitio.
func TestReparto(t *testing.T) {
	e := newEnv(t, 100)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	e.project(org, "a")
	e.project(org, "b")
	owner := espacio.Person(ana.ID)
	e.balance(owner)
	e.exec("UPDATE project_storage SET changed_at = now() - interval '3 days'")
	e.jig.land("ana-a", mb)
	e.balance(owner)
	a, b := e.jig.quota["ana-a"], e.jig.quota["ana-b"]
	if a <= b || b <= mb || a+b > 100*mb {
		t.Fatalf("reparto: a=%d b=%d", a, b)
	}
}

// Un aviso al 80 % y otro al 95 %, en «Avisos» y por correo; no se repiten y vuelven a armarse al bajar.
func TestAvisos(t *testing.T) {
	e := newEnv(t, 100)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	e.project(org, "app")
	sweep := func() {
		t.Helper()
		if err := e.svc.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	notices := func(state string) (n int) {
		t.Helper()
		if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM notifications WHERE kind = 'espacio' AND user_id = $1 AND ($2 = '' OR state = $2)", ana.ID, state).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	sweep()
	if notices("") != 0 || len(e.mail.sent) != 0 {
		t.Fatal("vacío no avisa")
	}
	e.jig.quota["ana-app"] = 0
	e.jig.land("ana-app", 81*mb)
	sweep()
	sweep()
	if notices("") != 1 || len(e.mail.sent) != 1 || e.mail.sent[0].class != notify.ClassActivity || e.mail.sent[0].to != "ana@example.test" {
		t.Fatalf("al 80 %%: %d %+v", notices(""), e.mail.sent)
	}
	// Sin cupo de correo el aviso queda en la web y el correo se reintenta.
	e.mail.err = notify.ErrDailyLimit
	e.jig.quota["ana-app"] = 0
	e.jig.land("ana-app", 15*mb)
	sweep()
	if notices("") != 2 || notices("nueva") != 1 || len(e.mail.sent) != 1 {
		t.Fatalf("al 95 %% sin cupo: %d %d %+v", notices(""), notices("nueva"), e.mail.sent)
	}
	e.mail.err = nil
	sweep()
	sweep()
	if len(e.mail.sent) != 2 || e.mail.sent[1].class != notify.ClassSecurity || notices("") != 2 {
		t.Fatalf("al 95 %% con cupo: %+v", e.mail.sent)
	}
	var body string
	if err := e.pool.QueryRow(context.Background(), "SELECT body FROM notifications WHERE kind = 'espacio' AND state = 'nueva'").Scan(&body); err != nil || !strings.Contains(body, "96 MB de 100 MB") {
		t.Fatalf("texto: %q %v", body, err)
	}
	e.jig.land("ana-app", -90*mb)
	sweep()
	if notices("nueva") != 0 {
		t.Fatal("al liberar se cierran los avisos")
	}
	e.jig.quota["ana-app"] = 0
	e.jig.land("ana-app", 80*mb)
	sweep()
	if notices("nueva") != 1 || len(e.mail.sent) != 3 {
		t.Fatalf("al volver a subir avisa otra vez: %d %+v", notices("nueva"), e.mail.sent)
	}
}

// Sin las operaciones en jig, o sin permiso para poner topes, lo que pasa por jighub se sigue comprobando.
func TestJigSinMedirOSinPermiso(t *testing.T) {
	e := newEnv(t, 5)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	rel := e.release(e.project(org, "app"))
	e.jig.bytes["ana-app"] = 4 * mb

	e.jig.usageErr = &jigd.Error{Op: "usage", Code: jigd.CodeOutdated}
	st := e.balance(espacio.Person(ana.ID))
	if !st.WithoutRepos || st.Used() != 0 || len(e.jig.quota) != 0 {
		t.Fatalf("jig viejo: %+v %v", st, e.jig.quota)
	}
	if err := e.attach(org, rel, mb); err != nil {
		t.Fatal(err)
	}
	wantFull(t, e.attach(org, rel, 5*mb))

	e.jig.usageErr, e.jig.quotaErr = nil, &jigd.Error{Op: "project_quota", Code: "Forbidden"}
	wantFull(t, e.attach(org, rel, mb))
	if err := e.attach(org, rel, 1); !errors.As(err, new(*quota.Exceeded)) {
		t.Fatalf("4 MB de código y 1 MB de adjuntos llenan 5 MB: %v", err)
	}

	e.jig.quotaErr, e.jig.usageErr = nil, errors.New("sin conexión")
	if err := e.attach(org, rel, 1); !errors.Is(err, espacio.ErrUnmeasured) {
		t.Fatalf("sin jig no se puede comprobar: %v", err)
	}
	ov, err := e.svc.Overview(context.Background(), espacio.Person(ana.ID))
	if err != nil || !ov.Stale || ov.Used() != 5*mb {
		t.Fatalf("enseña lo último medido: %+v %v", ov.State, err)
	}
}

// Al quitar el tope de la instalación, jighub quita los topes que puso y respeta los que puso otro.
func TestSinTope(t *testing.T) {
	e := newEnv(t, 5)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	e.project(org, "app")
	e.balance(espacio.Person(ana.ID))
	if e.jig.quota["ana-app"] == 0 {
		t.Fatal("con tope, el proyecto lo tiene")
	}
	e.qs.StorageBaseMB = 0
	e.balance(espacio.Person(ana.ID))
	if e.jig.quota["ana-app"] != 0 {
		t.Fatalf("quitar el tope: %d", e.jig.quota["ana-app"])
	}
	e.jig.quota["ana-app"] = 7
	e.balance(espacio.Person(ana.ID))
	if e.jig.quota["ana-app"] != 7 {
		t.Fatal("uno puesto a mano en jig no se toca")
	}
}

// Con un tope de nacimiento, dejar de repartir vuelve a ese: ningún proyecto se queda sin tope.
func TestSinRepartoVuelveAlTopeDeNacimiento(t *testing.T) {
	e := newEnv(t, 5)
	ana := e.person("ana")
	e.project(e.org("ana", "gratis", ana), "app")
	e.svc.ProjectQuota = 2 * mb
	e.balance(espacio.Person(ana.ID))
	e.qs.StorageBaseMB = 0
	for range 2 {
		e.balance(espacio.Person(ana.ID))
		if got := e.jig.quota["ana-app"]; got != 2*mb {
			t.Fatalf("sin reparto queda en %d", got)
		}
	}
}

// El tope que la administración pone a una persona vale en su espacio y en sus organizaciones gratis, y en ninguna otra.
func TestTopeSubidoPorLaAdministracion(t *testing.T) {
	e := newEnv(t, 8)
	ana, beto := e.person("ana"), e.person("beto")
	org, ajena := e.org("ana", "gratis", ana), e.org("beto", "gratis", beto)
	e.exec("INSERT INTO storage_grants (user_id, limit_mb) VALUES ($1, 64)", ana.ID)
	for _, c := range []struct {
		owner espacio.Owner
		org   store.Organization
		want  int64
	}{{espacio.Person(ana.ID), org, 64 * mb}, {espacio.Person(beto.ID), ajena, 8 * mb}} {
		if st := e.balance(c.owner); st.Limit == nil || *st.Limit != c.want {
			t.Errorf("tope de %s: %v, quería %d", c.org.Slug, st.Limit, c.want)
		}
		l, err := e.qs.Limits(context.Background(), e.q, c.org.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := l.Limit[quota.StorageMB]; got == nil || int64(*got) != c.want/mb {
			t.Errorf("límite que enseña %s: %v", c.org.Slug, got)
		}
	}
}

// Reserve aparta contra el tope del dueño: lo apartado cuenta mientras dura, dos no se quedan con el mismo hueco y soltar lo devuelve.
func TestReservarSitio(t *testing.T) {
	e := newEnv(t, 8)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	ctx := context.Background()
	release, err := e.svc.Reserve(ctx, org.ID, 6*mb)
	if err != nil {
		t.Fatal(err)
	}
	if st := e.balance(espacio.Person(ana.ID)); st.Used() != 6*mb {
		t.Errorf("apartado: %d", st.Used())
	}
	_, err = e.svc.Reserve(ctx, org.ID, 3*mb)
	wantFull(t, err)
	release()
	again, err := e.svc.Reserve(ctx, org.ID, 8*mb)
	if err != nil {
		t.Fatalf("soltado, cabe: %v", err)
	}
	again()
}

// Ataque: publicar versión tras versión sobre el mismo @N. Cada una guarda su tar.gz y su zip, que cuentan contra el tope; lleno,
// no entra nada más.
func TestLosDescargablesDeVersionesCuentan(t *testing.T) {
	e := newEnv(t, 8)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	owner := espacio.Person(ana.ID)
	rel := e.release(e.project(org, "a"))
	for _, f := range []string{"tar.gz", "zip"} {
		e.exec("INSERT INTO release_assets (release_id, format, name, state, size) VALUES ($1, $2, 'a-v1.' || $2, 'ready', $3)", rel, f, int64(4*mb))
	}
	st := e.balance(owner)
	if st.Used() != 8*mb {
		t.Fatalf("los descargables no cuentan: %d", st.Used())
	}
	wantFull(t, e.attach(org, rel, 1))
	_, err := e.svc.Reserve(context.Background(), org.ID, 1)
	wantFull(t, err)
	ov, err := e.svc.Overview(context.Background(), owner)
	if err != nil || len(ov.Releases) != 1 || ov.Releases[0].Bytes != 8*mb {
		t.Errorf("Ajustes → Espacio: %+v %v", ov.Releases, err)
	}
}

// Derivar aparta el sitio de la copia: la segunda no puede quedarse con el hueco que ya tomó la primera.
func TestHoldCopyKeepsTheRoom(t *testing.T) {
	e := newEnv(t, 10)
	ana := e.person("ana")
	org := e.org("acme", "gratis", ana)
	e.jig.bytes["origen"] = 8 << 20
	ctx := rls.WithOrg(context.Background(), org.ID)
	first := uuid.New()
	if err := e.svc.HoldCopy(ctx, org.ID, first, "origen"); err != nil {
		t.Fatal(err)
	}
	wantFull(t, e.svc.HoldCopy(ctx, org.ID, uuid.New(), "origen"))
	if err := e.svc.Unhold(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.HoldCopy(ctx, org.ID, uuid.New(), "origen"); err != nil {
		t.Fatal(err)
	}
}

// run siembra una ejecución terminada con un archivo y un trozo de registro.
func (e *env) run(p store.Project, file, log int) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO task_runs (project_id, task, tx, trigger_kind, state, finished_at)
		VALUES ($1, 'revisar', 1, 'manual', 'ok', now()) RETURNING id`, p.ID).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	e.exec("INSERT INTO task_run_files (run_id, path, size, sha256) VALUES ($1, 'informe', $2, 'x')", id, file)
	e.exec("INSERT INTO task_run_log (run_id, pos, data) VALUES ($1, 0, convert_to(repeat('x', $2), 'UTF8'))", id, log)
	return id
}

// Las ejecuciones cuentan en el espacio de su proyecto, una vez, y en el rechazo de un traspaso.
func TestEjecucionesPorProyecto(t *testing.T) {
	e := newEnv(t, 5)
	ana, bea := e.person("ana"), e.person("bea")
	org, other := e.org("ana", "gratis", ana), e.org("bea", "gratis", bea)
	app := e.project(org, "app")
	e.run(app, 2*mb, mb)
	e.run(app, mb, 0)
	ov, err := e.svc.Overview(context.Background(), espacio.Person(ana.ID))
	if err != nil {
		t.Fatal(err)
	}
	if ov.Used() != 4*mb || ov.Other.TaskFiles != 4*mb || len(ov.Runs) != 1 || ov.Runs[0].Bytes != 4*mb || ov.Runs[0].Runs != 2 {
		t.Fatalf("ejecuciones: %d %+v", ov.Used(), ov.Runs)
	}
	e.jig.bytes["bea-lib"] = 2 * mb
	e.project(other, "lib")
	e.balance(espacio.Person(bea.ID))
	wantFull(t, e.svc.TransferFits(context.Background(), app, other.ID))
}
