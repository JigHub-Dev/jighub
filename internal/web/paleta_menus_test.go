package web_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"jighub/internal/store"
)

// menus son las direcciones que ⌘K ofrece al abrirlo, además de las de la cabecera.
func menus(t *testing.T, e *env, en, at string) []string {
	t.Helper()
	w := e.get(t, "/paleta?solo=menus&en="+en+"&aqui="+at)
	var out struct {
		D []struct {
			H string `json:"h"`
		} `json:"d"`
	}
	if err := json.Unmarshal([]byte(body(w)), &out); err != nil || w.Code != 200 {
		t.Fatalf("menús de ⌘K: %d %v", w.Code, err)
	}
	var hrefs []string
	for _, d := range out.D {
		hrefs = append(hrefs, d.H)
	}
	return hrefs
}

// Las acciones y los ajustes del buscador salen solo a quien puede abrirlos.
func TestPaletaMenusSoloLoQuePuede(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	seedPaleta(t, e)
	outsider, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	stranger := &env{h: e.h, q: e.q, pl: e.pl}
	stranger.sessionFor(t, outsider.ID)
	anon := &env{h: e.h, q: e.q}

	const oculto, vitrina = "qx-oculta/qx-secreto", "equipo/qx-vitrina"
	if got := menus(t, anon, vitrina, "/"+vitrina+"/"); len(got) != 0 {
		t.Errorf("sin sesión: %v", got)
	}
	owner := menus(t, e, vitrina, "/"+vitrina+"/")
	for _, h := range []string{"/" + vitrina + "/issues/nuevo", "/" + vitrina + "/ajustes", "/orgs/equipo/webhooks", "/ajustes/tokens", "/propuestas",
		"/" + vitrina + "/ajustes/avanzado#bor-t", "/" + vitrina + "/ajustes/acceso#vis-t", "/orgs/equipo/borrar#bo-t", "/ajustes/tokens#nuevo-t"} {
		if !slices.Contains(owner, h) {
			t.Errorf("a la dueña le falta %s: %v", h, owner)
		}
	}
	for _, en := range []string{oculto, vitrina} {
		got := menus(t, stranger, en, "/orgs/qx-oculta/miembros")
		for _, h := range []string{"/" + vitrina + "/ajustes", "/orgs/equipo/webhooks", "/orgs/qx-oculta/proyectos", "/" + oculto + "/issues/nuevo", "/" + oculto + "/ajustes",
			"/" + vitrina + "/ajustes/avanzado#bor-t", "/" + vitrina + "/ajustes/acceso#vis-t", "/orgs/equipo/borrar#bo-t", "/" + oculto + "/ajustes/avanzado#bor-t"} {
			if slices.Contains(got, h) {
				t.Errorf("en=%s: a quien no puede se le ofrece %s", en, h)
			}
		}
		if !slices.Contains(got, "/ajustes/tokens") {
			t.Errorf("en=%s: falta lo de su cuenta: %v", en, got)
		}
	}
}
