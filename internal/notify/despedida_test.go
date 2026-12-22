package notify_test

import (
	"errors"
	"testing"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// El aviso de cuenta borrada se reintenta hasta que sale, sin saludo ni enlace, y entonces se olvida su dirección.
func TestAvisoDeCuentaBorradaSeReintenta(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	if err := q.InsertSecurityMail(ctx, store.InsertSecurityMailParams{UserID: users[0].ID, Address: "se-fue@ejemplo.test",
		Subject: "se borró tu cuenta", Body: "La cuenta se borró.\n", Href: notify.FarewellHref}); err != nil {
		t.Fatal(err)
	}
	falla := true
	var got []string
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "j@ejemplo.test", BaseURL: "https://hub.example"},
		Transport: func(to, _, body, _, _ string) error {
			if falla {
				return errors.New("sin red")
			}
			got = append(got, to+"|"+body)
			return nil
		}}
	if _, err := m.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if pending, err := q.ListPendingSecurityMails(ctx, 10); err != nil || len(pending) != 1 {
		t.Fatalf("queda pendiente: %d %v", len(pending), err)
	}
	falla = false
	for range 2 {
		if _, err := m.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 1 || got[0] != "se-fue@ejemplo.test|La cuenta se borró.\n" {
		t.Fatalf("una vez y tal cual: %q", got)
	}
	if pending, err := q.ListPendingSecurityMails(ctx, 10); err != nil || len(pending) != 0 {
		t.Fatalf("ya no está pendiente: %d %v", len(pending), err)
	}
}
