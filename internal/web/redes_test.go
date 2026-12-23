package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Dentro y fuera: las pruebas van desde 192.0.2.1 (la de httptest); «fuera» es otra.
const (
	redPropia = "192.0.2.0/24"
	ipFuera   = "203.0.113.9:5000"
	muroDeRed = "Desde esta red no se entra"
)

// desde es una petición con la sesión de e, o con un token, llegada de otra dirección.
func (e *env) desde(t *testing.T, ip, method, path string, form url.Values, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
	r.RemoteAddr = ip
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	if r.Header.Get("Authorization") == "" && e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) redes(t *testing.T) int {
	t.Helper()
	return e.cuenta(t, `SELECT coalesce(sum(cardinality(cidrs)), 0) FROM org_networks`)
}

func TestRedesNadieSeQuedaFueraAlGuardarlas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/orgs/equipo/redes"), 200, "Redes permitidas", "192.0.2.1")

	for _, mala := range []string{"203.0.113.0/24", "0.0.0.0/0", "hola", redPropia + "\n::/0"} {
		e.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {mala}})
		if n := e.redes(t); n != 0 {
			t.Fatalf("%q no se puede guardar y quedaron %d rangos", mala, n)
		}
	}
	// La cabecera no dice desde dónde se guarda: no hay proxy de confianza declarado.
	e.desde(t, ipFuera, http.MethodPost, "/orgs/equipo/redes", url.Values{"redes": {redPropia}}, "X-Forwarded-For", "192.0.2.1", "X-Real-IP", "192.0.2.1")
	if e.redes(t) != 0 {
		t.Fatal("una cabecera escrita por el visitante no vale")
	}

	w := e.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {redPropia + "\n2001:db8::/32"}})
	if w.Code != http.StatusSeeOther || e.redes(t) != 2 {
		t.Fatalf("guardar la propia: %d, %d rangos", w.Code, e.redes(t))
	}
	if e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'org.networks.changed'`) != 1 {
		t.Error("el cambio queda en la auditoría")
	}
	expect(t, e.get(t, "/orgs/equipo/redes"), 200, "Encendido", redPropia, "2001:db8::/32")
	// Vacía: sin límite.
	e.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {"  "}})
	if e.redes(t) != 0 {
		t.Error("la lista vacía quita el límite")
	}
}

func TestRedesFueraSoloSeVeLoPublico(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	tok := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	e.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {redPropia}})
	if e.redes(t) != 1 {
		t.Fatal("no se guardó")
	}
	const api = "/api/v1/projects/equipo/jig"
	bearer := []string{"Authorization", "Bearer " + tok}

	expect(t, e.get(t, "/equipo/jig/"), 200)
	expect(t, e.desde(t, "[::ffff:192.0.2.1]:9", http.MethodGet, "/equipo/jig/", nil), 200)
	for _, ruta := range []string{"/equipo/jig/", "/orgs/equipo/redes", "/orgs/equipo/miembros"} {
		expect(t, e.desde(t, ipFuera, http.MethodGet, ruta, nil), http.StatusForbidden, muroDeRed, "203.0.113.9")
	}
	if w := e.desde(t, ipFuera, http.MethodGet, "/equipo/jig/acceso", nil); w.Code != http.StatusNotFound {
		t.Errorf("/acceso desde fuera: %d", w.Code)
	}
	// Desde fuera no se cambia la lista.
	e.desde(t, ipFuera, http.MethodPost, "/orgs/equipo/redes", url.Values{"redes": {"203.0.113.0/24"}})
	if e.cuenta(t, `SELECT count(*) FROM org_networks WHERE cidrs = ARRAY['192.0.2.0/24']`) != 1 {
		t.Error("desde fuera se cambió la lista")
	}
	if w := e.desde(t, "192.0.2.50:1", http.MethodGet, api, nil, bearer...); w.Code != 200 {
		t.Errorf("token desde dentro: %d %s", w.Code, body(w))
	}
	if w := e.desde(t, ipFuera, http.MethodGet, api, nil, bearer...); w.Code == 200 {
		t.Errorf("token desde fuera: %s", body(w))
	}
	// Los rechazos se anotan sin inundar la auditoría.
	for range 40 {
		e.desde(t, ipFuera, http.MethodGet, "/equipo/jig/", nil)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'org.networks.rejected'`); n < 1 || n > 3 {
		t.Errorf("líneas de rechazo: %d", n)
	}
	// Lo público sigue siendo público, con sesión, sin ella y con el token.
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	expect(t, e.desde(t, ipFuera, http.MethodGet, "/equipo/jig/", nil), 200)
	if w := e.desde(t, ipFuera, http.MethodGet, api, nil, bearer...); w.Code != 200 {
		t.Errorf("lo público por la API desde fuera: %d", w.Code)
	}
}

func TestRedesLasQuitaLaAdministracion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {redPropia}})
	const quitar = "/admin/organizaciones/equipo/redes/quitar"

	// Sin administrar la instalación no hay salida por aquí.
	e.sql(t, `UPDATE users SET is_instance_admin = false WHERE handle = 'ana'`)
	e.cpost(t, quitar, nil)
	if e.redes(t) != 1 {
		t.Fatal("la quitó quien no administra la instalación")
	}
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	expect(t, e.desde(t, ipFuera, http.MethodGet, "/admin/organizaciones/equipo", nil), 200, "Quitar el límite de redes", redPropia)
	if w := e.desde(t, ipFuera, http.MethodPost, quitar, nil); w.Code != http.StatusSeeOther || e.redes(t) != 0 {
		t.Fatalf("quitarlas desde fuera: %d, quedan %d", w.Code, e.redes(t))
	}
	if e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'org.networks.removed_by_admin'`) != 1 {
		t.Error("la retirada queda en la auditoría")
	}
}

func TestRedesCambiarlasPideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	e.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {redPropia}})
	// Una sesión robada o vieja no quita el límite ni lo cambia, tampoco desde la administración.
	e.sql(t, `INSERT INTO user_totp (user_id, secret_sealed, confirmed_at) SELECT id, '\x00', now() FROM users WHERE handle = 'ana' ON CONFLICT DO NOTHING`)
	e.sql(t, `UPDATE sessions SET confirmed_at = NULL, confirmed_method = ''`)
	for _, lista := range []string{"", redPropia + "\n198.51.100.0/24"} {
		expect(t, e.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {lista}}), 200, "Confirma que eres tú")
	}
	expect(t, e.cpost(t, "/admin/organizaciones/equipo/redes/quitar", nil), 200, "Confirma que eres tú")
	if e.cuenta(t, `SELECT count(*) FROM org_networks WHERE cidrs = ARRAY['192.0.2.0/24']`) != 1 {
		t.Fatal("se cambió la lista sin confirmar")
	}
}

// Añadir a la petición la sesión de otra cuenta, sin vínculo con la organización, no le quita el recorte a la credencial.
func TestRedesLaSesionDeOtraCuentaNoQuitaElRecorte(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	tok := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	e.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {redPropia}})
	if _, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"}); err != nil {
		t.Fatal(err)
	}
	ambas := []string{"Authorization", "Bearer " + tok, "Cookie", e.loginAs(t, "beto").String()}
	for _, ruta := range []string{"/api/v1/projects/equipo/jig", "/equipo/jig/versiones.atom"} {
		expect(t, e.desde(t, "192.0.2.50:1", http.MethodGet, ruta, nil, ambas...), 200)
		if w := e.desde(t, ipFuera, http.MethodGet, ruta, nil, ambas...); w.Code == 200 {
			t.Errorf("%s desde fuera con la sesión de otra cuenta: %s", ruta, body(w))
		}
	}
}
