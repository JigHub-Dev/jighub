package espacio_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// jigCopias es un jig que además lista copias de proyectos borrados (`usage` sin `project`).
type jigCopias struct {
	*jigMemoria
	copias    []jigd.DeleteBackup
	sinCampo  bool // un jigd que no las informa
	preguntas int
}

func (j *jigCopias) DeleteBackups(context.Context) ([]jigd.DeleteBackup, bool, error) {
	j.preguntas++
	if j.sinCampo {
		return nil, false, nil
	}
	return slices.Clone(j.copias), true, nil
}

type copiasEnv struct {
	*env
	jc *jigCopias
}

func newCopias(t *testing.T) copiasEnv {
	t.Helper()
	j := &jigCopias{jigMemoria: &jigMemoria{bytes: map[string]int64{}, quota: map[string]int64{}, changes: map[string]uint64{}}}
	return copiasEnv{newEnvWith(t, 8, j), j}
}

// alta registra en o el proyecto de jig «x», el mismo nombre para quien sea.
func (e copiasEnv) alta(o store.Organization) store.Project {
	e.t.Helper()
	p, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: o.ID, Slug: "x", Name: "x", JigdProject: "x", Visibility: "private"})
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

// borrar hace lo que onboarding.Delete: anota, jig guarda una copia de size bytes, y se confirma.
func (e copiasEnv) borrar(p store.Project, size int64) jigd.DeleteBackup {
	e.t.Helper()
	ctx := context.Background()
	note, fresh, err := e.svc.ExpectCopy(ctx, p)
	if err != nil || !fresh {
		e.t.Fatal(fresh, err)
	}
	c := e.copia(size, len(e.jc.copias))
	if err := e.svc.ConfirmCopy(ctx, note, c.Bytes, *c.ExpiresMs); err != nil {
		e.t.Fatal(err)
	}
	e.exec("DELETE FROM projects WHERE id = $1", p.ID)
	return c
}

// copia deja en jig una copia de «x»; n separa las caducidades.
func (e copiasEnv) copia(size int64, n int) jigd.DeleteBackup {
	until := time.Now().Add(7*24*time.Hour).UnixMilli() + int64(n)
	c := jigd.DeleteBackup{Project: "x", Bytes: size, CreatedMs: until - (7 * 24 * time.Hour).Milliseconds(), ExpiresMs: &until}
	e.jc.copias = append(e.jc.copias, c)
	return c
}

func (e copiasEnv) paga(u store.User) int64 {
	e.t.Helper()
	st := e.balance(espacio.Person(u.ID))
	if st.Used() != st.Backups {
		e.t.Fatalf("@%s usa %d y solo debía tener copias (%d)", u.Handle, st.Used(), st.Backups)
	}
	return st.Backups
}

func (e copiasEnv) sinDueno() []jigd.DeleteBackup {
	e.t.Helper()
	c, _, err := e.svc.UnclaimedCopies(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e copiasEnv) vuelta() {
	e.t.Helper()
	if err := e.svc.Sweep(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// A borra «x», B la crea con el mismo nombre: B no ve ni paga nada de A, ni al crearla ni al borrar la suya.
func TestLaCopiaDeLoBorradoLaPagaSuDueno(t *testing.T) {
	e := newCopias(t)
	ana, beto := e.person("ana"), e.person("beto")
	deAna, deBeto := e.org("ana", "gratis", ana), e.org("beto", "gratis", beto)
	e.borrar(e.alta(deAna), 3*mb)
	nueva := e.alta(deBeto)
	e.vuelta()
	if a, b := e.balance(espacio.Person(ana.ID)).Backups, e.balance(espacio.Person(beto.ID)).Backups; a != 3*mb || b != 0 {
		t.Fatalf("ana %d, beto %d", a, b)
	}
	// Beto la borra, y ana vuelve a crear y borrar otra antes de una hora: cada copia la paga quien la dejó.
	e.borrar(nueva, mb)
	e.borrar(e.alta(deAna), mb/2)
	e.vuelta()
	if a, b := e.paga(ana), e.paga(beto); a != 3*mb+mb/2 || b != mb {
		t.Fatalf("ana %d, beto %d", a, b)
	}
	if got := e.sinDueno(); len(got) != 0 {
		t.Fatalf("sin dueño: %+v", got)
	}
}

// Borrar la organización no perdona la copia: la sigue pagando la persona.
func TestLaCopiaSobreviveASuOrganizacion(t *testing.T) {
	e := newCopias(t)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	e.borrar(e.alta(o), mb)
	e.exec("DELETE FROM organizations WHERE id = $1", o.ID)
	e.vuelta()
	if got := e.paga(ana); got != mb {
		t.Fatalf("ana %d", got)
	}
}

// Lo que no se puede atribuir con seguridad no lo paga nadie y lo ve la administración: una anotación que jig nunca confirmó
// (aunque haya una copia suya) y una copia cuya caducidad ya no es la confirmada (cambió la retención).
func TestCopiaDudosaNoLaPagaNadie(t *testing.T) {
	e := newCopias(t)
	ctx := context.Background()
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	p := e.alta(o)
	id, fresh, err := e.svc.ExpectCopy(ctx, p)
	if err != nil || !fresh {
		t.Fatal(fresh, err)
	}
	if again, fresh, err := e.svc.ExpectCopy(ctx, p); err != nil || fresh || again.ID != id.ID {
		t.Fatalf("repetir usa la misma anotación: %v %v %v", again, fresh, err)
	}
	e.copia(mb, 0)
	e.exec("DELETE FROM projects WHERE id = $1", p.ID)
	e.vuelta()
	if got := e.paga(ana); got != 0 || len(e.sinDueno()) != 1 {
		t.Fatalf("sin confirmar: ana %d, sin dueño %+v", got, e.sinDueno())
	}

	e.jc.copias = nil
	e.borrar(e.alta(o), mb)
	other := *e.jc.copias[0].ExpiresMs + 1000
	e.jc.copias[0].ExpiresMs = &other
	e.vuelta()
	if got := e.paga(ana); got != 0 || len(e.sinDueno()) != 1 {
		t.Fatalf("otra caducidad: ana %d, sin dueño %+v", got, e.sinDueno())
	}
}

// Lo que jig quitó antes de tiempo o ya caducó deja de contar; un jigd que no las informa no borra lo confirmado. Y la vuelta
// pregunta una sola vez, haya las copias que haya.
func TestCopiaQueYaNoEstaDejaDeContar(t *testing.T) {
	e := newCopias(t)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	e.borrar(e.alta(o), 2*mb)
	e.borrar(e.alta(o), mb)
	e.jc.preguntas = 0
	e.vuelta()
	if e.jc.preguntas != 1 {
		t.Fatalf("preguntas a jig: %d", e.jc.preguntas)
	}
	e.jc.sinCampo = true
	e.vuelta()
	if got := e.paga(ana); got != 3*mb {
		t.Fatalf("sin el campo: %d", got)
	}
	e.jc.sinCampo = false
	e.jc.copias = e.jc.copias[1:] // jig quitó la más antigua por sitio
	e.vuelta()
	if got := e.paga(ana); got != mb {
		t.Fatalf("podada: %d", got)
	}
	e.svc.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if got := e.paga(ana); got != 0 {
		t.Fatalf("caducada: %d", got)
	}
}

// DropCopy es para lo que jig se negó a borrar: no queda nada anotado.
func TestCopiaQueJigNoHizo(t *testing.T) {
	e := newCopias(t)
	ctx := context.Background()
	p := e.alta(e.org("ana", "gratis", e.person("ana")))
	id, _, err := e.svc.ExpectCopy(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DropCopy(ctx, id.ID); err != nil {
		t.Fatal(err)
	}
	if again, fresh, err := e.svc.ExpectCopy(ctx, p); err != nil || !fresh || again.ID == id.ID || again.ID == uuid.Nil {
		t.Fatalf("la anotación seguía: %v %v %v", again, fresh, err)
	}
}

// Dos peticiones del mismo borrado: la que falla no quita lo que la otra confirmó, ni lo pierde si lo quitó antes.
func TestCopiaConfirmadaNoSeQuita(t *testing.T) {
	e := newCopias(t)
	ctx := context.Background()
	ana := e.person("ana")
	p := e.alta(e.org("ana", "gratis", ana))
	note, _, err := e.svc.ExpectCopy(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	c := e.copia(mb, 0)
	for _, step := range []func() error{
		func() error { return e.svc.DropCopy(ctx, note.ID) },
		func() error { return e.svc.ConfirmCopy(ctx, note, c.Bytes, *c.ExpiresMs) },
		func() error { return e.svc.DropCopy(ctx, note.ID) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	e.exec("DELETE FROM projects WHERE id = $1", p.ID)
	if got := e.paga(ana); got != mb {
		t.Fatalf("ana %d", got)
	}
}

// Al repetir un borrado sin confirmar paga quien es dueño ahora si jig aún tiene el proyecto; si ya no, quien lo pidió primero.
func TestElPagadorCambiaMientrasJigTengaElProyecto(t *testing.T) {
	e := newCopias(t)
	ctx := context.Background()
	ana, beto := e.person("ana"), e.person("beto")
	o := e.org("ana", "gratis", ana)
	p := e.alta(o)
	if _, _, err := e.svc.ExpectCopy(ctx, p); err != nil {
		t.Fatal(err)
	}
	e.exec("UPDATE org_origins SET created_by = $1 WHERE organization_id = $2", beto.ID, o.ID)
	e.jc.gone = map[string]bool{"x": true}
	payer := func() uuid.UUID {
		t.Helper()
		note, fresh, err := e.svc.ExpectCopy(ctx, p)
		if err != nil || fresh {
			t.Fatal(fresh, err)
		}
		return note.OwnerID
	}
	if got := payer(); got != ana.ID {
		t.Fatalf("jig ya no lo tiene: sigue pagando quien pidió, no %v", got)
	}
	e.jc.gone = nil
	if got := payer(); got != beto.ID {
		t.Fatalf("jig aún lo tiene: paga la dueña de ahora, no %v", got)
	}
}

// La copia de una cuenta cerrada no la paga nadie: la ve la administración.
func TestCopiaDeCuentaCerradaSaleSinDueno(t *testing.T) {
	e := newCopias(t)
	ana := e.person("ana")
	e.borrar(e.alta(e.org("ana", "gratis", ana)), mb)
	if got := e.sinDueno(); len(got) != 0 {
		t.Fatalf("con la cuenta abierta: %+v", got)
	}
	e.exec("UPDATE users SET deleted_at = now() WHERE id = $1", ana.ID)
	if got := e.sinDueno(); len(got) != 1 {
		t.Fatalf("cuenta cerrada: %+v", got)
	}
}

// Lo que pagó una organización con plan propio lo sigue pagando su cuenta cuando vuelve a un plan base.
func TestCopiaDeOrganizacionQueVuelveAPlanBase(t *testing.T) {
	e := newCopias(t)
	ana := e.person("ana")
	o := e.org("ana", "equipo", ana)
	e.borrar(e.alta(o), mb)
	if got := e.paga(ana); got != 0 {
		t.Fatalf("la paga la organización, no ana: %d", got)
	}
	e.exec("UPDATE org_subscriptions SET plan_key = 'gratis' WHERE org_id = $1", o.ID)
	if got := e.paga(ana); got != mb {
		t.Fatalf("de vuelta en gratis: ana %d", got)
	}
}
