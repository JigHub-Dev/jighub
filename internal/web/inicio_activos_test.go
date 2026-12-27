package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Con más proyectos de los que Inicio mira a fondo, el que se está moviendo no puede quedarse fuera por su nombre: su
// despliegue fallido desaparecía y la portada decía «Va bien».
func TestInicioMiraPrimeroLosProyectosQueSeMueven(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, f := range [][2]any{
		{"/equipo/jig/ajustes/entornos", url.Values{"nombre": {"produccion"}, "quien": {"elegidas"}, "personas": {"ana"}, "nuevo": {"1"}}},
		{"/equipo/jig/entornos/produccion/desplegar", url.Values{"cambio": {"1"}}},
	} {
		if w := e.cpost(t, f[0].(string), f[1].(url.Values)); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", f[0], w.Code)
		}
	}
	var deploy string
	if err := e.pool(t).QueryRow(t.Context(), "SELECT id::text FROM deployments").Scan(&deploy); err != nil {
		t.Fatal(err)
	}
	if w := e.cpost(t, "/equipo/jig/despliegues/"+deploy+"/estado", url.Values{"estado": {"fallido"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("marcar el despliegue: %d", w.Code)
	}
	// 31 proyectos quietos que van delante de «jig» por orden alfabético.
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility)
		SELECT id, 'aaa-' || n, 'aaa-' || n, 'aaa-' || n, 'private' FROM organizations, generate_series(10, 40) n WHERE slug = 'equipo'`)
	e.sql(t, `INSERT INTO events (project_id, kind, tx, actor, task, subject, title, body, data, dedupe_key)
		SELECT id, 'land', 1, 'claude-1', '', '', 'entró', '', '{}', 'inicio-activos' FROM projects WHERE slug = 'jig'`)

	w := e.get(t, "/?trozo=arriba")
	expect(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), "Falló un despliegue") {
		t.Fatalf("el proyecto que se mueve quedó fuera de Inicio:\n%s", w.Body.String())
	}
}
