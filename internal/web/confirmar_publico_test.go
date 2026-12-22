package web_test

import (
	"net/url"
	"strings"
	"testing"

	"jighub/internal/migrate"
)

// Pasar a público expone código: cada vía que lo hace pide «Confirma que eres tú». Cerrarlo no.
func TestPublicarPideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.activarTOTP(t)
	e.withOnboarding(t)
	e.srv.SetMigrations(&migrate.Service{})
	e.sql(t, `UPDATE projects SET visibility = 'private'`)
	e.sql(t, `UPDATE organizations SET private = true`)
	recien := e.cookie
	sinConfirmar := e.sesionSinConfirmar(t, "ana")

	// La organización.
	const orgVis = "/orgs/equipo/visibilidad"
	e.cookie = sinConfirmar
	expect(t, e.cpost(t, orgVis, url.Values{"visibilidad": {"publica"}}), 200, pideConfirmar)
	if e.cuenta(t, `SELECT count(*) FROM organizations WHERE private`) != 1 {
		t.Fatal("sin confirmar la organización sigue privada")
	}
	e.cookie = recien
	expect(t, e.cpost(t, orgVis, url.Values{"visibilidad": {"publica"}}), 303)
	e.cookie = sinConfirmar
	expect(t, e.cpost(t, orgVis, url.Values{"visibilidad": {"privada"}}), 303)
	if e.cuenta(t, `SELECT count(*) FROM organizations WHERE private`) != 1 {
		t.Fatal("cerrarla no pide nada")
	}
	e.sql(t, `UPDATE organizations SET private = false`)

	// Un proyecto que ya existe.
	const projVis = "/equipo/jig/ajustes/visibilidad"
	visibility := func(want string) {
		t.Helper()
		if e.cuenta(t, `SELECT count(*) FROM projects WHERE slug = 'jig' AND visibility = $1`, want) != 1 {
			t.Fatalf("el proyecto debía quedar %s", want)
		}
	}
	expect(t, e.cpost(t, projVis, url.Values{"visibilidad": {"public"}}), 200, pideConfirmar)
	visibility("private")
	expect(t, e.cpost(t, projVis, url.Values{"visibilidad": {"internal"}}), 303)
	visibility("internal")
	e.cookie = recien
	expect(t, e.cpost(t, projVis, url.Values{"visibilidad": {"public"}}), 303)
	visibility("public")
	e.cookie = sinConfirmar
	expect(t, e.cpost(t, projVis, url.Values{"visibilidad": {"private"}}), 303)
	visibility("private")

	// Crear, registrar, importar y migrar un proyecto público.
	projects := e.cuenta(t, `SELECT count(*) FROM projects`)
	const token = "ghp_escritoamano123"
	nuevo := url.Values{"org": {"equipo"}, "nombre": {"escaparate"}, "visibilidad": {"public"}, "plantilla": {"vacio"}}
	expect(t, e.cpost(t, "/nuevo", nuevo), 200, pideConfirmar, `value="escaparate"`)
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`) // registrar es de la administración
	expect(t, e.cpost(t, "/orgs/equipo/proyectos", url.Values{"jigd": {"jig"}, "slug": {"otro"}, "visibilidad": {"public"}}), 200, pideConfirmar)
	for path, form := range map[string]url.Values{
		"/importar":      {"org": {"equipo"}, "url": {"https://git.example.com/a/b.git"}, "nombre": {"b"}, "visibilidad": {"public"}, "token": {token}},
		"/migrar/github": {"org": {"equipo"}, "repo": {"a/b"}, "nombre": {"b"}, "destino": {migrate.TargetNew}, "visibilidad": {"public"}, "token": {token}},
	} {
		w := e.cpost(t, path, form)
		b := w.Body.String()
		if w.Code != 200 || !strings.Contains(b, pideConfirmar) || strings.Contains(b, token) || !strings.Contains(b, `name="s.token"`) {
			t.Errorf("%s: la confirmación no copia el token: %d, lo lleva %v", path, w.Code, strings.Contains(b, token))
		}
	}
	// Una contraseña pegada en la dirección ni se importa ni se copia a la confirmación.
	w := e.cpost(t, "/importar", url.Values{"org": {"equipo"}, "url": {"https://yo:clavesecreta@git.example.com/a/b.git"}, "visibilidad": {"public"}})
	if b := w.Body.String(); w.Code != 422 || strings.Contains(b, "clavesecreta") {
		t.Errorf("dirección con contraseña: %d", w.Code)
	}
	if e.cuenta(t, `SELECT count(*) FROM projects`) != projects || e.cuenta(t, `SELECT count(*) FROM project_imports`) != 0 {
		t.Fatal("sin confirmar no se crea ni se importa nada")
	}
	// Privado no pide nada.
	nuevo.Set("visibilidad", "private")
	if b := e.cpost(t, "/nuevo", nuevo).Body.String(); strings.Contains(b, pideConfirmar) {
		t.Error("crear un proyecto privado no pide confirmar")
	}
}

// Un tablero público enseña lo planificado a cualquiera: se publica con la misma confirmación que un proyecto.
func TestPublicarUnTableroPideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.activarTOTP(t)
	recien := e.cookie
	sinConfirmar := e.sesionSinConfirmar(t, "ana")
	const base = "/equipo/tableros"
	publicos := func(want int) {
		t.Helper()
		if n := e.cuenta(t, `SELECT count(*) FROM boards WHERE visibility = 'public'`); n != want {
			t.Fatalf("tableros públicos: %d (se esperaban %d)", n, want)
		}
	}

	e.cookie = sinConfirmar
	nuevo := url.Values{"titulo": {"Camino a v1"}, "visibilidad": {"public"}}
	expect(t, e.cpost(t, base, nuevo), 200, pideConfirmar, `value="Camino a v1"`)
	if e.cuenta(t, `SELECT count(*) FROM boards`) != 0 {
		t.Fatal("sin confirmar no se crea el tablero")
	}
	// Uno interno no pide nada.
	nuevo.Set("visibilidad", "internal")
	expect(t, e.cpost(t, base, nuevo), 303)

	ajustes := url.Values{"titulo": {"Camino a v1"}, "visibilidad": {"public"}}
	expect(t, e.cpost(t, base+"/1/ajustes", ajustes), 200, pideConfirmar)
	publicos(0)
	e.cookie = recien
	expect(t, e.cpost(t, base+"/1/ajustes", ajustes), 303)
	publicos(1)

	// Ya público, guardar otro dato no expone nada nuevo; cerrarlo tampoco se confirma.
	e.cookie = sinConfirmar
	ajustes.Set("titulo", "Camino a v2")
	expect(t, e.cpost(t, base+"/1/ajustes", ajustes), 303)
	if e.cuenta(t, `SELECT count(*) FROM boards WHERE title = 'Camino a v2'`) != 1 {
		t.Fatal("el título de un tablero público se guarda sin confirmar")
	}
	ajustes.Set("visibilidad", "private")
	expect(t, e.cpost(t, base+"/1/ajustes", ajustes), 303)
	publicos(0)
}

// Un secreto escrito a mano no vuelve en la página de confirmación: se escribe otra vez al enviar.
func TestElSecretoNoVuelveEnLaConfirmacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	_, codes := e.activarTOTP(t)
	e.cookie = e.sesionSinConfirmar(t, "ana")
	const sso, secreto = "/orgs/equipo/seguridad/sso", "secreto-escrito-a-mano"
	b := expect(t, e.cpost(t, sso, url.Values{"nombre": {"Okta"}, "client_secret": {secreto}}), 200, pideConfirmar, `name="s.client_secret" value="1"`)
	if strings.Contains(b, secreto) {
		t.Fatal("el secreto volvió en la pantalla de confirmación")
	}
	pending := url.Values{"volver": {sso}, "accion": {sso}, "c.nombre": {"Okta"}, "s.client_secret": {"1"}, "codigo": {codes[0]}}
	expect(t, e.cpost(t, "/ajustes/confirmar", pending), 200, "Confirmado", `name="nombre" value="Okta"`, `name="client_secret" type="password"`)
}

// Cambiar a dónde vuelven los códigos de una aplicación OAuth se confirma; el resto de sus datos, no.
func TestCambiarLosRetornosPideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.activarTOTP(t)
	form := url.Values{"nombre": {"Panel"}, "tipo": {"confidencial"}, "retornos": {"https://app.example.com/cb"}, "permiso": {"project.read"}}
	expect(t, e.cpost(t, "/ajustes/desarrollador/aplicaciones", form), 200, "Panel")
	var id string
	if err := e.pl.QueryRow(t.Context(), `SELECT id::text FROM oauth_apps WHERE NOT builtin`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	app := "/ajustes/desarrollador/aplicaciones/" + id
	recien := e.cookie
	e.cookie = e.sesionSinConfirmar(t, "ana")

	form.Set("nombre", "Panel nuevo")
	expect(t, e.cpost(t, app, form), 303)
	form.Set("retornos", "https://app.example.com/cb\nhttps://otro.example.net/cb")
	expect(t, e.cpost(t, app, form), 200, pideConfirmar, "otro.example.net")
	if e.cuenta(t, `SELECT cardinality(redirect_uris) FROM oauth_apps WHERE NOT builtin`) != 1 {
		t.Fatal("sin confirmar no se añade el retorno")
	}
	e.cookie = recien
	expect(t, e.cpost(t, app, form), 303)
	if e.cuenta(t, `SELECT cardinality(redirect_uris) FROM oauth_apps WHERE NOT builtin`) != 2 {
		t.Fatal("confirmado, se guarda")
	}
}
