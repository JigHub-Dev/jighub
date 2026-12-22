package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// La ficha de un cambio enlaza a una cuenta solo con prueba, y el vínculo de un nombre de jig se pone y se quita en Ajustes.
func TestChangeAuthorAndAuthorshipSettings(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana, dueña
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	const link = `<a href="/u/ana"><span class="agente">`

	// En el jigd falso, @2 lo declara «ana»: que haya una cuenta con ese nombre no lo hace suyo.
	b := expect(t, e.get(t, "/equipo/jig/cambio/2"), 200, "sin cuenta")
	if strings.Contains(b, link) {
		t.Fatal("un nombre declarado por jig no se enlaza con la cuenta que se llama igual")
	}

	expect(t, e.get(t, "/ajustes/autoria"), 200, "Autoría", "No hay ningún nombre vinculado", "No tienes ningún correo verificado", `action="/ajustes/autoria/nombres"`)
	form := url.Values{"organizacion": {org.ID.String()}, "cuenta": {ana.ID.String()}, "nombre": {"ana"}}
	if w := e.postForm(t, "/ajustes/autoria/nombres", form); w.Code != 303 {
		t.Fatalf("vincular: %d %s", w.Code, body(w))
	}
	expect(t, e.get(t, "/ajustes/autoria"), 200, `name="nombre" value="ana"`, "Quitar marcados")
	if w := e.postForm(t, "/ajustes/autoria/nombres/quitar", url.Values{"organizacion": {org.ID.String()}, "nombre": {"ana"}}); w.Code != 303 {
		t.Fatalf("quitar: %d %s", w.Code, body(w))
	}
	expect(t, e.get(t, "/ajustes/autoria"), 200, "No hay ningún nombre vinculado")

	// Lo que jighub registró sí se enlaza.
	if err := autoria.Registrar(ctx, e.q, p.ID, 2, ana.ID, ana.ID); err != nil {
		t.Fatal(err)
	}
	b = expect(t, e.get(t, "/equipo/jig/cambio/2"), 200, link)
	if strings.Contains(b, "sin cuenta") {
		t.Fatal("con la cuenta enlazada no se dice «sin cuenta»")
	}
}
