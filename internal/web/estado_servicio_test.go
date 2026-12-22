package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/web"
)

const (
	paginaEstado = "/estado-del-servicio"
	adminEstado  = "/admin/estado"
)

// En una instalación propia la página nace apagada, y solo quien administra la enciende o escribe incidentes.
func TestEstadoDelServicioPermisos(t *testing.T) {
	e := newEnv(t)
	if w := e.anon(t, paginaEstado); w.Code != 404 {
		t.Fatalf("sin publicar: %d", w.Code)
	}
	e.login(t)
	intentos := map[string]url.Values{
		adminEstado + "/visibilidad":                                     {"publicar": {"1"}},
		adminEstado + "/incidentes":                                      {"titulo": {"Falso"}, "texto": {"falso"}},
		adminEstado + "/incidentes/00000000-0000-0000-0000-000000000001": {"texto": {"falso"}},
	}
	if w := e.get(t, adminEstado); w.Code != 404 {
		t.Fatalf("sin administrar: %d", w.Code)
	}
	for path, form := range intentos {
		if w := e.cpost(t, path, form); w.Code != 404 {
			t.Errorf("%s sin administrar: %d", path, w.Code)
		}
		if w := e.post(t, path, form, map[string]string{"anon": "1"}); w.Code != 303 {
			t.Errorf("%s sin sesión: %d", path, w.Code)
		}
	}
	if _, err := e.pl.Exec(context.Background(), `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	e.activarTOTP(t) // sin segundo factor no hay nada que confirmar
	owner := e.cookie
	e.cookie = e.sesionSinConfirmar(t, "ana")
	for path, form := range intentos {
		expect(t, e.cpost(t, path, form), 200, pideConfirmar)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM service_incidents`) + e.cuenta(t, `SELECT count(*) FROM instance_settings WHERE key = 'status_page'`); n != 0 {
		t.Fatalf("algo se escribió sin permiso: %d", n)
	}
	e.cookie = owner
	expect(t, e.cpost(t, adminEstado+"/visibilidad", url.Values{"publicar": {"1"}}), 303)
	expect(t, e.anon(t, paginaEstado), 200, "Todo funciona", "Motor de código")
	expect(t, e.cpost(t, adminEstado+"/visibilidad", url.Values{"publicar": {"0"}}), 303)
	if w := e.anon(t, paginaEstado); w.Code != 404 {
		t.Errorf("retirada: %d", w.Code)
	}
}

// Un incidente se abre, se actualiza y se cierra; sale como texto plano, sin quién lo escribió, y queda en la auditoría.
func TestEstadoDelServicioIncidentes(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t)
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true, display_name = 'Zutana Secreta' WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.anon(t, paginaEstado), 200, "Todo funciona") // en la nube nace publicada
	expect(t, e.cpost(t, adminEstado+"/incidentes", url.Values{"titulo": {"Lentitud"}, "parte": {"codigo"}, "texto": {"<script>x()</script>\u202e al bajar"}}), 303)
	b := expect(t, e.anon(t, paginaEstado), 200, "Hay un incidente abierto", "Lentitud", "Con un incidente abierto", "&lt;script&gt;")
	for _, no := range []string{"<script>x()", "\u202e", "Zutana", "@ana"} {
		if strings.Contains(b, no) {
			t.Errorf("la página no debería contener %q", no)
		}
	}
	var id string
	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM service_incidents`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	note := adminEstado + "/incidentes/" + id
	expect(t, e.cpost(t, note, url.Values{"texto": {"Ya sabemos la causa"}, "accion": {"actualizar"}}), 303)
	expect(t, e.cpost(t, note, url.Values{"texto": {""}, "accion": {"cerrar"}}), 303)
	expect(t, e.anon(t, paginaEstado), 200, "Todo funciona", "Ya sabemos la causa", "Resuelto.", "cerrado")
	e.cpost(t, note, url.Values{"texto": {"tarde"}})
	if n := e.cuenta(t, `SELECT count(*) FROM service_incident_updates`); n != 3 {
		t.Errorf("un incidente cerrado no admite más textos: %d", n)
	}
	for _, a := range []string{"instance.status.incident.opened", "instance.status.incident.updated", "instance.status.incident.closed"} {
		if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = $1`, a); n != 1 {
			t.Errorf("auditoría %s: %d", a, n)
		}
	}
	expect(t, e.get(t, "/admin/auditoria"), 200, "Cerró un incidente del servicio")
}

// Con todo caído la página dice qué parte falla y nada de por dentro.
func TestEstadoDelServicioNoEnsenaNadaInterno(t *testing.T) {
	old := web.Version
	web.Version = "v9.9.9-secreta"
	t.Cleanup(func() { web.Version = old })
	e := newCloudEnv(t)
	st := lastJigd
	st.mu.Lock()
	st.down = true
	st.mu.Unlock()
	e.srv.SetQueueHealth(func() bool { return false })
	b := expect(t, e.anon(t, paginaEstado), 200, "Algo no está respondiendo", "No responde", "Trabajos en segundo plano")
	for _, no := range []string{"v9.9.9", "jigd", ".sock", "dial ", "PostgreSQL", "postgres", "Equipo", "/equipo"} {
		if strings.Contains(b, no) {
			t.Errorf("la página no debería contener %q", no)
		}
	}
}
