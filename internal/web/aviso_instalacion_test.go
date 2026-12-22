package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const (
	adminAviso  = "/admin/aviso"
	cerrarAviso = "/aviso-instalacion/cerrar"
)

func hora(d time.Duration) string { return time.Now().UTC().Add(d).Format("2006-01-02T15:04") }

func adminDeLaInstalacion(t *testing.T, e *env) {
	t.Helper()
	e.login(t)
	if _, err := e.pl.Exec(context.Background(), `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
}

func TestAvisoDeLaInstalacionPermisos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	intentos := map[string]url.Values{
		adminAviso:             {"texto": {"falso"}, "hasta": {hora(time.Hour)}},
		adminAviso + "/quitar": {},
	}
	if w := e.get(t, adminAviso); w.Code != 404 {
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
	e.cookie = e.sesionSinConfirmar(t, "ana")
	for path, form := range intentos {
		expect(t, e.cpost(t, path, form), 200, pideConfirmar)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM instance_announcement`); n != 0 {
		t.Fatalf("algo se escribió sin permiso: %d", n)
	}
}

func TestAvisoDeLaInstalacionFechasYTexto(t *testing.T) {
	e := newEnv(t)
	adminDeLaInstalacion(t, e)
	for name, form := range map[string]url.Values{
		"sin texto":   {"texto": {" "}, "hasta": {hora(time.Hour)}},
		"sin final":   {"texto": {"x"}},
		"final viejo": {"texto": {"x"}, "desde": {hora(-2 * time.Hour)}, "hasta": {hora(-time.Hour)}},
		"al revés":    {"texto": {"x"}, "desde": {hora(2 * time.Hour)}, "hasta": {hora(time.Hour)}},
		"incidente":   {"texto": {"x"}, "hasta": {hora(time.Hour)}, "incidente": {"00000000-0000-0000-0000-000000000001"}},
	} {
		e.cpost(t, adminAviso, form)
		if n := e.cuenta(t, `SELECT count(*) FROM instance_announcement`); n != 0 {
			t.Fatalf("%s: se guardó", name)
		}
	}

	// Programado para después: todavía no se ve.
	expect(t, e.cpost(t, adminAviso, url.Values{"texto": {"Todavía no"}, "desde": {hora(time.Hour)}, "hasta": {hora(2 * time.Hour)}}), 303)
	if b := body(e.anon(t, "/ayuda")); strings.Contains(b, "Todavía no") {
		t.Error("un aviso programado se ve antes de su inicio")
	}

	// A la vista, también sin sesión y en la pantalla de entrada; sin HTML.
	expect(t, e.cpost(t, adminAviso, url.Values{"texto": {"<b>Corte</b>\nel viernes\u202e"}, "hasta": {hora(time.Hour)}}), 303)
	for _, path := range []string{"/ayuda", "/entrar"} {
		b := expect(t, e.anon(t, path), 200, "&lt;b&gt;Corte&lt;/b&gt; el viernes", "Cerrar el aviso")
		if strings.Contains(b, "<b>Corte") || strings.Contains(b, "\u202e") {
			t.Errorf("%s: el texto salió sin limpiar", path)
		}
	}
	expect(t, e.get(t, "/admin/auditoria"), 200, "Puso un aviso en la instalación")

	// Terminado: deja de verse.
	if _, err := e.pl.Exec(context.Background(), `UPDATE instance_announcement SET starts_at = now() - interval '2 hours', ends_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, adminAviso), 200, "Terminado")

	expect(t, e.cpost(t, adminAviso+"/quitar", url.Values{}), 303)
	if b := body(e.anon(t, "/ayuda")); strings.Contains(b, "Cerrar el aviso") {
		t.Error("quitado y sigue a la vista")
	}
	expect(t, e.get(t, "/admin/auditoria"), 200, "Quitó el aviso de la instalación")
}

func TestAvisoDeLaInstalacionSeCierraYEnlazaElIncidente(t *testing.T) {
	e := newEnv(t)
	adminDeLaInstalacion(t, e)
	expect(t, e.cpost(t, "/admin/estado/incidentes", url.Values{"titulo": {"Lentitud"}, "texto": {"Va lento"}}), 303)
	var incident string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM service_incidents`).Scan(&incident); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"texto": {"Vamos lentos"}, "hasta": {hora(time.Hour)}, "incidente": {incident}}
	expect(t, e.cpost(t, adminAviso, form), 303)
	// La página de estado está apagada en una instalación propia: ni enlace ni título.
	b := expect(t, e.anon(t, "/ayuda"), 200, "Vamos lentos")
	if strings.Contains(b, "Ver el estado del servicio") || strings.Contains(b, "Lentitud") {
		t.Error("con la página de estado apagada no se enlaza ni se nombra el incidente")
	}
	expect(t, e.cpost(t, "/admin/estado/visibilidad", url.Values{"publicar": {"1"}}), 303)
	expect(t, e.cpost(t, adminAviso, form), 303) // publicar de nuevo relee al momento
	expect(t, e.anon(t, "/ayuda"), 200, "Ver el estado del servicio")

	var id string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM instance_announcement`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	w := e.post(t, cerrarAviso, url.Values{"id": {id}}, map[string]string{"anon": "1"})
	if w.Code != 303 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("cerrar: %d %v", w.Code, w.Result().Cookies())
	}
	closed := w.Result().Cookies()[0]
	if closed.Value != id || !closed.HttpOnly || closed.MaxAge <= 0 {
		t.Fatalf("cookie: %+v", closed)
	}
	with := func() string {
		r := httptest.NewRequest(http.MethodGet, origin+"/ayuda", nil)
		r.AddCookie(closed)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		return body(rec)
	}
	if strings.Contains(with(), "Vamos lentos") {
		t.Error("cerrado y sigue a la vista en ese navegador")
	}
	expect(t, e.anon(t, "/ayuda"), 200, "Vamos lentos") // los demás lo siguen viendo
	expect(t, e.cpost(t, adminAviso, form), 303)
	if !strings.Contains(with(), "Vamos lentos") {
		t.Error("publicado de nuevo, debería volver a salir")
	}
	// Con htmx responde sin cuerpo y sin redirigir.
	if w := e.post(t, cerrarAviso, url.Values{"id": {id}}, map[string]string{"anon": "1", "HX-Request": "true"}); w.Code != 200 || w.Body.Len() != 0 {
		t.Errorf("htmx: %d %q", w.Code, body(w))
	}
	// Otro sitio no puede cerrarlo, y lo que no es un identificador no llega a la cookie.
	if w := e.post(t, cerrarAviso, url.Values{"id": {id}}, map[string]string{"origin": "https://otro.example"}); w.Code != 403 {
		t.Errorf("origen ajeno: %d", w.Code)
	}
	if w := e.post(t, cerrarAviso, url.Values{"id": {"x; Path=/"}}, map[string]string{"anon": "1"}); len(w.Result().Cookies()) != 0 {
		t.Errorf("identificador raro: %v", w.Result().Cookies())
	}
}
