package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type buzonAlertas struct {
	subjects, bodies []string
	err              error
}

func (b *buzonAlertas) Deliver(_ context.Context, _ notify.Class, _, subject, body string) error {
	if b.err != nil {
		return b.err
	}
	b.subjects, b.bodies = append(b.subjects, subject), append(b.bodies, body)
	return nil
}

func TestCorreoALaAdministracion(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	if _, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET is_instance_admin = true, email = 'ana@ejemplo.test' WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	state := BackupState{Known: true}
	mail := &buzonAlertas{}
	a := &AdminAlerts{Pool: pool, Q: q, Mail: mail, BaseURL: "https://hub.test", Now: func() time.Time { return now },
		Backups: func(time.Time) BackupState { return state }}
	check := func(after time.Duration, want int) {
		t.Helper()
		now = now.Add(after)
		if err := a.Check(ctx); err != nil {
			t.Fatal(err)
		}
		if len(mail.subjects) != want {
			t.Fatalf("salieron %d correos, quería %d: %q", len(mail.subjects), want, mail.subjects)
		}
	}
	check(0, 0)            // recién instalada, sin respaldo todavía
	check(27*time.Hour, 1) // sigue sin ninguno
	state.Last, state.Late = now.Add(-48*time.Hour), true
	check(48*time.Hour, 1) // sigue igual
	check(6*24*time.Hour, 2)
	state.Late = false
	check(time.Minute, 2)
	state.Late = true
	check(time.Hour, 2) // volvió antes de un día
	check(24*time.Hour, 3)

	state.Late = false
	a.DiskUsed = func() (int, error) { return diskFullAt, nil }
	mail.err = errors.New("el servidor de correo no contesta")
	if err := a.Check(ctx); err == nil {
		t.Fatal("un correo que no sale tiene que decirse")
	}
	mail.err = nil
	check(time.Minute, 4) // no salió: se reintenta

	for _, queue := range []string{QueueWebhooks, QueueIndex} {
		if _, err := pool.Exec(ctx, `INSERT INTO river_job (kind, state, attempt, max_attempts, finalized_at, args, queue)
			VALUES ('index_code', 'discarded', 3, 3, $1, '{}', $2)`, now, queue); err != nil {
			t.Fatal(err)
		}
	}
	check(time.Minute, 5)
	if body := mail.bodies[4]; !strings.Contains(body, "- index_code: 1\n") || strings.Contains(body, "ejemplo.test") {
		t.Errorf("correo de la cola: %q", body)
	}
}
