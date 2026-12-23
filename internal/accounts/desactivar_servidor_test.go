package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
)

func TestDesactivarDesdeElServidor(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedSessionAndToken(t, e.maint)

	_, err := e.svc.SetDisabledFromServer(ctx, "no-existe", true)
	wantKind(t, err, accounts.KindNotFound, "cuenta inexistente")

	u, err := e.svc.SetDisabledFromServer(ctx, "mante", true)
	if err != nil || !u.DisabledAt.Valid {
		t.Fatalf("desactivar: %v %v", u.DisabledAt, err)
	}
	if n := e.countOf(t, `SELECT count(*) FROM sessions WHERE user_id = $1`, e.maint.ID); n != 0 {
		t.Fatalf("sesiones que quedan: %d", n)
	}
	if n := e.countOf(t, `SELECT count(*) FROM audit_events WHERE resource_id = 'mante' AND actor_kind = 'system'`); n == 0 {
		t.Error("en la auditoría queda como el sistema")
	}
	// La instalación no se queda sin quien la administre.
	if _, err := e.svc.SetDisabledFromServer(ctx, "admin", true); err == nil {
		t.Error("desactivó a la única persona que administra")
	}
	if u, err = e.svc.SetDisabledFromServer(ctx, "mante", false); err != nil || u.DisabledAt.Valid {
		t.Fatalf("reactivar: %v %v", u.DisabledAt, err)
	}
}
