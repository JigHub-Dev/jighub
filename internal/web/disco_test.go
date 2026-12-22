package web_test

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/config"
)

func TestDiscoLlenoFrenaLoQueOcupaYVuelveSolo(t *testing.T) {
	t.Cleanup(func() { authz.WatchDiskFile("") })
	flag := filepath.Join(t.TempDir(), "disco-lleno")
	e := newEnv(t, func(c *config.Config) { c.DiskFullFile = flag })
	e.login(t)          // ana
	e.withOnboarding(t) // sin el servicio, /nuevo contesta 503 haya disco o no
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	authz.WatchDiskFile(flag) // olvida la mirada anterior
	_, mark := written(0)

	const phrase = "El servidor tiene el disco casi lleno"
	for _, p := range []string{"/nuevo", "/importar", "/migrar/github", "/equipo/jig/derivar"} {
		if w := e.get(t, p); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), phrase) {
			t.Errorf("GET %s: %d, sin la frase", p, w.Code)
		}
	}
	for p, f := range map[string]url.Values{
		"/nuevo":              {"org": {"equipo"}, "nombre": {"trampa"}, "visibilidad": {"private"}},
		"/importar":           {"org": {"equipo"}, "url": {"https://example.com/x.git"}},
		"/equipo/jig/derivar": {"org": {"equipo"}, "nombre": {"copia"}},
	} {
		if w := e.cpost(t, p, f); w.Code != http.StatusServiceUnavailable {
			t.Errorf("POST %s: %d, se esperaba 503", p, w.Code)
		}
	}
	if got, _ := written(mark); len(got) > 0 {
		t.Errorf("con el disco lleno llegó a jig: %v", got)
	}
	// Leer sigue.
	if w := e.get(t, "/equipo/jig/"); w.Code != http.StatusOK {
		t.Errorf("leer el proyecto: %d", w.Code)
	}

	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	authz.WatchDiskFile(flag)
	if w := e.get(t, "/nuevo"); w.Code != http.StatusOK || strings.Contains(w.Body.String(), phrase) {
		t.Errorf("al bajar el disco no volvió: %d", w.Code)
	}
}
