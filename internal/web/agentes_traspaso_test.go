package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Ana pasa un agente a Beto: no cambia nada hasta que él acepta, una tercera persona no lo ve ni lo toca, y al aceptar
// caducan las credenciales que tenía.
func TestPasarUnAgenteAOtraPersona(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	for _, handle := range []string{"beto", "carla"} {
		if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle}); err != nil {
			t.Fatal(err)
		}
	}
	ana := e.cookie
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	expect(t, e.cpost(t, "/ajustes/agentes/robot/tokens", url.Values{"nombre": {"CI"}, "dias": {"7"}, "permiso": {"project.read"}, "alcance": {"todos"}}), 200, "Token «CI»")

	const page = "/ajustes/agentes/robot"
	expect(t, e.cpost(t, page+"/traspaso", url.Values{"persona": {"beto"}}), http.StatusSeeOther)
	expect(t, e.get(t, page), 200, "Se lo pediste a", "@beto", "Anular la petición")
	pending := func() string {
		var id string
		if err := e.pl.QueryRow(ctx, `SELECT id::text FROM agent_transfers WHERE outcome = ''`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := pending()
	owner := func(want string) {
		t.Helper()
		agent := mustUser(t, e, "robot")
		if agent.ResponsibleUserID == nil || *agent.ResponsibleUserID != mustUser(t, e, want).ID {
			t.Fatalf("debería responder @%s", want)
		}
	}
	owner("ana")

	// Carla ni la ve ni la contesta, y el agente de Ana no es suyo.
	e.cookie = e.loginAs(t, "carla")
	if b := body(e.get(t, "/ajustes/agentes")); strings.Contains(b, "Agentes que te quieren pasar") {
		t.Fatal("una tercera persona ve la petición")
	}
	e.cpost(t, "/ajustes/traspasos-agentes/"+id+"/aceptar", nil)
	e.cpost(t, "/ajustes/traspasos-agentes/"+id+"/rechazar", nil)
	for _, form := range []url.Values{{"persona": {"carla"}}, {"estado": {"anular"}}} {
		if w := e.cpost(t, page+"/traspaso", form); w.Code != http.StatusNotFound {
			t.Fatalf("tocar el traspaso de un agente ajeno: %d", w.Code)
		}
	}
	owner("ana")
	if pending() != id {
		t.Fatal("la petición cambió")
	}

	// Sin confirmar quién es, Beto no acepta. A una cuenta sin ninguna forma de confirmar no se le pide nada: se le da una.
	e.sql(t, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) SELECT '\x08', id, 'llave', '{}' FROM users WHERE handle = 'beto'`)
	e.cookie = e.sesionSinConfirmar(t, "beto")
	expect(t, e.cpost(t, "/ajustes/traspasos-agentes/"+id+"/aceptar", nil), 200, pideConfirmar)
	owner("ana")

	e.cookie = e.loginAs(t, "beto")
	expect(t, e.get(t, "/ajustes/agentes"), 200, "Agentes que te quieren pasar", "@robot", "@ana")
	if n := e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND user_id = $1`, mustUser(t, e, "robot").ID); n != 1 {
		t.Fatalf("antes de aceptar el token sigue vigente: %d", n)
	}
	expect(t, e.cpost(t, "/ajustes/traspasos-agentes/"+id+"/aceptar", nil), http.StatusSeeOther)
	owner("beto")
	if n := e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND user_id = $1`, mustUser(t, e, "robot").ID); n != 0 {
		t.Fatalf("quedan %d tokens vigentes del agente", n)
	}
	expect(t, e.get(t, page), 200, "Pasar a otra persona")

	// Quien respondía antes ya no llega a él.
	e.cookie = ana
	if w := e.get(t, page); w.Code != http.StatusNotFound {
		t.Fatalf("la anterior responsable todavía ve el agente: %d", w.Code)
	}
}
