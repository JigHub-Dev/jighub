package web_test

// Ataque: lo que se decide mirando la dirección decodificada se esquiva con un %2F dentro del último parámetro.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/config"
)

const fraseArchivado = "Este proyecto está archivado"

func TestArchivadoNoSeAbreConLaDireccion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco") // registra el proyecto
	if _, err := e.pl.Exec(context.Background(), `UPDATE projects SET archived_at = now() WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	const base = "/equipo/jig"

	for _, p := range []string{
		"/claves/a%2Festrella",
		"/claves/a%2Fobservar",
		"/claves/a%2Fajustes%2Fborrar",
		"/claves/a%2Fajustes%2Farchivar",
		"/claves/a%2Fissues%2Fexportar",
		"/claves/a%2Ftareas%2Fejecuciones%2F1%2Fborrar",
		"/claves/a%2Fdejar",
		"/ajustes/discusiones/a%2Festrella",
		"/ajustes/discusiones/estrella", // una categoría que se llama así, sin %2F
		"/ajustes/discusiones/observar",
		"/ajustes/automatizaciones/1/a%2Fobservar",
		"/etiquetas",
	} {
		if w := e.cpost(t, base+p, url.Values{}); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), fraseArchivado) {
			t.Errorf("POST %s en un archivado: %d, se esperaba el 403 de archivado", p, w.Code)
		}
	}

	// Lo permitido de verdad sigue entrando. Reabrir y borrar van al final porque cambian el proyecto.
	const run = "/tareas/ejecuciones/00000000-0000-0000-0000-000000000000"
	for _, c := range []struct {
		path string
		form url.Values
	}{
		{"/estrella", url.Values{}},
		{"/observar", url.Values{"nivel": {"todo"}}},
		{"/issues/exportar", url.Values{}},
		{run + "/cancelar", url.Values{}},
		{run + "/borrar", url.Values{}},
		{"/ajustes/espacio/liberar", url.Values{}},
		{"/dejar", url.Values{}},
		{"/ajustes/archivar", url.Values{"accion": {"reabrir"}}},
		{"/ajustes/borrar", url.Values{"confirmar": {"otro"}}},
	} {
		if w := e.cpost(t, base+c.path, c.form); strings.Contains(w.Body.String(), fraseArchivado) || w.Code == http.StatusMethodNotAllowed {
			t.Errorf("POST %s en un archivado: %d, es de las permitidas", c.path, w.Code)
		}
	}
}

// Convertir un borrador del tablero abre un issue: la ruta no es del proyecto, así que la frena el propio tablero.
func TestArchivadoNoSeAbrePorElTablero(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	e.cpost(t, "/equipo/tableros", url.Values{"titulo": {"Plan"}, "visibilidad": {"internal"}})
	e.cpost(t, "/equipo/tableros/1/items", url.Values{"borrador": {"Pendiente"}})
	var item string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM board_items`).Scan(&item); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(context.Background(), `UPDATE projects SET archived_at = now() WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/equipo/tableros/1/items/"+item+"/convertir", url.Values{"proyecto": {"jig"}})
	var n int
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM issues`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("se abrieron %d issues en un proyecto archivado", n)
	}
}

// El tope del cuerpo se elige por la ruta: un parámetro con %2F no da el de propuestas, adjuntos o portada a otra cosa.
func TestTopeDelCuerpoNoSeAgrandaConLaDireccion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	big := url.Values{"x": {strings.Repeat("a", 300<<10)}}
	for _, p := range []string{
		"/equipo/jig/ajustes/discusiones/a%2Fpropuestas",
		"/equipo/jig/ajustes/discusiones/a%2Fversiones%2Fv1%2Fadjuntos",
		"/equipo/jig/ajustes/discusiones/a%2Fajustes%2Fportada",
		"/equipo/jig/ajustes/discusiones/a%2Fissues%2Fimportar-jighub",
	} {
		if w := e.cpost(t, p, big); w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("POST %s: %d, se esperaba 413", p, w.Code)
		}
	}
}

// Con el disco lleno, la única escritura de la API que entra es rotar el secreto de un webhook: su ruta, no una dirección que acabe igual.
func TestDiscoLlenoNoSeSaltaConLaDireccionDeLaAPI(t *testing.T) {
	t.Cleanup(func() { authz.WatchDiskFile("") })
	flag := filepath.Join(t.TempDir(), "disco-lleno")
	e := newEnv(t, func(c *config.Config) { c.DiskFullFile = flag })
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	authz.WatchDiskFile(flag)
	send := func(method, path string) int {
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, httptest.NewRequest(method, origin+path, strings.NewReader(`{}`)))
		return w.Code
	}
	const base = "/api/v1/projects/equipo/jig"
	for _, c := range [][2]string{
		{"PUT", base + "/changes/1/labels/a%2Fwebhooks%2Fb%2Frotate-secret"},
		{"PUT", "/api/v1/projects/equipo/webhooks/changes/1/labels/rotate-secret"}, // un proyecto y una etiqueta llamados así
	} {
		if code := send(c[0], c[1]); code != http.StatusServiceUnavailable {
			t.Errorf("%s %s: %d, se esperaba 503", c[0], c[1], code)
		}
	}
	if code := send("POST", base+"/webhooks/00000000-0000-0000-0000-000000000000/rotate-secret"); code == http.StatusServiceUnavailable {
		t.Errorf("rotar el secreto con el disco lleno: %d, debe entrar", code)
	}
}
