package notify_test

import (
	"strings"
	"testing"

	"jighub/internal/notify"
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
