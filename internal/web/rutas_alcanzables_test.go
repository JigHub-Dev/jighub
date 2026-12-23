package web_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"jighub/internal/store"
)

// El resumen de la organización se pide por el manejador entero: con el mux suelto pasaba y en el servidor daba 404 a todos.
func TestResumenDeOrganizacionWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const path = "/orgs/equipo/resumen"
	expect(t, e.get(t, path), http.StatusOK, "Resumen de Equipo")
	expect(t, e.anon(t, path), http.StatusOK, "Resumen de Equipo") // la organización es pública

	e.sql(t, `UPDATE organizations SET private = true WHERE slug = 'equipo'`)
	e.sql(t, `UPDATE projects SET visibility = 'private'`)
	expect(t, e.get(t, path), http.StatusOK, "Resumen de Equipo")
	expect(t, e.anon(t, path), http.StatusNotFound)

	bea, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, bea.ID) // con cuenta, pero sin nada en la organización
	expect(t, e.get(t, path), http.StatusNotFound)
}

// Una ruta registrada en el mux que no es el suyo no la recibe nadie. Se miran todos los patrones de todas las pantallas.
func TestTodaRutaLlegaASuMux(t *testing.T) {
	check := func(t *testing.T, e *env) {
		unreachable, total := e.srv.UnreachableRoutesForTest()
		if total < 500 {
			t.Fatalf("solo se leyeron %d rutas: cambió http.ServeMux por dentro", total)
		}
		for _, route := range unreachable {
			t.Errorf("registrada donde no le llega ninguna petición (ver muxFor en server.go): %s", route)
		}
	}
	t.Run("propia", func(t *testing.T) { check(t, newEnv(t)) })
	t.Run("nube", func(t *testing.T) { check(t, newCloudEnv(t)) })
}

// Todo enlace a una pantalla de organización, en una plantilla o en la ayuda, tiene que tener quien lo atienda.
func TestLosEnlacesDeOrganizacionExisten(t *testing.T) {
	e := newEnv(t)
	sources := map[string]*regexp.Regexp{
		"vistas/*/*.templ": regexp.MustCompile(`(?:Href:\s*|templ\.SafeURL\()"/orgs/"\s*\+\s*[\w.]+\s*\+\s*"(/[a-z][a-z/-]*[a-z])(?:\?[^"]*"|"\s*[,)}])`),
		"ayuda/*.md":       regexp.MustCompile("(?:`|\\]\\()/orgs/\\{[^}/]+\\}((?:/[a-z][a-z-]*)+)[`?#)]"),
	}
	for glob, link := range sources {
		files, err := filepath.Glob(glob)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, file := range files {
			if file == "ayuda/api.md" { // sus rutas van sin el /api/v1 delante
				continue
			}
			text, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range link.FindAllSubmatch(text, -1) {
				found++
				if !e.srv.HasPageForTest("/orgs/equipo" + string(m[1])) {
					t.Errorf("%s enlaza /orgs/{org}%s y ninguna pantalla lo atiende", file, m[1])
				}
			}
		}
		if found == 0 {
			t.Errorf("%s: no se encontró ningún enlace; revisa la expresión", glob)
		}
	}
}
