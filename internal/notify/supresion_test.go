package notify_test

import (
	"fmt"
	"testing"

	"jighub/internal/notify"
)

// Una dirección que rebota para siempre deja de recibir todo menos los códigos de acceso.
func TestLaDireccionRechazadaSoloRecibeCodigos(t *testing.T) {
	ctx, q, _, _, _ := setup(t)
	sent := 0
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "j@ejemplo.test"},
		Transport: func(string, string, string, string, string) error {
			sent++
			if sent == 1 {
				return fmt.Errorf("%w: 550", notify.ErrRechazada)
			}
			return nil
		}}
	for i := range 2 {
		if err := m.Deliver(ctx, notify.ClassSecurity, "Ana@ejemplo.test", "a", "b"); !notify.Definitivo(err) {
			t.Fatalf("intento %d: %v", i, err)
		}
	}
	if sent != 1 {
		t.Fatalf("se volvió a intentar: %d", sent)
	}
	if err := m.Deliver(ctx, notify.ClassCode, "ana@ejemplo.test", "a", "b"); err != nil || sent != 2 {
		t.Fatalf("el código de acceso sale siempre: %v (%d)", err, sent)
	}
	// Aceptado el código, la dirección deja de estar suprimida.
	if err := m.Deliver(ctx, notify.ClassSecurity, "ana@ejemplo.test", "a", "b"); err != nil || sent != 3 {
		t.Fatalf("sigue suprimida: %v (%d)", err, sent)
	}
}
