package api_test

import (
	"image/color"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
	_ "jighub/internal/claves" // pone el detector de internal/tapado
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/tapado/desdefuera"
)

// Una clave escrita en la prueba (texto, enlace, pie o nombre de una captura) no le llega a quien no es miembro del proyecto.
func TestLaPruebaTapaLasClavesAQuienNoEsMiembro(t *testing.T) {
	f := setup(t)
	ana, bot, base := pedidoAPI(t, f)
	// Lo que pone la web delante de la API (server.go, withActor).
	a, fuera := f.a, desdefuera.De(authz.New(f.q), f.q)
	anon := func() authz.Actor { return authz.Anonymous() } // con sesión o token, la API pone la suya
	f.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.ServeHTTP(w, r.WithContext(authz.WithActor(tapado.ConFuera(r.Context(), fuera), anon)))
	})
	extra, err := f.q.CreateUser(t.Context(), store.CreateUserParams{Handle: "extra", DisplayName: "Extra"})
	if err != nil {
		t.Fatal(err)
	}
	secreto := "ghp_" + "k9Qm2Vx7Tp4Rw8Zs1Nf6Bd3Hj5Lc0Ga2Ye7U"
	name := secreto + ".png"
	entra(t, f, f.pub.ID, 1, 0)
	ruta := base + "/auto-requests/1/proof"
	dejar(t, f, base+"/auto-requests/1/files", bot, captura(t, name, color.RGBA{R: 255, A: 255}))
	if code, obj, _ := f.send("POST", ruta, bot, `{"what":"usa `+secreto+`","try_url":"https://prueba.example.com/?t=`+secreto+`",`+
		`"shots":[{"caption":"con `+secreto+`","after":"`+name+`"}]}`); code != 200 {
		t.Fatalf("probar: %d %v", code, obj)
	}
	if got := comoJSON(prueba(t, f, ruta, ana)); !strings.Contains(got, secreto) {
		t.Fatalf("a quien es miembro le llega como se escribió: %s", got)
	}
	for who, token := range map[string]string{"sin entrar": "", "quien no es miembro": f.token(t, extra, extra, authz.ProjectRead)} {
		if got := comoJSON(prueba(t, f, ruta, token)); strings.Contains(got, "ghp_") || !strings.Contains(got, `"what"`) {
			t.Errorf("%s: %s", who, got)
		}
	}
}
