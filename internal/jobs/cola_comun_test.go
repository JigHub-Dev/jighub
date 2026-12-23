package jobs

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

type colaVieja struct {
	mu                        sync.Mutex
	exportados                []uuid.UUID
	cadenas, limpiezasDeTarea int
}

func (c *colaVieja) Run(_ context.Context, id uuid.UUID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.exportados = append(c.exportados, id)
	return nil
}
func (c *colaVieja) Fail(context.Context, uuid.UUID, string) {}
func (c *colaVieja) Sweep(context.Context) error             { return nil }

func (c *colaVieja) RunRestack(context.Context, RestackArgs, bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cadenas++
	return nil
}
func (c *colaVieja) ChainsBehind(context.Context) ([]RestackArgs, error) { return nil, nil }

func (c *colaVieja) Tick(context.Context) error { return nil }
func (c *colaVieja) Clean(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limpiezasDeTarea++
	return nil
}

// Lo que un binario anterior encoló en una cola que hoy no es la suya se hace igual, y en la de hoy.
func TestLoEncoladoEnUnaColaJuntadaSeHace(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)

	viejo, err := river.NewClient(riverpgxv5.New(pool), &river.Config{}) // solo encola, como el binario anterior
	if err != nil {
		t.Fatal(err)
	}
	export := uuid.New()
	var ids []int64
	var quiere []string
	for _, j := range []struct {
		cola   string
		args   river.JobArgs
		espera time.Duration
		acaba  string
	}{
		{cola: "exportar", args: ExportIssuesArgs{ExportID: export}, acaba: QueueCommon},
		{cola: "cadenas", args: RestackArgs{ProjectID: uuid.New(), Number: 7}, acaba: QueueLong},
		{cola: "tareas", args: CleanTasksArgs{}, acaba: QueueCommon},
		// Del reloj y único: mientras espera, el nuevo no puede pedir otro.
		{cola: "cuidado", args: MeterUsageArgs{}, acaba: QueueCommon},
		{cola: "envio", args: RestackArgs{ProjectID: uuid.New(), Number: 8}, acaba: QueueLong},
		// Uno largo en la común. Programado, para que no lo coja nadie antes de que lo pasen.
		{cola: QueueCommon, args: RestackArgs{ProjectID: uuid.New(), Number: 9}, espera: 30 * time.Second, acaba: QueueLong},
	} {
		opts := &river.InsertOpts{Queue: j.cola}
		if j.espera > 0 {
			opts.ScheduledAt = time.Now().Add(j.espera)
		}
		res, err := viejo.Insert(ctx, j.args, opts)
		if err != nil {
			t.Fatalf("%s: %v", j.cola, err)
		}
		ids, quiere = append(ids, res.Job.ID), append(quiere, j.acaba)
	}
	// Uno de ellos, esperando su reintento.
	if _, err := pool.Exec(ctx, `UPDATE river_job SET state = 'retryable', scheduled_at = now() - interval '1 minute' WHERE id = $1`, ids[1]); err != nil {
		t.Fatal(err)
	}

	f := &colaVieja{}
	rc, err := New(pool, store.New(pool), nil, WithIssueExports(f), WithRestacks(f), WithTasks(f))
	if err != nil {
		t.Fatal(err)
	}
	if err := rc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = rc.StopAndCancel(stop)
	})

	var hechos int
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE id = ANY($1) AND state = 'completed'`,
			ids).Scan(&hechos); err != nil {
			t.Fatal(err)
		}
		if hechos == len(ids) {
			break
		}
	}
	if hechos != len(ids) {
		cuentas, err := Queues(ctx, pool)
		t.Fatalf("se hicieron %d de %d; colas: %+v %v", hechos, len(ids), cuentas, err)
	}
	for i, id := range ids {
		var cola string
		if err := pool.QueryRow(ctx, `SELECT queue FROM river_job WHERE id = $1`, id).Scan(&cola); err != nil {
			t.Fatal(err)
		}
		if cola != quiere[i] {
			t.Errorf("trabajo %d: acabó en %q y va en %q", i, cola, quiere[i])
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.exportados) != 1 || f.exportados[0] != export || f.cadenas != 3 || f.limpiezasDeTarea != 1 {
		t.Errorf("exportados %v, cadenas %d, limpiezas %d", f.exportados, f.cadenas, f.limpiezasDeTarea)
	}
}

// Con un trabajo largo en curso, el siguiente se aplaza y no ocupa el otro puesto de la común.
func TestSoloUnTrabajoLargoALaVez(t *testing.T) {
	ctx := context.Background()
	largo := &turnoLargo{}
	release, ok := largo.take()
	if !ok {
		t.Fatal("el primero tiene turno")
	}
	f := &colaVieja{}
	exportar := &exportIssuesWorker{e: f, largo: largo}
	job := &river.Job[ExportIssuesArgs]{JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 3}, Args: ExportIssuesArgs{ExportID: uuid.New()}}
	for nombre, err := range map[string]error{
		"exportar": exportar.Work(ctx, job),
		"cargar":   (&loadIssuesWorker{largo: largo}).Work(ctx, &river.Job[LoadIssuesArgs]{JobRow: &rivertype.JobRow{}}),
		"proyecto": (&exportProjectWorker{largo: largo}).Work(ctx, &river.Job[ExportProjectArgs]{JobRow: &rivertype.JobRow{}}),
	} {
		var aplazado *rivertype.JobSnoozeError
		if !errors.As(err, &aplazado) || aplazado.Duration != turnoEspera {
			t.Errorf("%s con el turno ocupado: %v", nombre, err)
		}
	}
	release()
	if err := exportar.Work(ctx, job); err != nil || len(f.exportados) != 1 {
		t.Errorf("al soltarlo: %v, %v", err, f.exportados)
	}
}

func TestLosLargosVanAparte(t *testing.T) {
	largos := []interface {
		river.JobArgs
		river.JobArgsWithInsertOpts
	}{PushMirrorArgs{}, SweepImportsArgs{}, RunDeletionsArgs{}, CompleteScimGroupsArgs{}, RestackArgs{}}
	if len(largos) != len(tiposLargos) {
		t.Errorf("tiposLargos tiene %d y esta prueba %d", len(tiposLargos), len(largos))
	}
	for _, a := range largos {
		if q := a.InsertOpts().Queue; q != QueueLong || !slices.Contains(tiposLargos, a.Kind()) {
			t.Errorf("%s: cola %q", a.Kind(), q)
		}
	}
}
