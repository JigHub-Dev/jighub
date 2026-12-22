package auth_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/store"
)

// Un alta por SSO de una conexión que configuró la administración pide la organización antes de crear la cuenta. Quien tiene la
// organización (SCIM) puede entonces crear la misma cuenta sin quedar esperando a quien a su vez lo espera a él.
func TestAltaSSOPideLaOrganizacionAntesDeCrearLaCuenta(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	admin, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "admin", DisplayName: "Admin"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	conn.CreatedBy = &admin.ID

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	held := a.q.WithTx(tx)
	if _, err := held.LockOrgForQuota(ctx, a.org.ID); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := a.loginSSO(conn, claims("sub-ana", "ana@empresa.test"))
		done <- err
	}()
	for limit := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := a.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks w JOIN pg_locks o ON o.pid = w.pid
			WHERE NOT w.granted AND o.relation = 'organizations'::regclass)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("el alta por SSO terminó sin esperar a la organización: %v", err)
		default:
		}
		if time.Now().After(limit) {
			t.Fatal("el alta por SSO no llegó a pedir la organización")
		}
	}

	// Con el orden mal, esta inserción espera a la del SSO, que espera a esta transacción.
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		t.Fatal(err)
	}
	if _, err := held.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"}); err != nil {
		t.Fatalf("crear la misma cuenta con la organización tomada: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("el alta por SSO: %v", err)
	}
}
