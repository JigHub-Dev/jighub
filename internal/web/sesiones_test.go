package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/store"
)

const (
	uaFirefoxWin = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:132.0) Gecko/20100101 Firefox/132.0"
	uaSafariIOS  = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
)

func (e *env) sessionIDs(t *testing.T, user uuid.UUID) []string {
	t.Helper()
	rows, err := e.pl.Query(context.Background(), `SELECT id::text FROM sessions WHERE user_id = $1 ORDER BY created_at`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

func (e *env) alive(tok string) bool {
	_, err := e.service.UserFor(context.Background(), tok)
	return err == nil
}

func TestPantallaDeSesiones(t *testing.T) {
	e := newEnv(t)
	if w := e.get(t, "/ajustes/sesiones"); w.Code != http.StatusSeeOther {
		t.Fatalf("sin sesión manda a entrar: %d", w.Code)
	}
	e.login(t)
	ana := mustUser(t, e, "ana")
	expect(t, e.get(t, "/ajustes/sesiones"), 200, "Sesiones activas", "Esta sesión", "No tienes otras sesiones abiertas", "/ajustes/sesiones\"")

	// Una segunda sesión desde otro dispositivo aparece con su etiqueta, su IP y un botón para cerrarla.
	other, err := e.service.NewSession(context.Background(), ana.ID, auth.Client{UserAgent: uaFirefoxWin, IP: "198.51.100.7"})
	if err != nil {
		t.Fatal(err)
	}
	// Mientras no haya mirado la pantalla, el shell avisa del acceso nuevo en cualquier página.
	b := expect(t, e.get(t, "/ajustes/perfil"), 200, "Se entró a tu cuenta desde un dispositivo nuevo: Firefox 132 en Windows", "Revisar sesiones", `href="/ajustes/sesiones"`)
	if strings.Count(b, "Revisar sesiones") != 1 {
		t.Errorf("el aviso sale una vez por página")
	}
	// Un enlace de fuera enseña la lista pero no da el aviso por visto.
	expect(t, e.get(t, "/ajustes/sesiones"), 200, "Dispositivo nuevo")
	b = expect(t, e.clickGet(t, "/ajustes/sesiones"), 200, "Firefox 132 en Windows", "198.51.100.7", "Dispositivo nuevo", "Cerrar todas las demás", "/cerrar")
	if strings.Contains(b, "Revisar sesiones") {
		t.Error("en la propia pantalla de sesiones no se repite el aviso")
	}
	// Ya visto: ni el aviso del shell ni la marca vuelven.
	if b := body(e.get(t, "/ajustes/perfil")); strings.Contains(b, "Revisar sesiones") {
		t.Error("el aviso visto no vuelve")
	}
	if b := body(e.get(t, "/ajustes/sesiones")); strings.Contains(b, "Dispositivo nuevo") {
		t.Error("la marca de dispositivo nuevo se muestra una vez")
	}

	// La sesión del dispositivo nuevo no ve su propio aviso.
	ownCookie := e.cookie
	e.cookie = &http.Cookie{Name: auth.CookieName, Value: other}
	if _, err := e.pl.Exec(context.Background(), `UPDATE login_alerts SET seen_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if b := body(e.get(t, "/ajustes/perfil")); strings.Contains(b, "Revisar sesiones") {
		t.Error("quien entra desde el dispositivo nuevo no recibe su propio aviso")
	}
	e.cookie = ownCookie
}

func TestCerrarSesionesDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	own := e.cookie
	phone, _ := e.service.NewSession(ctx, ana.ID, auth.Client{UserAgent: uaSafariIOS, IP: "198.51.100.7"})
	desk, _ := e.service.NewSession(ctx, ana.ID, auth.Client{UserAgent: uaFirefoxWin, IP: "203.0.113.5"})
	ids := e.sessionIDs(t, ana.ID)
	if len(ids) != 3 {
		t.Fatalf("tres sesiones: %v", ids)
	}

	// Cerrar una concreta.
	var phoneID string
	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM sessions WHERE user_agent = $1`, uaSafariIOS).Scan(&phoneID); err != nil {
		t.Fatal(err)
	}
	w := e.cpost(t, "/ajustes/sesiones/"+phoneID+"/cerrar", url.Values{})
	expect(t, w, 303)
	if loc := w.Header().Get("Location"); loc != "/ajustes/sesiones" {
		t.Errorf("vuelve a la lista: %q", loc)
	}
	if e.alive(phone) || !e.alive(desk) || !e.alive(own.Value) {
		t.Fatalf("solo se cerró el móvil: móvil=%v escritorio=%v propia=%v", e.alive(phone), e.alive(desk), e.alive(own.Value))
	}
	// Un identificador inventado o mal escrito no hace nada ni rompe.
	expect(t, e.cpost(t, "/ajustes/sesiones/"+uuid.NewString()+"/cerrar", url.Values{}), 303)
	expect(t, e.cpost(t, "/ajustes/sesiones/no-es-un-uuid/cerrar", url.Values{}), 303)

	// Cerrar todas las demás deja la propia.
	expect(t, e.cpost(t, "/ajustes/sesiones/cerrar-otras", url.Values{}), 303)
	if e.alive(desk) || !e.alive(own.Value) {
		t.Fatalf("quedó solo la propia: escritorio=%v propia=%v", e.alive(desk), e.alive(own.Value))
	}
	expect(t, e.get(t, "/ajustes/sesiones"), 200, "No tienes otras sesiones abiertas", "no para a tus agentes", `href="/ajustes/agentes"`)
	// Donde se cierran sesiones se dice que los agentes siguen, y dónde pararlos.
	for _, p := range []string{"/ajustes/seguridad", "/ajustes/maquinas"} {
		expect(t, e.get(t, p), 200, "no para a tus agentes", `href="/ajustes/agentes"`)
	}

	// Cerrar la propia sesión es salir: se borra la cookie y se va a entrar.
	own0 := e.sessionIDs(t, ana.ID)[0]
	w = e.cpost(t, "/ajustes/sesiones/"+own0+"/cerrar", url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" || e.alive(own.Value) {
		t.Fatalf("cerrar la propia: %d %q", w.Code, w.Header().Get("Location"))
	}
	actions := map[string]int{}
	rows, err := e.pl.Query(ctx, `SELECT action FROM audit_events WHERE actor_id = $1`, ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions[a]++
	}
	rows.Close()
	if actions["auth.session.revoked"] != 2 || actions["auth.session.revoked_others"] != 1 || actions["auth.login.new_device"] != 2 {
		t.Errorf("auditoría de sesiones: %v", actions)
	}
}

func TestNoSePuedeCerrarLaSesionDeOtraPersona(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	tokBeto, err := e.service.NewSession(ctx, beto.ID, auth.Client{UserAgent: uaSafariIOS, IP: "198.51.100.7"})
	if err != nil {
		t.Fatal(err)
	}
	betoID := e.sessionIDs(t, beto.ID)[0]
	expect(t, e.cpost(t, "/ajustes/sesiones/"+betoID+"/cerrar", url.Values{}), 303)
	if !e.alive(tokBeto) {
		t.Fatal("Ana cerró la sesión de Beto")
	}
	// Su lista no la enseña.
	if b := body(e.get(t, "/ajustes/sesiones")); strings.Contains(b, betoID) || strings.Contains(b, "Safari 17 en iOS") {
		t.Error("la lista de Ana muestra una sesión de Beto")
	}
	// Y «cerrar las demás» de Ana tampoco la toca.
	expect(t, e.cpost(t, "/ajustes/sesiones/cerrar-otras", url.Values{}), 303)
	if !e.alive(tokBeto) {
		t.Fatal("«cerrar las demás» de Ana cerró la sesión de Beto")
	}
}

func TestCerrarSesionesExigeOrigen(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := mustUser(t, e, "ana")
	id := e.sessionIDs(t, ana.ID)[0]
	for _, p := range []string{"/ajustes/sesiones/" + id + "/cerrar", "/ajustes/sesiones/cerrar-otras"} {
		r := httptest.NewRequest(http.MethodPost, origin+p, strings.NewReader(""))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(e.cookie)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("POST %s sin origen: %d", p, w.Code)
		}
		r = httptest.NewRequest(http.MethodPost, origin+p, strings.NewReader(""))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://malo.example")
		r.AddCookie(e.cookie)
		w = httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("POST %s con otro origen: %d", p, w.Code)
		}
	}
	if !e.alive(e.cookie.Value) {
		t.Fatal("un POST rechazado no cierra nada")
	}
}

func TestRevocarTokensAlCerrarSesiones(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := mustUser(t, e, "ana")
	nuevo := func(nombre string) {
		e.sql(t, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at)
			VALUES ($1, $2, 'p', sha256(convert_to($2, 'UTF8')), '{project.read}', now() + interval '1 day')`, ana.ID, nombre)
	}
	vivos := func() int { return e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL`) }
	nuevo("uno")

	expect(t, e.get(t, "/ajustes/sesiones"), 200, `name="revocar" value="1" checked`, "Ahora mismo: 1 token,", "jig login")
	expect(t, e.cpost(t, "/ajustes/sesiones/cerrar-otras", url.Values{}), 303)
	if vivos() != 1 {
		t.Fatal("desmarcado no revoca")
	}
	expect(t, e.cpost(t, "/ajustes/sesiones/cerrar-otras", url.Values{"revocar": {"1"}}), 303)
	if vivos() != 0 {
		t.Fatal("marcado revoca")
	}

	e.cookie = e.loginAs(t, "ana")
	nuevo("dos")
	expect(t, e.get(t, "/ajustes/seguridad"), 200, "Asegurar la cuenta", `name="revocar" value="1" checked`)
	expect(t, e.cpost(t, "/ajustes/seguridad/asegurar", url.Values{}), 303)
	if vivos() != 1 {
		t.Fatal("asegurar desmarcado no revoca")
	}
	expect(t, e.cpost(t, "/ajustes/seguridad/asegurar", url.Values{"revocar": {"1"}}), 303)
	if vivos() != 0 || !e.alive(e.cookie.Value) {
		t.Fatal("asegurar marcado revoca y deja la sesión actual")
	}
}
