package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

const secBase = "/equipo/jig/reportes-de-seguridad"

// secEnv deja el proyecto público, con ana manteniéndolo, luis (quien reporta), eva (contribuye) y dani (de fuera).
func secEnv(t *testing.T) (e *env, owner, luis, eva, dani func()) {
	t.Helper()
	e = newEnv(t)
	e.login(t)
	cookie := e.cookie
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	as := func(handle string) (uuid.UUID, func()) {
		u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID, func() { e.sessionFor(t, u.ID) }
	}
	_, luis = as("luis")
	evaID, eva := as("eva")
	_, dani = as("dani")
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) SELECT org_id, id, $1, 'contributor' FROM projects WHERE slug = 'jig'`, evaID)
	// Las sesiones de prueba se crean una vez: volver a entrar con la misma cuenta reutiliza su galleta.
	keep := map[string]func(){}
	once := func(name string, login func()) func() {
		return func() {
			if f, ok := keep[name]; ok {
				f()
				return
			}
			login()
			c := e.cookie
			keep[name] = func() { e.cookie = c }
		}
	}
	return e, func() { e.cookie = cookie }, once("luis", luis), once("eva", eva), once("dani", dani)
}

// send crea un reporte como la sesión actual y devuelve su dirección.
func (e *env) secSend(t *testing.T, title string) string {
	t.Helper()
	w := e.post(t, secBase, url.Values{"titulo": {title}, "texto": {"CLAVE-INTERNA pasos para reproducir"}, "nombrar": {"1"}}, nil)
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(to, secBase+"/") {
		t.Fatalf("crear el reporte: %d %s", w.Code, to)
	}
	return to
}

func TestReporteDeSeguridadSoloLoVenQuienLoEnviaYQuienMantiene(t *testing.T) {
	e, owner, luis, eva, dani := secEnv(t)
	luis()
	page := e.secSend(t, "Inyeccion en el buscador")
	mustContain(t, "quien reporta", body(e.get(t, page)), "Inyeccion en el buscador", "CLAVE-INTERNA")
	owner()
	mustContain(t, "quien mantiene", body(e.get(t, page)), "CLAVE-INTERNA", "Aceptar como fallo")
	mustContain(t, "lista de quien mantiene", body(e.get(t, secBase)), "Inyeccion en el buscador")

	for name, login := range map[string]func(){"contribuye": eva, "de fuera": dani} {
		login()
		w := e.get(t, page)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: la ficha responde %d", name, w.Code)
		}
		mustNotContain(t, name+" en la lista", body(e.get(t, secBase)), "Inyeccion en el buscador")
		// Ni escribir, ni cambiarlo, ni borrarlo.
		if w := e.post(t, page+"/mensaje", url.Values{"texto": {"intruso"}}, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: el mensaje responde %d", name, w.Code)
		}
		e.post(t, page+"/estado", url.Values{"estado": {"aceptado"}}, nil)
		e.post(t, page+"/publicar", url.Values{"titulo": {"x"}, "texto": {"y"}}, nil)
		e.post(t, page+"/borrar", url.Values{"confirmar": {"1"}}, nil)
	}
	// Quien reportó tampoco decide el estado.
	luis()
	e.post(t, page+"/estado", url.Values{"estado": {"aceptado"}}, nil)
	e.post(t, page+"/borrar", url.Values{"confirmar": {"1"}}, nil)
	if n := e.cuenta(t, `SELECT count(*) FROM security_reports WHERE state = 'abierto'`); n != 1 {
		t.Fatalf("el reporte cambió sin permiso: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM security_report_messages`); n != 0 {
		t.Errorf("entraron %d mensajes ajenos", n)
	}

	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Errorf("sin sesión se ve la ficha")
	}
	mustNotContain(t, "sin sesión", body(e.get(t, secBase)), "Inyeccion en el buscador")

	// El aviso no lleva nada del reporte, no es un evento y solo le llega a quien mantiene.
	if n := e.cuenta(t, `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id
		WHERE n.kind = 'reporte-seguridad' AND u.handle = 'ana' AND n.event_id IS NULL`); n != 1 {
		t.Errorf("avisos a quien mantiene: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM notifications WHERE kind = 'reporte-seguridad'
		AND (title || body || detail::text) LIKE '%Inyeccion%'`); n != 0 {
		t.Errorf("el aviso copia el reporte")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM events WHERE data::text LIKE '%Inyeccion%' OR title LIKE '%Inyeccion%'`); n != 0 {
		t.Errorf("el reporte salió como evento")
	}
}

func TestReporteDeSeguridadPublicarRetirarYBorrar(t *testing.T) {
	e, owner, luis, _, dani := secEnv(t)
	luis()
	page := e.secSend(t, "Inyeccion en el buscador")

	owner()
	// Sin aceptarlo no se publica, y descartar pide motivo.
	if w := e.post(t, page+"/publicar", url.Values{"titulo": {"Aviso"}, "texto": {"Actualiza"}}, nil); w.Code != http.StatusConflict {
		t.Errorf("publicar sin aceptar: %d", w.Code)
	}
	if w := e.post(t, page+"/estado", url.Values{"estado": {"descartado"}}, nil); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("descartar sin motivo: %d", w.Code)
	}
	e.post(t, page+"/estado", url.Values{"estado": {"aceptado"}}, nil)
	e.post(t, page+"/mensaje", url.Values{"texto": {"SOLO-ENTRE-NOSOTROS"}}, nil)
	if w := e.post(t, page+"/publicar", url.Values{"titulo": {"Fallo en la busqueda"}, "texto": {"Actualiza al cambio 3."}, "arreglo": {"@3"}, "nombrar": {"1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d %s", w.Code, body(w))
	}

	// El público ve el aviso y nada de lo privado: ni título original, ni texto, ni conversación.
	for name, login := range map[string]func(){"de fuera": dani, "sin sesión": func() { e.cookie = nil }} {
		login()
		got := body(e.get(t, page))
		mustContain(t, name, got, "Fallo en la busqueda", "Actualiza al cambio 3.", "Reportado por @luis", "/equipo/jig/cambio/3")
		mustNotContain(t, name, got, "Inyeccion en el buscador", "CLAVE-INTERNA", "SOLO-ENTRE-NOSOTROS", "Conversación privada")
		list := body(e.get(t, secBase))
		mustContain(t, name+" en la lista", list, "Fallo en la busqueda")
		mustNotContain(t, name+" en la lista", list, "Inyeccion en el buscador")
	}

	owner()
	e.post(t, page+"/retirar", url.Values{}, nil)
	dani()
	if w := e.get(t, page); w.Code != http.StatusNotFound {
		t.Errorf("retirado, la ficha responde %d", w.Code)
	}

	owner()
	if w := e.post(t, page+"/borrar", url.Values{}, nil); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("borrar sin confirmar: %d", w.Code)
	}
	e.post(t, page+"/borrar", url.Values{"confirmar": {"1"}}, nil)
	if n := e.cuenta(t, `SELECT (SELECT count(*) FROM security_reports) + (SELECT count(*) FROM security_report_messages)`); n != 0 {
		t.Errorf("tras borrar quedan %d filas", n)
	}
	// La auditoría dice quién, no qué.
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action LIKE 'security_report.%' AND detail::text LIKE '%Inyeccion%'`); n != 0 {
		t.Errorf("la auditoría copia el reporte")
	}
}

func TestReporteDeSeguridadTopeYBloqueo(t *testing.T) {
	e, _, luis, _, dani := secEnv(t)
	luis()
	for range 3 {
		e.secSend(t, "Uno")
	}
	if w := e.post(t, secBase, url.Values{"titulo": {"Cuatro"}, "texto": {"x"}}, nil); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("el cuarto del día: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	dani()
	e.sql(t, `INSERT INTO project_blocks (project_id, user_id) SELECT p.id, u.id FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'dani'`)
	e.post(t, secBase, url.Values{"titulo": {"Bloqueado"}, "texto": {"x"}}, nil)
	if n := e.cuenta(t, `SELECT count(*) FROM security_reports WHERE title = 'Bloqueado'`); n != 0 {
		t.Errorf("una cuenta bloqueada reportó")
	}
}
