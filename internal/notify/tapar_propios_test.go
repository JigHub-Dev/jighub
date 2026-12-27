package notify_test

import (
	"strings"
	"testing"

	"jighub/internal/notify"
	"jighub/internal/store"
)

func TestElCorreoNoLlevaSecretosDeJighub(t *testing.T) {
	secreto := "jh_agt_" + strings.Repeat("Ab3", 14)
	var salio string
	m := &notify.Mailer{Cfg: notify.MailConfig{Addr: "smtp.invalid:25", From: "jighub@example.com"},
		Transport: func(_, subject, body, _, _ string) error { salio = subject + "\n" + body; return nil }}
	if err := m.DeliverWithoutDatabase("ana@example.com", "asunto "+secreto, "cuerpo\n"+secreto); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(salio, secreto) || !strings.Contains(salio, "jh_agt_••••••") {
		t.Errorf("salió %q", salio)
	}
}

func TestElCorreoDeSeguridadSigueLaMismaRegla(t *testing.T) {
	pool, ctx, q, _, _, users := setupPool(t)
	secreto, email := "jh_agt_"+strings.Repeat("Ab3", 14), "ana@ejemplo.test"
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: users[1].ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO notifications (user_id, kind, urgency, subject, title, body, detail)
		VALUES ($1, 'seguridad', 'inmediata', 's', $2, $3, jsonb_build_object('at', now()))`, users[1].ID, "Passkey "+secreto, "Nombre: "+secreto); err != nil {
		t.Fatal(err)
	}
	var salio string
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub@example.com", BaseURL: "https://hub.test"},
		Transport: func(_, subject, body, _, _ string) error { salio += subject + "\n" + body; return nil }}
	if n, err := m.Flush(ctx); err != nil || n != 1 {
		t.Fatalf("correos: %d (%v)", n, err)
	}
	if strings.Contains(salio, secreto) || !strings.Contains(salio, "jh_agt_••••••") {
		t.Errorf("salió %q", salio)
	}
}
