package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"jighub/internal/store"
)

// La dirección de la tarjeta cambia con lo que se dibuja y con el idioma, y la de antes sigue contestando: Discord y X guardan
// la imagen por su dirección y sin eso enseñan para siempre la vieja.
func TestTarjetaDireccionConVersion(t *testing.T) {
	e, jig, _ := seoEnv(t)
	setVis(t, e, jig, "public")
	image := regexp.MustCompile(`property="og:image" content="http://localhost:8080(/equipo/jig/tarjeta\.png\?v=[0-9a-f]{24})"`)
	page := func(lang string) (string, string) {
		t.Helper()
		e.srv.ClearCacheForTest()
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/", nil)
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		b := expect(t, w, http.StatusOK, `property="og:description" content="Control de versiones para agentes"`)
		m := image.FindStringSubmatch(b)
		if m == nil {
			t.Fatalf("la imagen no lleva versión (%s)", lang)
		}
		return m[1], b
	}
	es, _ := page("es")
	en, b := page("en")
	if es == en {
		t.Error("el idioma entra en la versión")
	}
	if !regexp.MustCompile(`property="og:image:alt" content="Card for equipo/jig"`).MatchString(b) {
		t.Error("en inglés, el texto de la imagen en inglés")
	}
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "estrella", DisplayName: "Estrella"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO stars (user_id, project_id) VALUES ($1, $2)`, u.ID, jig.ID)
	if after, _ := page("en"); after == en {
		t.Error("con otra estrella la dirección es otra")
	}
	anon := &env{h: e.h, q: e.q}
	isPNG(t, anon.get(t, en))
	isPNG(t, anon.get(t, "/equipo/jig/tarjeta.png"))
}
