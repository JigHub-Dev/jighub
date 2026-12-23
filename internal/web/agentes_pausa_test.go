package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// La pausa se pone y se quita desde la página del agente; a la de un agente ajeno no se llega.
func TestPausaDeAgenteEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	other, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ajeno", DisplayName: "Ajeno", ResponsibleUserID: &other.ID}); err != nil {
		t.Fatal(err)
	}

	const page = "/ajustes/agentes/robot"
	expect(t, e.cpost(t, page+"/pausa", url.Values{"estado": {"pausar"}, "motivo": {"en bucle"}}), http.StatusSeeOther)
	expect(t, e.get(t, page), 200, "En pausa", "en bucle", "Quitar la pausa")
	expect(t, e.get(t, "/ajustes/agentes"), 200, "en pausa", "Sin usar", "0 credenciales vigentes")
	expect(t, e.cpost(t, page+"/pausa", url.Values{"estado": {"quitar"}}), http.StatusSeeOther)
	expect(t, e.get(t, page), 200, "Poner en pausa")
	if u := mustUser(t, e, "robot"); u.PausedAt.Valid {
		t.Fatal("la pausa sigue puesta")
	}

	if w := e.cpost(t, "/ajustes/agentes/ajeno/pausa", url.Values{"estado": {"pausar"}}); w.Code != http.StatusNotFound {
		t.Fatalf("pausar un agente ajeno: %d", w.Code)
	}
	if u := mustUser(t, e, "ajeno"); u.PausedAt.Valid {
		t.Fatal("se pausó un agente ajeno")
	}
}

// Cortar las credenciales desde la página del agente; las de un agente ajeno no se tocan.
func TestCortarCredencialesDeAgenteEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"}); err != nil {
		t.Fatal(err)
	}
	ana := e.cookie
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	const page = "/ajustes/agentes/robot"
	expect(t, e.cpost(t, page+"/tokens", url.Values{"nombre": {"CI"}, "dias": {"7"}, "permiso": {"project.read"}, "alcance": {"todos"}}), 200, "Token «CI»")
	live := func() int {
		return e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND user_id = $1`, mustUser(t, e, "robot").ID)
	}

	e.cookie = e.loginAs(t, "beto")
	if w := e.cpost(t, page+"/cortar", nil); w.Code != http.StatusNotFound || live() != 1 {
		t.Fatalf("cortar un agente ajeno: %d", w.Code)
	}
	e.cookie = ana
	expect(t, e.get(t, page), 200, "Cortar credenciales")
	expect(t, e.cpost(t, page+"/cortar", nil), http.StatusSeeOther)
	if n := live(); n != 0 {
		t.Fatalf("quedan %d tokens vigentes", n)
	}
	if u := mustUser(t, e, "robot"); u.DisabledAt.Valid || u.PausedAt.Valid {
		t.Fatal("cortar no desactiva ni pausa")
	}
}

// «Pausar todos» desde la lista frena los agentes propios y deja los ajenos.
func TestPausarTodosDesdeLaWeb(t *testing.T) {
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
	for _, h := range []string{"robot", "robot-2"} {
		expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {h}, "nombre": {h}}), http.StatusSeeOther)
	}
	expect(t, e.get(t, "/ajustes/agentes"), 200, "Pausar todos")
	expect(t, e.cpost(t, "/ajustes/agentes/pausar-todos", url.Values{}), http.StatusSeeOther)
	for _, h := range []string{"robot", "robot-2"} {
		if !mustUser(t, e, h).PausedAt.Valid {
			t.Errorf("@%s sigue activo", h)
		}
	}
	if mustUser(t, e, "ajeno").PausedAt.Valid {
		t.Fatal("se pausó un agente ajeno")
	}
}
