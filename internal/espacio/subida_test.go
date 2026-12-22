package espacio_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/espacio"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// subir aparta lo de un `land` en p, deja que otra pantalla reparta entremedias y lo mete en jig. ok false: jig lo rechazó.
func (e *env) subir(o store.Organization, p store.Project, owner espacio.Owner, size int64) (ok bool, err error) {
	done, err := e.svc.HoldLand(context.Background(), o.ID, p.ID, size)
	if err != nil {
		return false, err
	}
	defer func() { done(ok) }()
	if _, err := e.svc.Balance(context.Background(), owner, 0, nil); err != nil {
		return false, err
	}
	return e.jig.land(p.JigdProject, size), nil
}

func sinSitio(err error) bool {
	var full *quota.Exceeded
	return errors.As(err, &full)
}

// Cabe el 90 % del hueco libre (antes solo la mitad, repartido además entre proyectos) y no el 101 %.
func TestSubidaDeCasiTodoElHuecoLibre(t *testing.T) {
	e := newEnv(t, 10)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	p, other := e.project(o, "web"), e.project(o, "api")
	e.jig.bytes[p.JigdProject], e.jig.bytes[other.JigdProject] = mb, mb
	owner := espacio.Person(ana.ID)
	free := int64(8 * mb) // 10 de tope menos 1 de cada proyecto
	if _, err := e.subir(o, p, owner, free*101/100); !sinSitio(err) {
		t.Fatalf("el 101 %% no cabe: %v", err)
	}
	if ok, err := e.subir(o, p, owner, free*90/100); err != nil || !ok {
		t.Fatalf("el 90 %% cabe: %v %v", ok, err)
	}
	st := e.balance(owner)
	if _, quotas := e.jig.total(p.JigdProject, other.JigdProject); quotas > 10*mb || st.Held != 0 {
		t.Fatalf("topes %d, apartado %d", quotas, st.Held)
	}
}

// Dos subidas a la vez que juntas no caben: entra una sola, sea en el mismo proyecto o en dos.
func TestDosSubidasQueJuntasNoCaben(t *testing.T) {
	for _, mismo := range []bool{true, false} {
		e := newEnv(t, 10)
		ana := e.person("ana")
		o := e.org("ana", "gratis", ana)
		ps := []store.Project{e.project(o, "web"), e.project(o, "api")}
		if mismo {
			ps[1] = ps[0]
		}
		var in, out atomic.Int64
		parallel(2, func(i int) {
			ok, err := e.subir(o, ps[i], espacio.Person(ana.ID), 6*mb)
			switch {
			case ok:
				in.Add(1)
			case err == nil || sinSitio(err):
				out.Add(1)
			default:
				t.Error(err)
			}
		}).Wait()
		if in.Load() != 1 || out.Load() != 1 {
			t.Errorf("mismo proyecto %v: entraron %d y se quedaron fuera %d", mismo, in.Load(), out.Load())
		}
	}
}

// Dos que juntas caben entran las dos, aunque la segunda reparta con la primera aún sin entrar.
func TestDosSubidasQueJuntasCaben(t *testing.T) {
	e := newEnv(t, 10)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	a, b := e.project(o, "web"), e.project(o, "api")
	ctx := context.Background()
	ra, err := e.svc.HoldLand(ctx, o.ID, a.ID, 6*mb)
	if err != nil {
		t.Fatal(err)
	}
	defer ra(true)
	rb, err := e.svc.HoldLand(ctx, o.ID, b.ID, 3*mb)
	if err != nil {
		t.Fatal(err)
	}
	defer rb(true)
	if !e.jig.land(a.JigdProject, 6*mb) || !e.jig.land(b.JigdProject, 3*mb) {
		t.Fatalf("topes %v", e.jig.quota)
	}
	if bytes, quotas := e.jig.total(a.JigdProject, b.JigdProject); bytes != 9*mb || quotas > 10*mb {
		t.Fatalf("ocupado %d, topes %d", bytes, quotas)
	}
}

// trasLeer corre then una vez, justo después de la primera consulta que lea lo apartado.
type trasLeer struct {
	then atomic.Pointer[func()]
}

type leyoApartados struct{}

func (t *trasLeer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, leyoApartados{}, strings.Contains(d.SQL, "FROM storage_holds"))
}

func (t *trasLeer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if ctx.Value(leyoApartados{}) == true {
		if f := t.then.Swap(nil); f != nil {
			(*f)()
		}
	}
}

// Una subida que suelta mientras se reparte no deja topes que sumen más que el del dueño.
func TestSoltarAMitadDeUnReparto(t *testing.T) {
	e := newEnv(t, 10)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	p, other := e.project(o, "web"), e.project(o, "api")
	e.jig.bytes[p.JigdProject], e.jig.bytes[other.JigdProject] = mb, mb

	hook := &trasLeer{}
	cfg := dbtest.CloudPool(t, e.pool).Config()
	cfg.ConnConfig.Tracer = hook
	traced, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	e.svc = espacio.New(traced, e.jig, e.qs)
	e.svc.Mail, e.svc.BaseURL = e.mail, "https://jighub.test"

	release, err := e.svc.HoldLand(context.Background(), o.ID, p.ID, 6*mb)
	if err != nil {
		t.Fatal(err)
	}
	soltar := func() { release(true) }
	hook.then.Store(&soltar)
	e.balance(espacio.Person(ana.ID))
	if hook.then.Load() != nil {
		t.Fatal("no se llegó a soltar")
	}
	if _, quotas := e.jig.total(p.JigdProject, other.JigdProject); quotas > 10*mb {
		t.Fatalf("topes %d, el del dueño es %d", quotas, int64(10*mb))
	}
}

// Una subida que jig no dejó entrar devuelve el hueco al momento: otro proyecto puede usarlo sin esperar a la vuelta.
func TestSubidaQueNoEntraDevuelveElHueco(t *testing.T) {
	e := newEnv(t, 10)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	p, other := e.project(o, "web"), e.project(o, "api")
	e.jig.bytes[p.JigdProject], e.jig.bytes[other.JigdProject] = mb, mb
	done, err := e.svc.HoldLand(context.Background(), o.ID, p.ID, 6*mb)
	if err != nil {
		t.Fatal(err)
	}
	done(false)
	if !e.jig.land(other.JigdProject, 3*mb) {
		t.Fatalf("topes %v", e.jig.quota)
	}
}

// Un proyecto que jig ya no tiene no se lleva parte del hueco.
func TestProyectoQueJigNoTieneNoPesa(t *testing.T) {
	e := newEnv(t, 10)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	p, other := e.project(o, "web"), e.project(o, "api")
	e.jig.bytes[other.JigdProject] = mb
	e.jig.gone = map[string]bool{p.JigdProject: true}
	e.balance(espacio.Person(ana.ID))
	if got := e.jig.quota[other.JigdProject]; got != 10*mb {
		t.Fatalf("tope %d, se esperaba todo (%d)", got, int64(10*mb))
	}
}

// Un borrado cortado que nadie repite no deja al dueño sin poder hacer nada, y sus bytes siguen contando mientras dure la copia.
func TestBorradoCortadoNoBloqueaAlDueno(t *testing.T) {
	e := newEnv(t, 10)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	p, other := e.project(o, "web"), e.project(o, "api")
	e.jig.bytes[p.JigdProject] = 4 * mb
	owner := espacio.Person(ana.ID)
	e.balance(owner)
	if _, _, err := e.svc.ExpectCopy(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	e.jig.gone = map[string]bool{p.JigdProject: true}
	if st := e.balance(owner); st.Used() != 4*mb {
		t.Fatalf("cortado: ocupa %d", st.Used())
	}
	if ok, err := e.subir(o, other, owner, 5*mb); err != nil || !ok {
		t.Fatalf("lo demás sigue: %v %v", ok, err)
	}
	e.exec("UPDATE deleted_backups SET requested_at = now() - interval '8 days'")
	if st := e.balance(owner); st.Used() != 5*mb {
		t.Fatalf("caducada la copia: ocupa %d", st.Used())
	}
}
