package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestSeguirTema(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana
	e.postForm(t, "/temas/seguir", url.Values{"tema": {"agentes"}})
	expect(t, e.get(t, "/u/ana?pestana=siguiendo"), 200, "Temas que sigues", "agentes")
	beto, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)
	if body := e.get(t, "/u/ana?pestana=siguiendo").Body.String(); strings.Contains(body, "Temas que sigues") {
		t.Fatal("los temas que sigue una cuenta no los ve otra")
	}
}

func TestFeedDeUnTema(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET topics = '{agentes}', visibility = 'public', listed = true WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/temas.atom?tema=agentes"), 200, "<feed", "equipo/jig")
	expect(t, e.get(t, "/temas.atom?tema=nada"), 200, "<feed")
	expect(t, e.get(t, "/temas.atom"), 404)
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET visibility = 'private'`); err != nil {
		t.Fatal(err)
	}
	if body := e.get(t, "/temas.atom?tema=agentes").Body.String(); strings.Contains(body, "equipo/jig") {
		t.Fatal("un proyecto privado no sale en el feed")
	}
}

// Un tema que no vale no ofrece seguirlo, y enviarlo dice por qué en vez de «es un fallo nuestro».
func TestSeguirTemaQueNoVale(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if b := e.get(t, "/?tema=no+existe").Body.String(); strings.Contains(b, `action="/temas/seguir"`) {
		t.Error("ofrece seguir un tema que no vale")
	}
	w := e.postForm(t, "/temas/seguir", url.Values{"tema": {"no existe"}})
	expect(t, e.getAfter(t, "/u/ana?pestana=siguiendo", w), 200, "Ese tema no vale") // el aviso se pinta con mayúscula
}
