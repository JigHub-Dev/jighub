package notify_test

import (
	"strings"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Un enlace de recuperación emitido desde el servidor avisa a la cuenta que abre, y solo a ella.
func TestEnlaceDeRecuperacionAvisaASuCuenta(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	ana, email := users[1], "ana@ejemplo.test"
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	// Sin actor: lo escribe la línea de comandos.
	if err := audit.Write(ctx, q, audit.Event{Action: audit.RecoveryLinkCreated, ResourceKind: "user", ResourceID: ana.Handle}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(q, notify.OrgDirectory{Q: q}, nil)
	if n, err := hub.PublishSecurity(ctx); err != nil || n != 1 {
		t.Fatalf("avisos: %d (%v)", n, err)
	}
	var to []string
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test"}, Transport: func(addr, _, body, _, _ string) error {
		to = append(to, addr)
		if !strings.Contains(body, "enlace de un solo uso") || strings.Contains(body, "/recuperar?t=") {
			t.Errorf("correo: %s", body)
		}
		return nil
	}}
	if n, err := m.Flush(ctx); err != nil || n != 1 || len(to) != 1 || to[0] != email {
		t.Fatalf("correos: %d %v (%v)", n, to, err)
	}
}
