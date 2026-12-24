package web_test

import (
	"context"
	"net/http"
	"testing"
)

// «Primeros pasos» de un proyecto público no enlaza Ajustes → Acceso a quien no puede abrir esa pantalla.
func TestPrimerosPasosSinEnlaceAAccesoParaQuienNoPuede(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET visibility='public', listed=true WHERE slug='jig'`); err != nil {
		t.Fatal(err)
	}
	const page, access = "/equipo/jig/primeros-pasos", "/equipo/jig/ajustes/acceso"
	const link, ask = `href="` + access + `"`, "pide a quien es dueño del proyecto que le dé acceso"
	owner := expect(t, e.get(t, page), http.StatusOK, "Para tus agentes", link)
	notContain(t, "primeros pasos de la dueña", owner, ask)

	e.sessionFor(t, e.addUser(t, "luis", "", false).ID)
	outsider := expect(t, e.get(t, page), http.StatusOK, "Para tus agentes", ask, `href="/ajustes/agentes"`, `href="/ajustes/tokens"`)
	notContain(t, "primeros pasos de una cuenta ajena", outsider, link)
	expect(t, e.get(t, access), http.StatusForbidden)

	anon := &env{h: e.h, q: e.q}
	notContain(t, "primeros pasos sin cuenta", expect(t, anon.get(t, page), http.StatusOK), link, "Para tus agentes")
}
