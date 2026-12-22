package twofactor_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/twofactor"
)

// Mandar los códigos a la vez no da más intentos que mandarlos de uno en uno. El pool de las pruebas es pequeño, como el del
// servidor: la ráfaga se encola en él.
func TestUnaRafagaNoSaltaElBloqueo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	enr, codes := e.enable(t)
	good := e.code(t, enr, 0)

	const burst = 200
	var (
		wg             sync.WaitGroup
		once           sync.Once
		start, blocked = make(chan struct{}), make(chan struct{})
		results        = make(chan error, burst)
	)
	for i := range burst {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			wrong := fmt.Sprintf("%06d", i)
			for _, near := range []int64{-1, 0, 1} {
				if wrong == e.code(t, enr, near) {
					wrong = "999999"
				}
			}
			_, err := e.svc.Verify(ctx, e.user, wrong, "203.0.113.9")
			var locked *twofactor.LockedError
			if errors.As(err, &locked) {
				once.Do(func() { close(blocked) })
			}
			results <- err
		}()
	}
	close(start)
	select {
	case <-blocked:
	case <-time.After(30 * time.Second):
		t.Fatal("la ráfaga no llegó a bloquear")
	}
	// En plena ráfaga, ya bloqueada: ni el código bueno de la app ni uno de recuperación entran ni levantan el bloqueo.
	var locked *twofactor.LockedError
	for _, code := range []string{good, codes[0]} {
		if _, err := e.svc.Verify(ctx, e.user, code, "203.0.113.9"); !errors.As(err, &locked) {
			t.Fatalf("un código correcto entró con la cuenta bloqueada: %v", err)
		}
	}
	wg.Wait()
	close(results)

	invalid, refused := 0, 0
	for err := range results {
		switch {
		case errors.As(err, &locked):
			refused++
		case errors.Is(err, twofactor.ErrInvalidCode):
			invalid++
		default:
			t.Fatalf("resultado inesperado: %v", err)
		}
	}
	if invalid != twofactor.MaxAttempts-1 || refused != burst-invalid {
		t.Fatalf("sin bloqueo pasaron %d y con bloqueo %d", invalid, refused)
	}
	rows, err := e.q.ListAuditForActor(ctx, store.ListAuditForActorParams{ActorID: &e.user.ID, ID: 1 << 62, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	evaluated, locks := 0, 0
	for _, r := range rows {
		switch r.Action {
		case audit.TOTPFailed: // una línea por código que se comparó
			evaluated++
		case audit.TOTPLocked:
			locks++
			if r.Result != audit.OK {
				t.Fatalf("el bloqueo debe poder avisarse: %q", r.Result)
			}
		}
	}
	if evaluated != twofactor.MaxAttempts || locks != 1 {
		t.Fatalf("códigos comparados: %d, bloqueos: %d", evaluated, locks)
	}
	if st, _ := e.svc.Status(ctx, e.user.ID); st.RecoveryLeft != twofactor.RecoveryCodes {
		t.Fatalf("con la cuenta bloqueada no se gasta ningún código de recuperación: %d", st.RecoveryLeft)
	}
	if _, err := e.svc.Verify(ctx, e.user, good, "203.0.113.9"); !errors.As(err, &locked) {
		t.Fatalf("la ráfaga no puede haber levantado el bloqueo: %v", err)
	}
}
