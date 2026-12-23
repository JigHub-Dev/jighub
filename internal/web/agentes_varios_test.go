package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// Copiar de un agente a los demás se ve antes de aplicarse; a uno ajeno no llega aunque se le nombre.
func TestConfigurarVariosAgentes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	other, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ajeno", DisplayName: "Ajeno", ResponsibleUserID: &other.ID}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"modelo", "copia-a", "copia-b"} {
		expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {h}, "nombre": {h}}), http.StatusSeeOther)
	}
	expect(t, e.cpost(t, "/ajustes/agentes/modelo/topes", url.Values{"por_hora": {"3"}}), http.StatusSeeOther)

	const page = "/ajustes/agentes-varios"
	expect(t, e.get(t, page), http.StatusOK, "@copia-a", "Ver qué cambiaría")
	limited := func(h string) int {
		return e.cuenta(t, `SELECT count(*) FROM agent_limits WHERE agent_id = $1 AND per_hour = 3`, mustUser(t, e, h).ID)
	}
	form := url.Values{"accion": {"copiar-ver"}, "agente": {"copia-a", "copia-b", "ajeno"}, "modelo": {"modelo"}, "copiar_topes": {"1"}}
	expect(t, e.cpost(t, page, form), http.StatusOK, "Lo que cambiaría", "sin topes → 3 cambios por hora")
	if n := limited("copia-a"); n != 0 {
		t.Fatal("la vista previa cambió algo")
	}
	form.Set("accion", "copiar")
	expect(t, e.cpost(t, page, form), http.StatusOK, "Lo que se hizo")
	if limited("copia-a") != 1 || limited("copia-b") != 1 || limited("ajeno") != 0 {
		t.Fatalf("topes: a=%d b=%d ajeno=%d", limited("copia-a"), limited("copia-b"), limited("ajeno"))
	}

	// Cortar pide marcar la casilla.
	expect(t, e.cpost(t, "/ajustes/agentes/copia-a/tokens", url.Values{"nombre": {"CI"}, "dias": {"7"}, "permiso": {"project.read"}, "alcance": {"todos"}}), http.StatusOK)
	live := func() int {
		return e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND user_id = $1`, mustUser(t, e, "copia-a").ID)
	}
	expect(t, e.cpost(t, page, url.Values{"accion": {"cortar"}, "todos": {"1"}}), http.StatusUnprocessableEntity)
	if live() != 1 {
		t.Fatal("cortó sin confirmación")
	}
	expect(t, e.cpost(t, page, url.Values{"accion": {"rotar"}, "agente": {"copia-a"}, "vencen": {"14"}}), http.StatusOK, "jh_agt_", "1 token nuevo")
	if live() != 2 {
		t.Fatalf("tras renovar, %d tokens", live())
	}
	expect(t, e.cpost(t, page, url.Values{"accion": {"cortar"}, "todos": {"1"}, "confirmo": {"1"}}), http.StatusOK, "Credenciales cortadas")
	if live() != 0 {
		t.Fatal("quedan tokens vigentes")
	}
}
