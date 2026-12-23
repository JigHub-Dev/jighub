package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Las pantallas y formularios de Código que entraron después de permisos_codigo_noche_test.go (qué cambió debajo, resumen de
// una propuesta desde una versión, mover, duplicar y permiso de ejecución, comentar un archivo entero): con un proyecto que
// no se puede leer responden como con uno que no existe, y nada de lo suyo sale.
func TestPermisosDeCodigoTardioWebEnTabla(t *testing.T) {
	e := newCodeEnv(t)
	privadoConOtro(t, e)
	if _, err := e.q.CreateOrg(context.Background(), store.CreateOrgParams{Slug: "ajena", Name: "Ajena"}); err != nil {
		t.Fatal(err)
	}
	stranger, _ := e.account(t, "fuera", "ajena", "owner")
	bea, _ := e.conRol(t, "bea", "otro", "maintainer")
	anon := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	blind := []struct {
		who string
		env *env
	}{{"sin sesión", anon}, {"de otra organización", stranger}, {"con acceso a otro proyecto", bea}}

	pages := []string{
		"/debajo?desde=1&ruta=a.go:1-2",
		"/debajo?desde=99999", // «todavía no existe» diría cuál es la punta
		"/debajo?propuesta=1",
		"/propuestas/1/debajo",
		"/propuestas/1/debajo?corto=1",
		"/propuestas/1/resumen.json?desde=1",
		"/mover/a.go",
		"/duplicar/a.go",
		"/permiso/a.go",
		"/eliminar/a.go",
		"/nueva-carpeta/",
	}
	forms := []string{"/mover", "/duplicar", "/permiso", "/eliminar", "/cambio/2/comentarios", "/propuestas/1/comentarios", "/propuestas/1/veredicto"}
	for _, who := range blind {
		check := func(p string, post bool) {
			t.Helper()
			send := func(to string) (int, string, string) {
				if post {
					form := url.Values{"orig": {"a.go"}, "ruta": {"a.go"}, "dest": {"copia.go"}, "base": {"2"}, "path": {"a.go"}, "body": {"x"}}
					w := who.env.postForm(t, to, form)
					return w.Code, w.Header().Get("Location"), w.Body.String()
				}
				w := who.env.get(t, to)
				return w.Code, w.Header().Get("Location"), w.Body.String()
			}
			path := "/equipo/jig" + p
			code, loc, body := send(path)
			gcode, gloc, _ := send("/equipo/noexiste" + p)
			gloc = strings.ReplaceAll(gloc, "noexiste", "jig")
			if code != gcode || loc != gloc {
				t.Errorf("%s: %s se distingue de lo que no existe: %d %q / %d %q", who.who, path, code, loc, gcode, gloc)
			}
			if code != http.StatusNotFound && code != http.StatusFound && code != http.StatusSeeOther {
				t.Errorf("%s: %s: %d", who.who, path, code)
			}
			for _, s := range []string{"func A", "func B", "A llama a x", "luis"} {
				if strings.Contains(body, s) {
					t.Errorf("%s: %s enseña %q", who.who, path, s)
				}
			}
		}
		for _, p := range pages {
			check(p, false)
		}
		for _, p := range forms {
			check(p, true)
		}
	}
	// El control: quien sí llega no recibe «no existe».
	for _, p := range []string{"/debajo?desde=1&ruta=a.go:1-2", "/mover/a.go", "/duplicar/a.go", "/permiso/a.go"} {
		if w := e.get(t, "/equipo/jig"+p); w.Code == http.StatusNotFound {
			t.Errorf("control: %s: %d", p, w.Code)
		}
	}
}
