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
