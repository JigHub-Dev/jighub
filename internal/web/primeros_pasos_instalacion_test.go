package web_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"jighub/internal/config"
	"jighub/internal/store"
)

const installPage = "/admin/primeros-pasos"

// installDone dice si el punto sale marcado como hecho; falla si no está en la página.
func installDone(t *testing.T, page, key string) bool {
	t.Helper()
	m := regexp.MustCompile(`<li class="([^"]*)" data-paso="` + key + `"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("falta el punto %q", key)
	}
	return strings.Contains(m[1], "bv-paso-hecho")
}

func makeAdmin(t *testing.T, e *env) {
	t.Helper()
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
}

func TestPrimerosPasosDeInstalacionPermisos(t *testing.T) {
	e := newEnv(t)
	if w := e.get(t, installPage); w.Code == http.StatusOK {
		t.Fatalf("sin sesión: %d", w.Code)
	}
	e.login(t)
	if w := e.get(t, installPage); w.Code != http.StatusNotFound {
		t.Fatalf("sin administrar: %d", w.Code)
	}
	w := e.cpost(t, installPage, url.Values{"aviso": {"ocultar"}})
	if w.Code != http.StatusNotFound || len(w.Result().Cookies()) != 0 {
		t.Fatalf("POST sin administrar: %d %v", w.Code, w.Result().Cookies())
	}
	makeAdmin(t, e)
	expect(t, e.get(t, installPage), 200, "Primeros pasos")
}

func TestPrimerosPasosDeInstalacionSeMarcan(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JIGHUB_BACKUP_STATUS_DIR", "")
	e := newEnv(t)
	e.login(t)
	makeAdmin(t, e)

	b := expect(t, e.get(t, installPage), 200, "2 de 7", "JIGHUB_BASE_URL", "JIGHUB_SMTP_ADDR", "JIGHUB_BACKUP_STATUS_DIR", `href="/ajustes/seguridad"`, `href="/admin/respaldos"`, `href="/orgs/equipo/miembros"`)
	for key, want := range map[string]bool{"direccion": false, "acceso": false, "correo": false, "respaldos": false, "motor": true, "proyecto": true, "invitaciones": false} {
		if got := installDone(t, b, key); got != want {
			t.Errorf("%s: hecho %v, se esperaba %v", key, got, want)
		}
	}

	e.sql(t, `INSERT INTO user_totp (user_id, secret_sealed, confirmed_at) SELECT id, '\x00', now() FROM users WHERE handle = 'ana'`)
	e.srv.SetMail(true)
	t.Setenv("JIGHUB_BACKUP_STATUS_DIR", dir)
	mark := filepath.Join(dir, "last_success")
	old := strconv.FormatInt(time.Now().Add(-48*time.Hour).Unix(), 10)
	if err := os.WriteFile(mark, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if installDone(t, body(e.get(t, installPage)), "respaldos") {
		t.Error("un respaldo de hace dos días cuenta como hecho")
	}
	if err := os.WriteFile(mark, []byte(strconv.FormatInt(time.Now().Unix(), 10)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"}); err != nil {
		t.Fatal(err)
	}
	b = body(e.get(t, installPage))
	for _, key := range []string{"acceso", "correo", "respaldos", "invitaciones"} {
		if !installDone(t, b, key) {
			t.Errorf("%s: sigue pendiente", key)
		}
	}

	lastJigd.mu.Lock()
	lastJigd.down = true
	lastJigd.mu.Unlock()
	if installDone(t, body(e.get(t, installPage)), "motor") {
		t.Error("jigd caído y el punto sale hecho")
	}
}

func TestPrimerosPasosDeInstalacionSinProyectos(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.SyncAll = false })
	e.login(t)
	makeAdmin(t, e)
	if installDone(t, body(e.get(t, installPage)), "proyecto") {
		t.Error("sin proyectos y el punto sale hecho")
	}
}

func TestPrimerosPasosDeInstalacionConTLS(t *testing.T) {
	e := newEnvTLS(t)
	e.loginTLS(t)
	makeAdmin(t, e)
	r := httptest.NewRequest(http.MethodGet, tlsOrigin+installPage, nil)
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if b := expect(t, w, 200); !installDone(t, b, "direccion") {
		t.Error("con https público el punto sigue pendiente")
	}
}

func TestPrimerosPasosDeInstalacionSinSecretos(t *testing.T) {
	dir := t.TempDir()
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	secrets := []string{key, "marcador-secreto-github", "marcador-secreto-google", "marcador-motor", "marcador-smtp", dir}
	t.Setenv("JIGHUB_BACKUP_STATUS_DIR", dir)
	t.Setenv("JIGHUB_SMTP_ADDR", "marcador-smtp.ejemplo:587")
	t.Setenv("JIGHUB_SMTP_PASSWORD", "marcador-smtp-clave")
	e := newEnv(t, func(c *config.Config) {
		c.SecretKey = key
		c.GitHub = config.OAuthApp{ClientID: "id", ClientSecret: "marcador-secreto-github"}
		c.Google = config.OAuthApp{ClientID: "id", ClientSecret: "marcador-secreto-google"}
		c.JigdURL = "https://usuario:marcador-motor@motor.example.com"
	})
	e.login(t)
	makeAdmin(t, e)
	for _, p := range []string{installPage, "/admin"} {
		b := expect(t, e.get(t, p), 200)
		for _, s := range secrets {
			if strings.Contains(b, s) {
				t.Errorf("%s enseña %q", p, s)
			}
		}
	}
}

func TestPrimerosPasosDeInstalacionSeOculta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	makeAdmin(t, e)
	expect(t, e.get(t, "/admin"), 200, `id="ad-pasos-t"`, `href="/admin/primeros-pasos"`)

	w := e.cpost(t, installPage, url.Values{"aviso": {"ocultar"}, "volver": {"/admin"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin" {
		t.Fatalf("ocultar: %d %q", w.Code, w.Header().Get("Location"))
	}
	var hidden *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "jighub_admin_pasos" {
			hidden = c
		}
	}
	if hidden == nil {
		t.Fatal("no dejó la cookie")
	}
	for p, want := range map[string]string{"/admin": "Base de datos", installPage: "Volver a mostrar"} {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+p, nil)
		r.AddCookie(e.cookie)
		r.AddCookie(hidden)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		if b := expect(t, rec, 200, want); strings.Contains(b, `id="ad-pasos-t"`) {
			t.Errorf("%s sigue enseñando el aviso", p)
		}
	}
	// Volver a un sitio de fuera no se admite.
	w = e.cpost(t, installPage, url.Values{"aviso": {"mostrar"}, "volver": {"https://malo.example/"}})
	if w.Header().Get("Location") != installPage {
		t.Errorf("volver: %q", w.Header().Get("Location"))
	}
}

func TestPrimerosPasosDeInstalacionEnLaNube(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t)
	makeAdmin(t, e)
	b := expect(t, e.get(t, installPage), 200)
	for _, key := range []string{"direccion", "proyecto", "invitaciones"} {
		if strings.Contains(b, `data-paso="`+key+`"`) {
			t.Errorf("en la nube sale %q", key)
		}
	}
	for _, key := range []string{"acceso", "correo", "respaldos", "motor"} {
		installDone(t, b, key)
	}
}
