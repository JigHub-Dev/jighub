package onboarding_test

// El cupo diario de proyectos por persona (accounts.DailyLimit), comprobado en el servicio.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
)

// daily pone un cupo de n con un reloj que la prueba mueve.
func (e *rlsEnv) daily(n int) (now *time.Time) {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	e.svc.Daily = &accounts.DailyLimit{Pool: e.svc.Pool, PerDay: n, Now: func() time.Time { return at }}
	return &at
}

func (e *rlsEnv) delete(t *testing.T, id uuid.UUID) {
	t.Helper()
	if _, err := e.admin.Exec(context.Background(), "DELETE FROM projects WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	e.jig.names = nil
}

func rated(t *testing.T, err error) string {
	t.Helper()
	if accounts.KindOf(err) != accounts.KindRate || accounts.HTTPStatus(err) != 429 {
		t.Fatalf("quería el cupo diario, dio %v", err)
	}
	return err.Error()
}

// Crear y borrar en bucle se para en el cupo: borrar no lo devuelve, y a las 24 horas vuelve a caber.
func TestCupoDiarioCrearYBorrarEnBucle(t *testing.T) {
	e := newRLSEnv(t)
	now := e.daily(3)
	for i := range 3 {
		p, err := e.create(fmt.Sprintf("p%d", i))
		if err != nil {
			t.Fatal(err)
		}
		e.delete(t, p.ID)
	}
	_, err := e.create("otro")
	msg := rated(t, err)
	for _, want := range []string{"máximo de 3 proyectos", "no devuelve el cupo", "dentro de 24 h 0 min", "a las 10:00 UTC"} {
		if !strings.Contains(msg, want) {
			t.Errorf("falta %q en %q", want, msg)
		}
	}
	if e.jig.writes != 3 || e.rows(t, "project_reservations") != 0 {
		t.Errorf("lo rechazado no llega a jig ni deja reserva: %d escrituras", e.jig.writes)
	}
	// Importar también mira el cupo antes de empezar.
	_, err = e.svc.StartImport(e.ctx, e.c, onboarding.ImportRequest{Org: e.org, URL: "https://git.example.com/x.git", Name: "imp", Visibility: authz.VisPrivate})
	rated(t, err)
	*now = now.Add(24*time.Hour + time.Second)
	if _, err := e.create("otro"); err != nil {
		t.Fatalf("pasado un día vuelve a caber: %v", err)
	}
}

// Lo que jig rechaza sin escribir no gasta; repetir el mismo proyecto (un reintento) tampoco.
func TestCupoDiarioSoloGastaLoEscrito(t *testing.T) {
	e := newRLSEnv(t)
	e.daily(1)
	e.jig.fail = &jigd.Error{Code: "InvalidArgument", Message: "no"}
	if _, err := e.create("uno"); err == nil {
		t.Fatal("jig rechazó y no hubo error")
	}
	e.jig.fail = nil
	if _, err := e.create("uno"); err != nil {
		t.Fatalf("el rechazo de jig no gasta: %v", err)
	}
	ref := uuid.New()
	by := e.c.Actor.ID
	e.daily(5)
	for range 3 {
		if err := e.svc.Daily.Spend(context.Background(), by, ref); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := e.admin.QueryRow(context.Background(), "SELECT count(*) FROM project_creations WHERE ref = $1", ref).Scan(&n); err != nil || n != 1 {
		t.Errorf("un ref gasta una vez: %d %v", n, err)
	}
}

// Muchas altas a la vez no pasan del cupo.
func TestCupoDiarioALaVez(t *testing.T) {
	e := newRLSEnv(t)
	e.daily(3)
	var wg sync.WaitGroup
	var mu sync.Mutex
	entered := 0
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := e.svc.Daily.Spend(context.Background(), e.c.Actor.ID, uuid.New())
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				entered++
			case accounts.KindOf(err) != accounts.KindRate:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if entered != 3 {
		t.Errorf("entraron %d de un cupo de 3", entered)
	}
}

// Un agente gasta el cupo de su responsable; la administración no tiene cupo.
func TestCupoDiarioAgentesYAdministracion(t *testing.T) {
	e := newRLSEnv(t)
	e.daily(1)
	ctx := context.Background()
	owner := e.c.Actor.ID
	var bot uuid.UUID
	if err := e.admin.QueryRow(ctx, "INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('bot', 'bot', 'agent', $1) RETURNING id", owner).Scan(&bot); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Daily.Spend(ctx, bot, uuid.New()); err != nil {
		t.Fatal(err)
	}
	rated(t, e.svc.Daily.Spend(ctx, owner, uuid.New()))
	rated(t, e.svc.Daily.Check(ctx, bot))
	if _, err := e.admin.Exec(ctx, "UPDATE users SET is_instance_admin = true WHERE id = $1", owner); err != nil {
		t.Fatal(err)
	}
	for _, who := range []uuid.UUID{owner, bot} {
		if err := e.svc.Daily.Spend(ctx, who, uuid.New()); err != nil {
			t.Errorf("la administración no tiene cupo: %v", err)
		}
	}
}
