package jobs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// correoEnv deja dos avisos de seguridad pendientes y apunta lo que el SMTP simulado recibe.
type correoEnv struct {
	admin, app *pgxpool.Pool
	ctx        context.Context

	mu      sync.Mutex
	enviado map[string]int
}

func newCorreoEnv(t *testing.T) *correoEnv {
	t.Helper()
	admin := dbtest.Pool(t)
	e := &correoEnv{admin: admin, app: dbtest.CloudPool(t, admin), ctx: rls.Maintenance(context.Background(), "prueba: el correo"), enviado: map[string]int{}}
	u, err := store.New(admin).CreateUser(context.Background(), store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"uno@ejemplo.test", "dos@ejemplo.test"} {
		if _, err := admin.Exec(context.Background(), "INSERT INTO security_mails (user_id, address, subject, body, href) VALUES ($1, $2, 'Cambió tu correo', 'Fue hace un momento.', '/ajustes')", u.ID, to); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// worker es una réplica: su propio pool y su propio Mailer. antes se llama mientras el SMTP «tarda».
func (e *correoEnv) worker(pool *pgxpool.Pool, antes func(to string)) *flushMailWorker {
	return &flushMailWorker{pool: pool, m: &notify.Mailer{Q: store.New(pool), Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>"},
		Transport: func(to, _, _, _, _ string) error {
			if antes != nil {
				antes(to)
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			e.enviado[to]++
			return nil
		}}}
}

func (e *correoEnv) quiero(t *testing.T, momento string, enviados map[string]int, pendientes int) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, to := range []string{"uno@ejemplo.test", "dos@ejemplo.test"} {
		if e.enviado[to] != enviados[to] {
			t.Errorf("%s: %s recibió %d, quería %d", momento, to, e.enviado[to], enviados[to])
		}
	}
	var n int
	if err := e.admin.QueryRow(context.Background(), "SELECT count(*) FROM security_mails WHERE sent_at IS NULL").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != pendientes {
		t.Errorf("%s: %d pendientes, quería %d", momento, n, pendientes)
	}
}

var cadaUnoUnaVez = map[string]int{"uno@ejemplo.test": 1, "dos@ejemplo.test": 1}

func TestDosPasadasDeCorreoALaVezNoReenvian(t *testing.T) {
	e := newCorreoEnv(t)
	entro, seguir, fin := make(chan struct{}), make(chan struct{}), make(chan error)
	var una sync.Once
	lenta := e.worker(e.app, func(string) { una.Do(func() { close(entro); <-seguir }) })
	go func() { fin <- lenta.Work(e.ctx, nil) }()
	<-entro

	otra := e.worker(dbtest.CloudPool(t, e.admin), nil) // otra réplica
	ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
	defer cancel()
	if err := otra.Work(ctx, nil); err != nil {
		t.Fatal(err)
	}
	e.quiero(t, "con la primera a medias", map[string]int{}, 2)

	close(seguir)
	if err := <-fin; err != nil {
		t.Fatal(err)
	}
	if err := otra.Work(ctx, nil); err != nil {
		t.Fatal(err)
	}
	e.quiero(t, "al terminar", cadaUnoUnaVez, 0)
}

func TestCorreoQueSaleConElPlazoVencidoQuedaMarcado(t *testing.T) {
	e := newCorreoEnv(t)
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	// El plazo del trabajo vence mientras el primer correo está saliendo.
	if err := e.worker(e.app, func(string) { cancel() }).Work(ctx, nil); err == nil {
		t.Fatal("la pasada cortada tenía que decirlo")
	}
	e.quiero(t, "tras el corte", map[string]int{"uno@ejemplo.test": 1}, 1)
	if err := e.worker(e.app, nil).Work(e.ctx, nil); err != nil {
		t.Fatal(err)
	}
	e.quiero(t, "la pasada siguiente", cadaUnoUnaVez, 0)
}

func TestUnaPasadaQueCaeNoPierdeCorreosNiDejaElCerrojo(t *testing.T) {
	e := newCorreoEnv(t)
	func() {
		defer func() { _ = recover() }()
		_ = e.worker(e.app, func(string) { panic("se cae a mitad del envío") }).Work(e.ctx, nil)
	}()
	e.quiero(t, "tras la caída", map[string]int{}, 2)
	if err := e.worker(e.app, nil).Work(e.ctx, nil); err != nil {
		t.Fatal(err)
	}
	e.quiero(t, "la pasada siguiente", cadaUnoUnaVez, 0)
}

// Un correo que no salió deja el trabajo fallido, no completado, y sigue pendiente.
func TestCorreoQueNoSaleFallaElTrabajo(t *testing.T) {
	e := newCorreoEnv(t)
	w := e.worker(e.app, nil)
	w.m.Transport = func(string, string, string, string, string) error { return errors.New("servidor caído") }
	if err := w.Work(e.ctx, nil); err == nil {
		t.Fatal("sin ningún envío, el trabajo tenía que fallar")
	}
	e.quiero(t, "con el SMTP caído", map[string]int{}, 2)
}
