package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// «Qué ha hecho» la abre quien responde por el agente; para otra cuenta el agente no existe.
func TestActividadDeUnAgenteEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if _, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"}); err != nil {
		t.Fatal(err)
	}
	ana := e.cookie
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	const page = "/ajustes/agentes/robot/actividad"
	expect(t, e.get(t, "/ajustes/agentes/robot"), 200, "Qué ha hecho", page)
	expect(t, e.get(t, page+"?dias=30&tipo=cambio"), 200, "Qué ha hecho @robot", "Nada en ese periodo")
	expect(t, e.get(t, page+"?desde=ayer"), 200, "AAAA-MM-DD")

	e.cookie = e.loginAs(t, "beto")
	expect(t, e.get(t, page), http.StatusNotFound)
	e.cookie = ana
}
