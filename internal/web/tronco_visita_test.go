package web_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/store"
)

// La primera visita no tiene con qué comparar; lo que entra después sale en una línea, y filtrar no lo apunta.
func TestNovedadesDelTroncoEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, "primera visita", body(e.get(t, "/equipo/jig/tronco")), "Desde tu última visita")
	landAt(t, e, p, 9001, "robot", "", "migrar", -time.Minute) // landed_at posterior a la visita
	expect(t, e.get(t, "/equipo/jig/tronco"), 200, "Desde tu última visita", "1 cambio de", "/equipo/jig/comparar/@9000..@9001")
	mustNotContain(t, "filtrado", body(e.get(t, "/equipo/jig/tronco?agente=robot")), "Desde tu última visita")
}
