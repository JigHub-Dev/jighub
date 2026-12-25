package timbre

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"jighub/internal/dbtest"
)

func enMarcha(t *testing.T, pool *pgxpool.Pool) *Timbre {
	t.Helper()
	antes := alcance
	alcance = 0 // sin el repaso del principio, que taparía un aviso perdido
	ctx, parar := context.WithCancel(context.Background())
	b, fin := Nuevo(pool), make(chan struct{})
	go func() { defer close(fin); b.Run(ctx) }()
	t.Cleanup(func() { parar(); <-fin; alcance = antes })
	hasta(t, "el timbre no escucha", b.Vivo)
	return b
}

func hasta(t *testing.T, que string, ok func() bool) {
	t.Helper()
	for fin := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(fin) {
			t.Fatal(que)
		}
	}
}

type probar struct {
	Modo string `json:"modo"`
}

func (probar) Kind() string { return "probar" }

type probador struct {
	river.WorkerDefaults[probar]
	hechos chan string
}

func (*probador) NextRetry(*river.Job[probar]) time.Time { return time.Now().Add(2 * time.Second) }

func (p *probador) Work(_ context.Context, j *river.Job[probar]) error {
	primera := j.Attempt == 1 && time.Since(j.CreatedAt) < time.Second
	switch {
	case primera && j.Args.Modo == "aplazado":
		return river.JobSnooze(2 * time.Second)
	case primera && j.Args.Modo == "reintento":
		return errors.New("otra vez")
	}
	p.hechos <- j.Args.Modo
	return nil
}

// Con River preguntando cada minuto, todo se trabaja a su hora: lo inmediato, el segundo de dos seguidos (River solo avisa del
// primero), lo aplazado y el reintento corto (de esos River no avisa).
func TestLaColaSeTrabajaASuHoraSinPreguntar(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	enMarcha(t, pool)
	w := &probador{hechos: make(chan string, 10)}
	workers := river.NewWorkers()
	river.AddWorker(workers, w)
	rc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{FetchPollInterval: time.Minute, Workers: workers,
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 5}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := rc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Stop(ctx) }()
	time.Sleep(time.Second) // la primera consulta de River, la del arranque
	start := time.Now()
	for _, modo := range []string{"uno", "dos", "aplazado", "reintento", "programado"} {
		var o *river.InsertOpts
		if modo == "programado" {
			o = &river.InsertOpts{ScheduledAt: start.Add(2 * time.Second)}
		}
		if _, err := rc.Insert(ctx, probar{Modo: modo}, o); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		select {
		case modo := <-w.hechos:
			// El planificador de River pasa cada 5 segundos, como siempre; lo que sobra es margen de la prueba.
			if tarda := time.Since(start); (modo == "uno" || modo == "dos") && tarda > 2*time.Second || tarda > 9*time.Second {
				t.Errorf("%s tardó %v", modo, tarda)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("un trabajo se quedó esperando a que River preguntara")
		}
	}
}

// Lo que se apunta en la base llega a quien espera ese tema, y a nadie más.
func TestAvisaDeSuTema(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	b := Nuevo(pool)
	cortes, cierres := b.Oir(Cortes), b.Oir(Cierres)
	run, parar := context.WithCancel(ctx)
	fin := make(chan struct{})
	go func() { defer close(fin); b.Run(run) }()
	defer func() { parar(); <-fin }()
	for _, c := range []<-chan struct{}{cortes, cierres} { // el de empezar a escuchar
		select {
		case <-c:
		case <-time.After(10 * time.Second):
			t.Fatal("no avisó al empezar a escuchar")
		}
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO jigd_cortes (sub) VALUES ('ana'), ('beto')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cortes:
	case <-time.After(3 * time.Second):
		t.Fatal("un corte apuntado no avisó")
	}
	select {
	case <-cierres:
		t.Fatal("un corte avisó a quien espera cierres")
	default:
	}
}
