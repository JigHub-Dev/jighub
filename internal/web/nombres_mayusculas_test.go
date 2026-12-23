package web_test

// «JigHub»: el nombre de un proyecto se guarda como se escribió; las otras mayúsculas son el mismo proyecto para el mismo dueño
// (web, `jig clone` y el token de máquina) y nunca abren el de otro. En modo nube, con la RLS encendida.

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestNombreDeProyectoConMayusculas(t *testing.T) {
	e := newDeviceEnvAt(t, "https://jigd.ejemplo.com")
	svc, _ := e.withOnboarding(t)
	svc.Cloud = true
	crear := func(org, name string) (int, string, string) {
		w := e.cpost(t, "/nuevo", url.Values{"org": {org}, "nombre": {name}, "visibilidad": {"private"}, "plantilla": {"vacio"}})
		return w.Code, w.Header().Get("Location"), body(w)
	}
	if code, to, b := crear("equipo", "JigHub"); code != 303 || to != "/equipo/JigHub/primeros-pasos?nuevo=1" {
		t.Fatalf("crear: %d %q %s", code, to, b)
	}
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: e.equipo.ID, Slug: "jighub"})
	if err != nil || p.Slug != "JigHub" || p.Name != "JigHub" || p.JigdProject != "equipo.jighub" {
		t.Fatalf("guardado: %q %q %q %v", p.Slug, p.Name, p.JigdProject, err)
	}
	expect(t, e.get(t, "/equipo/JigHub/issues"), 200, "JigHub")
	for from, to := range map[string]string{"/equipo/jighub/": "/equipo/JigHub/", "/equipo/JIGHUB/issues?estado=cerradas": "/equipo/JigHub/issues?estado=cerradas"} {
		if w := e.get(t, from); w.Code != 302 || w.Header().Get("Location") != to {
			t.Errorf("%s: %d %q", from, w.Code, w.Header().Get("Location"))
		}
	}

	// El mismo dueño no puede tener otro igual, tampoco por una carrera que se salte la comprobación.
	if code, _, b := crear("equipo", "jighub"); code != 422 || !strings.Contains(b, "Ya hay un proyecto") {
		t.Errorf("repetido: %d %s", code, b[:min(len(b), 300)])
	}
	if _, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: e.equipo.ID, Slug: "JIGHUB", Name: "x", JigdProject: "equipo.otro", Visibility: "private"}); err == nil || !strings.Contains(err.Error(), "projects_org_clave_key") {
		t.Errorf("índice único: %v", err)
	}

	m := nuevaMaquina(t, "203.0.113.70")
	access := e.conectar(t, m, url.Values{"alcance": {"todo"}})
	for _, page := range []string{"/equipo/jighub", "/equipo/JigHub"} {
		w := e.discoverAs(t, m, page, access)
		var got map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got["project"] != "equipo.jighub" {
			t.Errorf("jig clone %s: %d %s", page, w.Code, w.Body.String())
		}
	}

	// Otra dueña: repite el nombre; ni su proyecto ni el ajeno se abren escribiendo otra forma.
	e.as(t, "carla")
	missing := e.get(t, "/equipo/no-existe/")
	want := body(missing)
	for _, path := range []string{"/equipo/jighub/", "/equipo/JigHub/"} {
		if w := e.get(t, path); w.Code != 404 || missing.Code != 404 || w.Header().Get("Location") != "" || len(body(w)) == 0 || want == "" {
			t.Errorf("ajeno %s: %d %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	if code, to, b := crear("acme", "jighub"); code != 303 || to != "/acme/jighub/primeros-pasos?nuevo=1" {
		t.Fatalf("otra dueña: %d %q %s", code, to, b)
	}
	for _, page := range []string{"/acme/jighub", "/acme/JigHub"} {
		if w := e.discoverAs(t, m, page, access); w.Code != 404 {
			t.Errorf("el token de ana abre %s: %d %s", page, w.Code, w.Body.String())
		}
	}
	otra := nuevaMaquina(t, "203.0.113.71")
	scopes := jwtClaims(t, map[string]any{"access_token": e.conectar(t, otra, url.Values{"alcance": {"todo"}})})["scope"].(string)
	if !strings.Contains(scopes, "project:acme.jighub:read") || strings.Contains(scopes, "equipo.jighub") {
		t.Errorf("el token de carla: %s", scopes)
	}
}
