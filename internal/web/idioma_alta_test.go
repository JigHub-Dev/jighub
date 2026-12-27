package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/idioma"
)

// navegadorEn hace que todas las peticiones de p anuncien ese Accept-Language.
func navegadorEn(p *puerta, accept string) {
	inner := p.h
	p.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Accept-Language", accept)
		inner.ServeHTTP(w, r)
	})
}

func idiomaGuardado(t *testing.T, p *puerta, handle string) string {
	t.Helper()
	var l string
	if err := p.pl.QueryRow(context.Background(), `SELECT language FROM users WHERE handle = $1`, handle).Scan(&l); err != nil {
		t.Fatal(err)
	}
	return l
}

// El alta por la web guarda el idioma de la petición: el del navegador, o el elegido a mano en él, que manda.
func TestElAltaPorLaWebGuardaElIdioma(t *testing.T) {
	t.Run("dueño", func(t *testing.T) {
		var carpeta string
		p := newPuerta(t, "open", false, false, func(c *config.Config) { carpeta = c.DataDir })
		navegadorEn(p, "en-US,en;q=0.9")
		body, _ := json.Marshal(map[string]string{"handle": "carmen", "codigo": codigoDeAlta(t, carpeta)})
		w := register(t, p, "/registro/inicio", "/registro/fin", json.RawMessage(body))
		if w.Code != 200 || p.jar[auth.CookieName] == nil {
			t.Fatalf("alta: %d %s", w.Code, w.Body.String())
		}
		if l := idiomaGuardado(t, p, "carmen"); l != "en" {
			t.Fatalf("idioma %q", l)
		}
	})
	t.Run("correo, navegador en español", func(t *testing.T) {
		p := newPuerta(t, "open", true, true)
		navegadorEn(p, "es-CO,es;q=0.9,en;q=0.8")
		p.signUp(t, "ana@example.com", "ana")
		if l := idiomaGuardado(t, p, "ana"); l != "es" {
			t.Fatalf("idioma %q", l)
		}
	})
	t.Run("correo, elegido a mano sobre un navegador en inglés", func(t *testing.T) {
		p := newPuerta(t, "open", true, true)
		navegadorEn(p, "en-US")
		p.jar[idioma.Cookie] = &http.Cookie{Name: idioma.Cookie, Value: "es"}
		p.signUp(t, "eva@example.com", "eva")
		if l := idiomaGuardado(t, p, "eva"); l != "es" {
			t.Fatalf("idioma %q", l)
		}
	})
}
