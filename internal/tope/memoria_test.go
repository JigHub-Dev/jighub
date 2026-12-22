package tope

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

func person(id uuid.UUID) context.Context {
	return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
}

func visitor(ip string) context.Context { return WithOrigin(person(uuid.Nil), ip) }

func refused(t *testing.T, err error, tooBig bool) {
	t.Helper()
	var e *MemoryError
	if !errors.As(err, &e) || e.TooBig != tooBig {
		t.Fatalf("quiero negativa (no cabe=%v), sale %v", tooBig, err)
	}
}

// Con 1400: fondo de peticiones 1050 y de tareas 350; una cuenta no pasa de 466 sin ser trabajo grande.
func TestMemoryShares(t *testing.T) {
	m := NewMemory(1400)
	ana, beto := person(uuid.New()), person(uuid.New())

	_, _, err := m.Reserve(ana, 1051) // no cabe ni con el fondo vacío
	refused(t, err, true)

	_, soltar, err := m.Reserve(ana, 300)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, _, err = m.Reserve(ana, 201) // pasaría de su tercio
	refused(t, err, false)
	if d := time.Since(start); d < time.Second || d > 5*time.Second {
		t.Fatalf("esperó %v", d)
	}
	_, pequeno, err := m.Reserve(ana, 150)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = m.TryReserve(ana, 17)
	refused(t, err, false)
	_, soltarBeto, err := m.Reserve(beto, 460)
	if err != nil {
		t.Fatal(err)
	}
	// El fondo tiene su parte aunque las peticiones estén llenas, y si pide más que ella corre solo.
	_, soltarFondo, err := m.Reserve(context.Background(), 5000)
	if err != nil {
		t.Fatal(err)
	}
	soltarFondo()

	// Al soltar, quien esperaba entra.
	done := make(chan error, 1)
	go func() {
		_, r, err := m.Reserve(ana, 300)
		if err == nil {
			r()
		}
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	soltar()
	soltar() // dos veces no descuenta dos veces
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	pequeno()
	soltarBeto()
	if m.used != 0 || m.back != 0 || m.anons != 0 || len(m.by) != 0 || m.huge || len(m.turns) != 0 || m.drain != 0 {
		t.Fatalf("quedó ocupado: %d %d %d %v %v %v %d", m.used, m.back, m.anons, m.by, m.huge, m.turns, m.drain)
	}
}

// Lo que pasa del tercio corre de uno en uno y con turno: quien esperaba va antes que quien acaba de terminar.
func TestMemoryHugeJobsTakeTurns(t *testing.T) {
	m := NewMemory(1400)
	ana, beto := person(uuid.New()), person(uuid.New())
	_, soltar, err := m.Reserve(ana, 900)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = m.TryReserve(beto, 500)
	refused(t, err, false)
	_, pequeno, err := m.TryReserve(person(uuid.New()), 150) // los corrientes caben al lado
	if err != nil {
		t.Fatal(err)
	}
	pequeno()
	soltar()
	_, _, err = m.TryReserve(ana, 500) // beto está en la cola
	refused(t, err, false)
	_, otro, err := m.TryReserve(beto, 500)
	if err != nil {
		t.Fatal(err)
	}
	otro()
	if _, _, err := m.TryReserve(ana, 500); err != nil {
		t.Fatal(err)
	}
}

// Mientras el grande espera sitio, los corrientes no se lo quitan.
func TestMemoryHugeJobMakesRoom(t *testing.T) {
	m := NewMemory(1400)
	_, uno, err := m.Reserve(person(uuid.New()), 400)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, r, err := m.Reserve(person(uuid.New()), 900)
		if err == nil {
			r()
		}
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	_, _, err = m.TryReserve(person(uuid.New()), 200)
	refused(t, err, false)
	uno()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Con muchas direcciones, los visitantes sin cuenta comparten un fondo pequeño y no dejan fuera a quien la tiene.
func TestMemoryVisitorsShareASmallPool(t *testing.T) {
	m := NewMemory(1400)
	for _, ip := range []string{"1.1.1.1", "2.2.2.2"} {
		if _, _, err := m.Reserve(visitor(ip), 140); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(visitor("4.4.4.4"), 100*time.Millisecond)
	defer cancel()
	if _, _, err := m.Reserve(ctx, 100); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("una petición cancelada sale de la cola: %v", err)
	}
	if _, _, err := m.Reserve(person(uuid.New()), 460); err != nil {
		t.Fatal(err)
	}
}

// Con el reparto corto (192 MiB) una búsqueda de 40 MiB no cabe en el quinto de los visitantes: va en su propio fondo, así lo
// que otra dirección retiene leyendo despacio no la deja fuera, ni ella a las páginas, y descargar los datos de una cuenta
// (96 MiB) sigue cabiendo.
func TestMemoryVisitorSearchesHaveTheirOwnRoom(t *testing.T) {
	const search, page = 40 << 20, 8 << 20
	m := NewMemory(192 << 20)
	seek := func(ip string) (context.Context, func()) {
		t.Helper()
		ctx, release, err := m.TryReserve(ForSearch(visitor(ip)), search)
		if err != nil {
			t.Fatalf("%s no buscó: %v", ip, err)
		}
		return ctx, release
	}
	_, slow, err := m.TryReserve(visitor("192.0.2.1"), page)
	if err != nil {
		t.Fatal(err)
	}
	a, done := seek("192.0.2.2")
	_, _, err = m.TryReserve(ForSearch(visitor("192.0.2.3")), search)
	refused(t, err, false) // una a la vez
	m.Yield(a, page)       // ya buscó: lo que queda pasa al fondo de los demás
	b, next := seek("192.0.2.3")
	m.Yield(b, page)
	_, export, err := m.TryReserve(person(uuid.New()), 96<<20) // tres páginas retenidas
	if err != nil {
		t.Fatalf("la descarga de una cuenta no cupo: %v", err)
	}
	export()
	// Con el fondo de los demás lleno, lo que queda de una búsqueda no pasa a él y sigue cabiendo otra.
	_, zip, err := m.TryReserve(visitor("192.0.2.4"), 14<<20)
	if err != nil {
		t.Fatal(err)
	}
	c, third := seek("192.0.2.5")
	m.Yield(c, page)
	_, fourth := seek("192.0.2.6")
	for _, release := range []func(){slow, done, next, zip, third, fourth} {
		release()
	}
	if m.used != 0 || m.anons != 0 || m.searching != 0 || len(m.by) != 0 {
		t.Fatalf("quedó ocupado: %d %d %d %v", m.used, m.anons, m.searching, m.by)
	}
}

// Un trabajo de visitante mayor que su fondo no se niega: corre cuando no hay otro de visitante.
func TestMemoryBigVisitorJobRunsAlone(t *testing.T) {
	m := NewMemory(1400)
	_, soltar, err := m.Reserve(visitor("1.1.1.1"), 400)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = m.TryReserve(visitor("2.2.2.2"), 10)
	refused(t, err, false)
	soltar()
	if _, _, err := m.TryReserve(visitor("2.2.2.2"), 10); err != nil {
		t.Fatal(err)
	}
}

// Carry lleva la reserva a una llamada interna que no hereda el contexto.
func TestMemoryCarry(t *testing.T) {
	m := NewMemory(1400)
	ana := person(uuid.New())
	ctx, soltar, err := m.Reserve(ana, 300)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.TryReserve(Carry(ctx, ana), 300); err != nil || m.used != 300 {
		t.Fatalf("la llevada: %v, ocupado %d", err, m.used)
	}
	soltar()
	if _, _, err := m.TryReserve(Carry(ctx, ana), 300); err != nil || m.used != 300 {
		t.Fatalf("una reserva ya soltada no cubre nada: %v, ocupado %d", err, m.used)
	}
}

// Pedir dos veces en la misma petición no toma nada ni se espera a sí mismo; tras soltar, vuelve a contar.
func TestMemoryNestedReserve(t *testing.T) {
	m := NewMemory(1200)
	ctx, soltar, err := m.Reserve(person(uuid.New()), 400)
	if err != nil {
		t.Fatal(err)
	}
	_, dentro, err := m.Reserve(ctx, 400)
	if err != nil || m.used != 400 {
		t.Fatalf("anidada: %v, ocupado %d", err, m.used)
	}
	dentro()
	if m.used != 400 {
		t.Fatal("la anidada no suelta lo de fuera")
	}
	soltar()
	_, otra, err := m.Reserve(ctx, 100)
	if err != nil || m.used != 100 {
		t.Fatalf("tras soltar: %v, ocupado %d", err, m.used)
	}
	otra()
	var b strings.Builder
	m.WriteMetrics(&b)
	if !strings.Contains(b.String(), "jighub_heavy_memory_bytes 1200\n") || !strings.Contains(b.String(), `jighub_heavy_rejected_total{reason="busy"} 0`) {
		t.Fatal(b.String())
	}
}

func TestCgroupLimit(t *testing.T) {
	dir := t.TempDir()
	write := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(dir+"/self", "0::/web.slice/jighub.service\n")
	write(dir+"/root/web.slice/memory.max", "1073741824\n")
	write(dir+"/root/web.slice/jighub.service/memory.max", "805306368\n")
	if got := cgroupLimit(dir+"/self", dir+"/root"); got != 805306368 {
		t.Fatalf("%d", got)
	}
	write(dir+"/root/web.slice/jighub.service/memory.max", "max\n")
	if got := cgroupLimit(dir+"/self", dir+"/root"); got != 1073741824 {
		t.Fatalf("con el del padre: %d", got)
	}
}

// Quien espera a jig deja el turno del trabajo grande a otro, y lo que ya no tiene cargado.
func TestYieldFreesTheHugeTurn(t *testing.T) {
	m := NewMemory(400)
	as := func() context.Context {
		id := uuid.New()
		return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
	}
	ana := as()
	held, release, err := m.TryReserve(ana, 150)
	if err != nil {
		t.Fatal(err)
	}
	bea := as()
	if _, _, err := m.TryReserve(bea, 150); err == nil {
		t.Fatal("solo un trabajo grande a la vez")
	}
	m.Yield(held, math.MaxInt64)
	if _, _, err := m.TryReserve(ana, 150); err == nil {
		t.Fatal("quien cedió el turno no lo vuelve a tomar con lo suyo todavía apartado")
	}
	if _, _, err := m.TryReserve(as(), 150); err == nil {
		t.Fatal("el turno cedido es de quien ya lo esperaba")
	}
	_, other, err := m.TryReserve(bea, 150)
	if err != nil {
		t.Fatalf("cedido el turno, entra quien lo esperaba: %v", err)
	}
	m.Yield(held, 30)
	if got := m.Used(); got != 180 {
		t.Fatalf("se queda con lo que sigue cargado: %d", got)
	}
	other()
	release()
	release()
	m.Yield(held, 10)
	if got := m.Used(); got != 0 {
		t.Fatalf("no queda nada: %d", got)
	}
}

// Quien ya retiene memoria (sus descargas) y pide un trabajo grande no hace sitio ni guarda turno: nadie espera por él.
func TestMemoryHolderDoesNotDrain(t *testing.T) {
	m := NewMemory(1400)
	ana := person(uuid.New())
	if _, _, err := m.Reserve(ana, 300); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := m.Reserve(ana, 900)
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	_, soltar, err := m.TryReserve(person(uuid.New()), 200)
	if err != nil {
		t.Fatalf("un trabajo corriente mientras ana espera: %v", err)
	}
	soltar()
	_, grande, err := m.TryReserve(person(uuid.New()), 700)
	if err != nil {
		t.Fatalf("otro trabajo grande mientras ana espera: %v", err)
	}
	grande()
	refused(t, <-done, false)
}

// Un trabajo grande de visitante que no entra por el cupo de los visitantes no vacía lo corriente: no es sitio lo que le falta.
func TestMemoryMakesRoomOnlyWhenRoomIsAllThatIsMissing(t *testing.T) {
	m := NewMemory(1200) // fondo 900, parte 400, visitantes 240
	drain := func() int64 {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.drain
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	wait := func(who context.Context) (stop func()) {
		ctx, cancel := context.WithCancel(who)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _, _ = m.ReserveWithin(ctx, 500, time.Minute)
		}()
		until("el grande no se apuntó", func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return len(m.turns) == 1
		})
		return func() { cancel(); <-done }
	}
	_, small, err := m.TryReserve(visitor("203.0.113.1"), 100)
	if err != nil {
		t.Fatal(err)
	}
	stop := wait(visitor("203.0.113.2"))
	_, release, err := m.TryReserve(person(uuid.New()), 350) // 100+350+500 pasa del fondo: vaciándolo no entraría
	if err != nil || drain() != 0 {
		t.Fatalf("vació por un trabajo que no cabe: %v, %d", err, drain())
	}
	release()
	stop()
	small()

	// Si el cupo se ocupa mientras hacía sitio, deja de hacerlo.
	_, release, err = m.TryReserve(person(uuid.New()), 400)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, other, err := m.TryReserve(person(uuid.New()), 100)
	if err != nil {
		t.Fatal(err)
	}
	defer other()
	stop = wait(visitor("203.0.113.3"))
	defer stop()
	until("con solo falta de sitio hace sitio", func() bool { return drain() == 500 })
	m.mu.Lock()
	m.take(uuid.New(), true, true, 50)
	m.wake()
	m.mu.Unlock()
	until("siguió vaciando sin poder entrar", func() bool { return drain() == 0 })
}

// huge aparta en un reparto de 400 un trabajo grande (150) de una cuenta nueva.
func huge(m *Memory) (context.Context, func(), error) {
	return m.TryReserve(person(uuid.New()), 150)
}

// used espera a que lo apartado sea want.
func used(t *testing.T, m *Memory, want int64) {
	t.Helper()
	for limit := time.Now().Add(5 * time.Second); m.Used() != want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(limit) {
			t.Errorf("apartado %d, quiero %d", m.Used(), want)
			return
		}
	}
}

func TestAwaitKeepsEverythingIfTheAnswerIsQuick(t *testing.T) {
	m := NewMemory(400)
	held, release, err := huge(m)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	boom := errors.New("jig")
	err = m.Await(held, 30, func() error {
		if got := m.Used(); got != 150 {
			t.Errorf("no se cede nada: %d", got)
		}
		return boom
	})
	if !errors.Is(err, boom) || m.Used() != 150 {
		t.Fatalf("sale lo de la lectura y queda lo de antes: %v %d", err, m.Used())
	}
}

func TestAwaitGivesUpTheTurnWhileSlowAndTakesItBack(t *testing.T) {
	m := NewMemory(400)
	held, release, err := huge(m)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	err = m.Await(held, 30, func() error {
		used(t, m, 30)
		_, other, err := huge(m)
		if err != nil {
			t.Errorf("mientras jig tarda entra otro grande: %v", err)
			return nil
		}
		other()
		return nil
	})
	if err != nil || m.Used() != 150 {
		t.Fatalf("recupera lo suyo: %v %d", err, m.Used())
	}
	_, _, err = huge(m)
	refused(t, err, false)
	release()
	if got := m.Used(); got != 0 {
		t.Fatalf("no queda nada: %d", got)
	}
}

func TestAwaitRefusesIfItNoLongerFits(t *testing.T) {
	m := NewMemory(400)
	held, release, err := huge(m)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var other func()
	err = m.Await(held, 30, func() error {
		used(t, m, 30)
		_, other, err = huge(m)
		return err
	})
	refused(t, err, false)
	if got := m.Used(); got != 180 {
		t.Fatalf("lo cargado sigue contado y no se pasa: %d", got)
	}
	release()
	if got := m.Used(); got != 150 {
		t.Fatalf("queda solo lo del otro: %d", got)
	}
	other()
	empty(t, m)
}

// empty comprueba que no queda nada apartado en ninguna cuenta.
func empty(t *testing.T, m *Memory) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.used != 0 || m.back != 0 || m.anons != 0 || m.searching != 0 || len(m.by) != 0 || m.huge || m.drain != 0 {
		t.Errorf("quedan contadores: used=%d back=%d anons=%d buscando=%d cuentas=%d grande=%v drain=%d", m.used, m.back, m.anons, m.searching, len(m.by), m.huge, m.drain)
	}
}

// Una búsqueda de visita que cede mientras jig tarda sigue siendo una búsqueda: recupera lo suyo en su fondo, no en el de los
// demás trabajos, y si otra lo ocupó entretanto se le niega; nada queda contado dos veces.
func TestAwaitKeepsAVisitorSearchInItsRoom(t *testing.T) {
	const search, page, rest = 40 << 20, 8 << 20, 30 << 20
	m := NewMemory(192 << 20)
	held, release, err := m.TryReserve(ForSearch(visitor("192.0.2.1")), search)
	if err != nil {
		t.Fatal(err)
	}
	_, slow, err := m.TryReserve(visitor("192.0.2.2"), rest) // el fondo de las páginas, casi lleno
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Await(held, page, func() error { used(t, m, page+rest); return nil }); err != nil {
		t.Fatalf("no recuperó lo suyo: %v", err)
	}
	if m.searching != search || m.anons != rest {
		t.Fatalf("cambió de fondo: buscando %d, páginas %d", m.searching, m.anons)
	}
	var next func()
	err = m.Await(held, page, func() error {
		used(t, m, page+rest)
		_, next, err = m.TryReserve(ForSearch(visitor("192.0.2.3")), search)
		return err
	})
	refused(t, err, false)
	release()
	next()
	slow()
	empty(t, m)
}

// Un pánico en la lectura, antes o después de ceder, no descuadra nada al soltar.
func TestAwaitPanicLeavesNothingBehind(t *testing.T) {
	for name, late := range map[string]bool{"enseguida": false, "después de ceder": true} {
		t.Run(name, func(t *testing.T) {
			m := NewMemory(400)
			held, release, err := huge(m)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			func() {
				defer func() {
					if recover() == nil {
						t.Error("el pánico sigue su camino")
					}
				}()
				_ = m.Await(held, 30, func() error {
					if late {
						used(t, m, 30)
					}
					panic("jig")
				})
			}()
			if !late {
				time.Sleep(2 * slowAnswer) // el temporizador quedó parado: ya no cede nada
				if got := m.Used(); got != 150 {
					t.Errorf("apartado tras el pánico: %d", got)
				}
			}
			release()
			empty(t, m)
		})
	}
}
