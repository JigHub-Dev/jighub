package community_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// El archivo de créditos nombra la ayuda reconocida y deja de nombrar a quien se quita.
func TestArchivoDeCreditos(t *testing.T) {
	e := newEnv(t)
	p := e.publico(t, "creditos")
	muda, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "muda", DisplayName: "Muda *Gómez*"})
	if err != nil {
		t.Fatal(err)
	}
	file := func() string {
		t.Helper()
		md, err := e.svc.CreditsMarkdown(e.ctx, authz.Anonymous(), p, "org/creditos")
		if err != nil {
			t.Fatal(err)
		}
		return md
	}
	if got := file(); !strings.Contains(got, "Todavía no hay a quién nombrar.") {
		t.Fatalf("vacío: %s", got)
	}
	if _, err := e.svc.AddCredit(e.ctx, authz.ActorOf(e.ana), p, "muda", community.CreditTranslating); err != nil {
		t.Fatal(err)
	}
	if got := file(); !strings.Contains(got, `- Muda \*Gómez\* (@muda): reconocido a mano: traducir`) {
		t.Fatalf("con ayuda: %s", got)
	}
	if _, err := e.svc.RemoveCredit(e.ctx, authz.ActorOf(muda), p, "muda", "", false); err != nil {
		t.Fatal(err)
	}
	if got := file(); strings.Contains(got, "@muda") {
		t.Fatalf("quitada: %s", got)
	}
}
