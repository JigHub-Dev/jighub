package web_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestAdministracionEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	_, _ = e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto Mora"})
	betoCookie := e.loginAs(t, "beto")

	// Ana es dueña de la organización pero no administra la instalación: para ella /admin no existe y no ve la entrada.
	for _, p := range []string{"/admin", "/admin/cuentas", "/admin/organizaciones", "/admin/organizaciones/equipo", "/admin/auditoria"} {
		if w := e.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("%s sin ser administradora: %d", p, w.Code)
		}
	}
	if b := body(e.get(t, "/orgs")); strings.Contains(b, "/admin") {
		t.Error("la cabecera ofrece Administración a quien no administra")
	}
	if w := e.cpost(t, "/admin/cuentas/beto/desactivar", nil); w.Code != http.StatusNotFound {
		t.Errorf("POST sin ser administradora: %d", w.Code)
	}
	if u, _ := e.q.GetUserByHandle(ctx, "beto"); u.DisabledAt.Valid {
		t.Fatal("una no administradora desactivó una cuenta")
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}

	// Pantallas.
	b := expect(t, e.get(t, "/admin"), 200, "Administración de la instalación", "Base de datos", "jigd", "Modo", "Versión", "Rotar claves", "Clave de firma", "2 personas")
	if !strings.Contains(b, `href="/admin"`) || !strings.Contains(b, "Administración") {
		t.Error("falta la entrada «Administración» en el menú de la cuenta")
	}
	expect(t, e.get(t, "/admin/cuentas"), 200, "Ana", "Beto Mora", "eres tú", "Desactivar", "Dar rol de administración")
	expect(t, e.get(t, "/admin/cuentas?q=beto&tipo=persona"), 200, "Beto Mora")
	if b := body(e.get(t, "/admin/cuentas?q=beto")); strings.Contains(b, "eres tú") {
		t.Error("la búsqueda de «beto» no debe traer a Ana")
	}
	expect(t, e.get(t, "/admin/cuentas?q=zzzz"), 200, "Ninguna cuenta cumple eso")
	expect(t, e.get(t, "/admin/organizaciones"), 200, "Equipo", "dueños", "1 miembro")
	expect(t, e.get(t, "/admin/organizaciones/equipo"), 200, "Ana", "Abrir la organización", "Dueño")
	if w := e.get(t, "/admin/organizaciones/no-existe"); w.Code != 404 {
		t.Errorf("organización inexistente: %d", w.Code)
	}

	// Un POST sin origen no entra.
	r := httptest.NewRequest(http.MethodPost, origin+"/admin/cuentas/beto/desactivar", strings.NewReader(""))
	r.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("POST sin origen: %d", rec.Code)
	}
	if u, _ := e.q.GetUserByHandle(ctx, "beto"); u.DisabledAt.Valid {
		t.Fatal("un POST sin origen desactivó una cuenta")
	}

	// Desactivar: vuelve a la lista con aviso; la sesión de Beto deja de valer.
	w := e.cpost(t, "/admin/cuentas/beto/desactivar", url.Values{"volver": {"/admin/cuentas?q=beto"}})
	if w.Code != 303 || w.Header().Get("Location") != "/admin/cuentas?q=beto" {
		t.Fatalf("desactivar: %d %s", w.Code, w.Header().Get("Location"))
	}
	if u, _ := e.q.GetUserByHandle(ctx, "beto"); !u.DisabledAt.Valid {
		t.Fatal("Beto sigue activo")
	}
	e2 := *e
	e2.cookie = betoCookie
	if w := e2.get(t, "/ajustes/perfil"); w.Code == 200 {
		t.Errorf("una cuenta desactivada no entra: %d", w.Code)
	}
	expect(t, e.get(t, "/admin/cuentas?estado=desactivada"), 200, "Beto Mora", "Reactivar")
	// «volver» solo acepta la lista de cuentas.
	if w := e.cpost(t, "/admin/cuentas/beto/reactivar", url.Values{"volver": {"https://malo.example/"}}); w.Header().Get("Location") != "/admin/cuentas" {
		t.Errorf("redirección abierta: %s", w.Header().Get("Location"))
	}
	if u, _ := e.q.GetUserByHandle(ctx, "beto"); u.DisabledAt.Valid {
		t.Fatal("Beto sigue desactivado")
	}
	// No se desactiva a sí misma: vuelve con un aviso y no cambia nada.
	w = e.cpost(t, "/admin/cuentas/ana/desactivar", nil)
	if w.Code != 303 {
		t.Fatalf("auto-desactivación: %d", w.Code)
	}
	aviso := ""
	for _, c := range w.Result().Cookies() {
		if c.Name == "jighub_aviso" {
			raw, _ := base64.RawURLEncoding.DecodeString(c.Value)
			aviso = string(raw)
		}
	}
	if !strings.Contains(aviso, "No puedes desactivar tu propia cuenta") {
		t.Errorf("aviso de la auto-desactivación: %q", aviso)
	}
	if u, _ := e.q.GetUserByHandle(ctx, "ana"); u.DisabledAt.Valid {
		t.Fatal("Ana se desactivó a sí misma")
	}
	// Administrador: dar y quitar el cargo.
	expect(t, e.cpost(t, "/admin/cuentas/beto/administrador", url.Values{"cargo": {"dar"}}), 303)
	if u, _ := e.q.GetUserByHandle(ctx, "beto"); !u.IsInstanceAdmin {
		t.Fatal("Beto debería administrar")
	}
	expect(t, e.cpost(t, "/admin/cuentas/beto/administrador", url.Values{"cargo": {"quitar"}}), 303)
	if u, _ := e.q.GetUserByHandle(ctx, "beto"); u.IsInstanceAdmin {
		t.Fatal("Beto ya no debería administrar")
	}
	// Rotar claves deja el evento.
	expect(t, e.cpost(t, "/admin/claves/rotar", nil), 303)
	expect(t, e.get(t, "/admin/auditoria?accion=signing_key.rotated"), 200, "Rotó la clave de firma")
	expect(t, e.get(t, "/admin/auditoria?accion=user.disabled"), 200, "Desactivó una cuenta")
}
