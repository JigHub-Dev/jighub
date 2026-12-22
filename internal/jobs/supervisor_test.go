package jobs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeRunner imita lo que hace el cliente de River al arrancar y parar, sin base de datos.
type fakeRunner struct {
	mu        sync.Mutex
	startErrs []error // se consumen uno por Start; nil entre medias arranca bien
	starts    int     // Start llamados
	stops     int
	cancels   int
	running   bool
	stopped   chan struct{}
	closed    bool // stopped ya está cerrado
	stopFails int  // las próximas N llamadas a Stop y a StopAndCancel fallan

	startedWhileRunning bool
}

func (f *fakeRunner) Start(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	if f.running {
		f.startedWhileRunning = true
		return nil
	}
	f.stopped = make(chan struct{})
	f.closed = false
	if len(f.startErrs) > 0 {
		err := f.startErrs[0]
		f.startErrs = f.startErrs[1:]
		if err != nil {
			close(f.stopped) // River deja el cliente parado cuando Start falla
			f.closed = true
			return err
		}
	}
	f.running = true
	return nil
}

func (f *fakeRunner) halt() {
	f.running = false
	if !f.closed {
		f.closed = true
		close(f.stopped)
	}
}

func (f *fakeRunner) Stop(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	if f.stopFails > 0 {
		f.stopFails--
		return errors.New("tiempo agotado")
	}
	f.halt()
	return nil
}

func (f *fakeRunner) StopAndCancel(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels++
	if f.stopFails > 0 {
		f.stopFails--
		return errors.New("tiempo agotado")
	}
	f.halt()
	return nil
}

func (f *fakeRunner) Stopped() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopped
}

// die imita a River deteniéndose por su cuenta.
func (f *fakeRunner) die() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.halt()
}

func (f *fakeRunner) counts() (starts, stops, cancels int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts, f.stops, f.cancels
}

func (f *fakeRunner) badStart() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.startedWhileRunning
}

func (f *fakeRunner) isRunning() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

func fastConfig(ping func(context.Context) error) SupervisorConfig {
	return SupervisorConfig{
		Ping:        ping,
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		MinBackoff:  time.Millisecond,
		MaxBackoff:  5 * time.Millisecond,
		Heartbeat:   5 * time.Millisecond,
		PingTimeout: 200 * time.Millisecond,
		StopTimeout: 200 * time.Millisecond,
		StableAfter: time.Hour,
	}
}

func okPing(context.Context) error { return nil }

// runSup arranca el supervisor y devuelve una función que lo cierra y espera a que termine.
func runSup(t *testing.T, s *Supervisor) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("Run no terminó tras cancelar el contexto")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no se cumplió a tiempo: %s", what)
}

func TestSupervisorStartsWhenDBIsUp(t *testing.T) {
	f := &fakeRunner{}
	s := NewSupervisor(f, fastConfig(okPing))
	runSup(t, s)
	eventually(t, "Up", s.Up)
	if st, _, _ := f.counts(); st != 1 || s.Restarts() != 0 {
		t.Errorf("starts=%d reinicios=%d, esperaba 1 y 0", st, s.Restarts())
	}
}

func TestSupervisorWaitsForDBBeforeStarting(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	f := &fakeRunner{}
	s := NewSupervisor(f, fastConfig(func(context.Context) error {
		if down.Load() {
			return errors.New("too many clients already")
		}
		return nil
	}))
	runSup(t, s)
	time.Sleep(40 * time.Millisecond)
	if st, _, _ := f.counts(); st != 0 || s.Up() {
		t.Fatalf("arrancó con la base caída: starts=%d up=%v", st, s.Up())
	}
	down.Store(false)
	eventually(t, "Up tras volver la base", s.Up)
	if st, _, _ := f.counts(); st != 1 {
		t.Errorf("starts=%d, esperaba 1", st)
	}
	if s.Restarts() != 0 {
		t.Errorf("el primer arranque no cuenta como reinicio: %d", s.Restarts())
	}
}

func TestSupervisorRetriesFailedStart(t *testing.T) {
	f := &fakeRunner{startErrs: []error{errors.New("error making initial connection"), errors.New("de nuevo")}}
	s := NewSupervisor(f, fastConfig(okPing))
	runSup(t, s)
	eventually(t, "Up tras dos Start fallidos", s.Up)
	if st, _, _ := f.counts(); st != 3 {
		t.Errorf("starts=%d, esperaba 3", st)
	}
}

func TestSupervisorRestartsWhenClientStopsByItself(t *testing.T) {
	f := &fakeRunner{}
	s := NewSupervisor(f, fastConfig(okPing))
	runSup(t, s)
	eventually(t, "Up", s.Up)
	f.die()
	eventually(t, "segundo arranque", func() bool { st, _, _ := f.counts(); return st == 2 && s.Up() })
	if s.Restarts() != 1 {
		t.Errorf("reinicios=%d, esperaba 1", s.Restarts())
	}
	if f.badStart() {
		t.Error("se llamó a Start con el cliente aún corriendo")
	}
}

func TestSupervisorRestartsAfterDBOutage(t *testing.T) {
	var down atomic.Bool
	f := &fakeRunner{}
	s := NewSupervisor(f, fastConfig(func(context.Context) error {
		if down.Load() {
			return errors.New("conexión rechazada")
		}
		return nil
	}))
	runSup(t, s)
	eventually(t, "Up", s.Up)
	down.Store(true)
	eventually(t, "Up falso y cliente parado mientras la base está caída", func() bool { return !s.Up() && !f.isRunning() })
	down.Store(false)
	eventually(t, "cola de nuevo en marcha", func() bool { return s.Up() && f.isRunning() })
	if s.Restarts() < 1 {
		t.Errorf("reinicios=%d, esperaba al menos 1", s.Restarts())
	}
	if f.badStart() {
		t.Error("se llamó a Start con el cliente aún corriendo")
	}
}

func TestSupervisorRestartsStalledQueue(t *testing.T) {
	var polls atomic.Int32
	cfg := fastConfig(okPing)
	cfg.Stalled = func(context.Context) (bool, error) {
		return polls.Add(1) <= 3, nil // atascada en las primeras sondas, sana después del reinicio
	}
	cfg.StalledAfter = 2
	f := &fakeRunner{}
	s := NewSupervisor(f, cfg)
	runSup(t, s)
	eventually(t, "reinicio por atasco", func() bool { return s.Restarts() >= 1 && s.Up() })
}

func TestSupervisorStalledProbeErrorDoesNotRestart(t *testing.T) {
	cfg := fastConfig(okPing)
	cfg.Stalled = func(context.Context) (bool, error) { return false, errors.New("consulta fallida") }
	f := &fakeRunner{}
	s := NewSupervisor(f, cfg)
	runSup(t, s)
	eventually(t, "Up", s.Up)
	time.Sleep(60 * time.Millisecond)
	if s.Restarts() != 0 {
		t.Errorf("un error al medir no debe reiniciar: reinicios=%d", s.Restarts())
	}
}

func TestSupervisorDoesNotStartOnTopOfClientThatWontStop(t *testing.T) {
	f := &fakeRunner{}
	s := NewSupervisor(f, fastConfig(okPing))
	runSup(t, s)
	eventually(t, "Up", s.Up)
	// River avisa de la parada (Stopped se cierra) pero el cliente sigue «corriendo» y no se deja parar las dos primeras veces:
	// falla Stop y falla StopAndCancel. El supervisor no debe llamar a Start hasta que logre pararlo.
	f.mu.Lock()
	f.stopFails = 2
	f.closed = true
	close(f.stopped)
	f.mu.Unlock()
	eventually(t, "reinicio sin pisar el cliente", func() bool { return s.Restarts() >= 1 && s.Up() })
	if f.badStart() {
		t.Error("se llamó a Start con el cliente aún corriendo")
	}
	if _, _, c := f.counts(); c < 1 {
		t.Errorf("tras fallar Stop debía probar StopAndCancel (cancels=%d)", c)
	}
}

func TestSupervisorStopsClientOnShutdown(t *testing.T) {
	f := &fakeRunner{}
	s := NewSupervisor(f, fastConfig(okPing))
	stop := runSup(t, s)
	eventually(t, "Up", s.Up)
	stop()
	if f.isRunning() {
		t.Error("el cliente seguía corriendo tras cerrar el supervisor")
	}
	if s.Up() {
		t.Error("Up debía ser falso tras cerrar")
	}
}

func TestSupervisorMetrics(t *testing.T) {
	f := &fakeRunner{}
	s := NewSupervisor(f, fastConfig(okPing))
	var b bytes.Buffer
	s.WriteMetrics(&b)
	if !strings.Contains(b.String(), "jighub_river_up 0\n") || !strings.Contains(b.String(), "jighub_river_restarts_total 0\n") {
		t.Fatalf("antes de arrancar:\n%s", b.String())
	}
	runSup(t, s)
	eventually(t, "Up", s.Up)
	f.die()
	eventually(t, "un reinicio", func() bool { return s.Restarts() == 1 && s.Up() })
	b.Reset()
	s.WriteMetrics(&b)
	if !strings.Contains(b.String(), "jighub_river_up 1\n") || !strings.Contains(b.String(), "jighub_river_restarts_total 1\n") {
		t.Fatalf("tras reiniciar:\n%s", b.String())
	}
}

func TestStalledQueueRule(t *testing.T) {
	cases := []struct {
		waiting, running int64
		max              int
		paused, want     bool
	}{
		{0, 0, 4, false, false}, // nada que hacer
		{5, 4, 4, false, false}, // todos los puestos ocupados: cola larga, no atasco
		{5, 3, 4, false, true},  // hay puesto libre y trabajo esperando
		{5, 0, 4, false, true},  // nadie trabaja
		{5, 0, 4, true, false},  // en pausa a propósito
		{0, 0, 2, false, false},
	}
	for i, c := range cases {
		if got := stalledQueue(c.waiting, c.running, c.max, c.paused); got != c.want {
			t.Errorf("caso %d: %v, esperaba %v", i, got, c.want)
		}
	}
}

func TestQueueLimits(t *testing.T) {
	if l := QueueLimits(0, 0); len(l) != 9 || l[8].Name != QueueAudit || l[3].Name != QueueRefresh || l[0].MaxWorkers != defaultWorkers || l[1].Name != QueueIndex || l[1].MaxWorkers != 1 || l[2].Name != QueueWebhooks || l[2].MaxWorkers != webhookWorkers {
		t.Errorf("sin importaciones: %+v", l)
	}
	if l := QueueLimits(3, 2); len(l) != 12 || l[11].Name != QueuePush || l[1].MaxWorkers != 2 || l[9].Name != QueueImport || l[9].MaxWorkers != 3 || l[10].Name != QueueMirror || l[10].MaxWorkers != 3 {
		t.Errorf("con importaciones: %+v", l)
	}
}
