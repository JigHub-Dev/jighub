package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// En la web: el agente «bea» (autor de A3 en el jigd de juguete) responde ante la organización o ante la persona que mira.
func TestAprobarEnLaWebSegunElResponsableDelAgente(t *testing.T) {
	for _, c := range []struct {
		name, column string
		mine         bool
	}{
		{"responsable organización: la dueña decide", "responsible_org_id", false},
		{"responsable ella misma: no decide", "responsible_user_id", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newVivoEnv(t)
			e.login(t) // «ana»: dueña
			id := mustOrg(t, e).ID
			if c.mine {
				id = mustUser(t, e, "ana").ID
			}
			if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO users (handle, display_name, kind, `+c.column+`) VALUES ('bea', 'Bea', 'agent', $1)`, id); err != nil {
				t.Fatal(err)
			}
			b := body(e.get(t, "/equipo/jig/aprobaciones"))
			if got := strings.Contains(b, `/aprobaciones/A3/aprobar`); got == c.mine {
				t.Errorf("botones de A3: %v (propio: %v)", got, c.mine)
			}
			w := post(t, e, "/equipo/jig/aprobaciones/A3/aprobar", "")
			if c.mine && w.Code != http.StatusForbidden {
				t.Errorf("aprobar lo de su agente: %d", w.Code)
			}
			if !c.mine && (w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "r=aprobada")) {
				t.Errorf("aprobar lo de un agente de la organización: %d %q", w.Code, w.Header().Get("Location"))
			}
		})
	}
}

// Si lo que jig retuvo es la unión de una propuesta, la tarjeta enlaza a sus cambios: lo retenido no tiene diff propio.
func TestAprobacionDeUnaPropuestaEnlazaASusCambios(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	const enlace = `href="/equipo/jig/propuestas/99/archivos"`
	if b := body(e.get(t, "/equipo/jig/aprobaciones")); strings.Contains(b, enlace) {
		t.Fatal("enlazó una propuesta que no existe")
	}
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_name, pending_approval)
		SELECT id, 99, 'Toca una zona', 1, 'user', 'bea', 'A3' FROM projects WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	if b := body(e.get(t, "/equipo/jig/aprobaciones")); !strings.Contains(b, enlace) {
		t.Fatal("falta el enlace a los cambios de la propuesta")
	}
}
