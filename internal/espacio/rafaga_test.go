package espacio_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/quota"
)

// jigLento es un jig cuyo `usage` espera a que la prueba lo suelte.
type jigLento struct {
	*jigMemoria
	calls   atomic.Int64
	entered chan struct{}
	hold    atomic.Pointer[chan struct{}]
}

func (j *jigLento) Usage(ctx context.Context, p string) (jigd.ProjectUsage, error) {
	j.calls.Add(1)
	if h := j.hold.Load(); h != nil {
		select {
		case j.entered <- struct{}{}:
		default:
		}
		<-*h
	}
	return j.jigMemoria.Usage(ctx, p)
}

// stop hace que jig no conteste hasta llamar a lo que devuelve.
func (j *jigLento) stop() (release func()) {
	h := make(chan struct{})
	j.hold.Store(&h)
	return func() { j.hold.Store(nil); close(h) }
}

func (j *jigLento) wait(t *testing.T) {
	t.Helper()
	select {
	case <-j.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("jig no llegó a recibir la pregunta")
	}
}

// newRafaga es newEnv con un servicio sobre un pool de conns conexiones.
func newRafaga(t *testing.T, capMB int64, conns int32) (*env, *jigLento, *pgxpool.Pool) {
	t.Helper()
	j := &jigLento{jigMemoria: &jigMemoria{bytes: map[string]int64{}, quota: map[string]int64{}, changes: map[string]uint64{}}, entered: make(chan struct{}, 1)}
	e := newEnvWith(t, capMB, j)
	cfg := dbtest.CloudPool(t, e.pool).Config()
	cfg.MaxConns, cfg.MinConns = conns, 0
	small, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(small.Close)
	e.qs = quota.New(small, true)
	e.qs.StorageBaseMB = capMB
	e.svc = espacio.New(small, j, e.qs)
	return e, j, small
}

func parallel(n int, f func(i int)) *sync.WaitGroup {
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f(i)
		}()
	}
	return &wg
}

// Con jig sin contestar, cuarenta visitas a Ajustes → Espacio no toman ninguna conexión, y todas salen de dos cálculos como mucho.
func TestRafagaDeEspacioNoAgotaElPool(t *testing.T) {
	e, j, small := newRafaga(t, 8, 2)
	ana := e.person("ana")
	e.project(e.org("ana", "gratis", ana), "web")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	release := j.stop()
	wg := parallel(40, func(int) {
		if _, err := e.svc.Overview(ctx, espacio.Person(ana.ID)); err != nil {
			t.Error(err)
		}
	})
	j.wait(t)
	time.Sleep(200 * time.Millisecond)
	if n := small.Stat().AcquiredConns(); n != 0 {
		t.Errorf("con jig sin contestar hay %d conexiones tomadas", n)
	}
	quick, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	var one int
	if err := small.QueryRow(quick, "SELECT 1").Scan(&one); err != nil {
		t.Errorf("otra petición no tiene conexión: %v", err)
	}
	release()
	wg.Wait()
	// Dos cálculos: medir, y volver a medir tras poner el tope la primera vez.
	if n := j.calls.Load(); n > 3 {
		t.Errorf("cuarenta lecturas preguntaron %d veces a jig", n)
	}
}

// Reservas y lecturas a la vez, con dos conexiones: entra exactamente lo que cabe.
func TestRafagaDeReservasNoPasaDelTope(t *testing.T) {
	e, j, _ := newRafaga(t, 8, 2)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	p := e.project(o, "web")
	rel := e.release(p)
	var in, out atomic.Int64
	reads := parallel(20, func(int) { e.balance(espacio.Person(ana.ID)) })
	writes := parallel(20, func(int) {
		var full *quota.Exceeded
		switch err := e.attach(o, rel, mb); {
		case err == nil:
			in.Add(1)
		case errors.As(err, &full):
			out.Add(1)
		default:
			t.Error(err)
		}
	})
	reads.Wait()
	writes.Wait()
	if in.Load() != 8 || out.Load() != 12 {
		t.Fatalf("entraron %d y se rechazaron %d; querían 8 y 12", in.Load(), out.Load())
	}
	if st := e.balance(espacio.Person(ana.ID)); st.Attachments != 8*mb || j.quota[p.JigdProject] > 1 {
		t.Fatalf("adjuntos %d, tope del proyecto en jig %d", st.Attachments, j.quota[p.JigdProject])
	}
}

// Lo apuntado mientras se preguntaba a jig cuenta: la reserva se decide con la base leída dentro de su transacción.
func TestReservaVeLoApartadoMientrasMedia(t *testing.T) {
	e, j, _ := newRafaga(t, 8, 2)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	rel := e.release(e.project(o, "web"))
	release := j.stop()
	done := make(chan error, 1)
	go func() { done <- e.attach(o, rel, 4*mb) }()
	j.wait(t)
	e.exec(`INSERT INTO release_attachments (id, release_id, name, mime, size, sha256, storage_key, uploaded_by)
		VALUES (gen_random_uuid(), $1, 'otro', 'application/octet-stream', $2, 'x', 'x', 'ana')`, rel, 6*mb)
	release()
	var full *quota.Exceeded
	if err := <-done; !errors.As(err, &full) {
		t.Fatalf("no cabía: %v", err)
	}
}

// Quien pide con un cálculo en marcha recibe el siguiente, que ve lo que ya había cambiado.
func TestLecturaNoRecibeUnResultadoAnterior(t *testing.T) {
	e, j, _ := newRafaga(t, 8, 2)
	ana, beto := e.person("ana"), e.person("beto")
	rel := e.release(e.project(e.org("ana", "gratis", ana), "web"))
	e.project(e.org("beto", "gratis", beto), "web")
	ctx := context.Background()
	read := func(o espacio.Owner) chan espacio.State {
		out := make(chan espacio.State, 1)
		go func() {
			st, err := e.svc.Balance(ctx, o, 0, nil)
			if err != nil {
				t.Error(err)
			}
			out <- st
		}()
		return out
	}
	release := j.stop()
	first := read(espacio.Person(ana.ID))
	j.wait(t)
	e.exec(`INSERT INTO release_attachments (id, release_id, name, mime, size, sha256, storage_key, uploaded_by)
		VALUES (gen_random_uuid(), $1, 'otro', 'application/octet-stream', $2, 'x', 'x', 'ana')`, rel, mb)
	second, other := read(espacio.Person(ana.ID)), read(espacio.Person(beto.ID))
	release()
	<-first
	if st := <-second; st.Attachments != mb || st.Owner != espacio.Person(ana.ID) {
		t.Errorf("ana: %d de %v", st.Attachments, st.Owner)
	}
	if st := <-other; st.Attachments != 0 || st.Owner != espacio.Person(beto.ID) || len(st.Projects) != 1 || st.Projects[0].OrgSlug != "beto" {
		t.Errorf("beto recibe lo de otro: %+v", st)
	}
}

// El resumen del plan mide el espacio antes de abrir su transacción: con una sola conexión y varios a la vez, todos contestan.
func TestResumenDelPlanConUnaSolaConexion(t *testing.T) {
	e, _, _ := newRafaga(t, 8, 1)
	ana := e.person("ana")
	o := e.org("ana", "gratis", ana)
	e.project(o, "web")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	parallel(12, func(int) {
		if _, err := e.qs.SummarizeOrg(ctx, o.ID); err != nil {
			t.Error(err)
		}
	}).Wait()
}
