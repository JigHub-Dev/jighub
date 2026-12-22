package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/config"
	"jighub/internal/store"
)

// El formulario de alta contesta 429 con Retry-After cuando se gastó el tope de agentes del día.
func TestAltaDeAgenteSobreElTopeDelDia(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.AgentsPerDay = 1 })
	beto, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	w := e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot-2"}, "nombre": {"Robot 2"}})
	expect(t, w, http.StatusTooManyRequests, "1 altas de agentes en 24 horas")
	if w.Header().Get("Retry-After") == "" {
		t.Error("falta Retry-After")
	}
}
