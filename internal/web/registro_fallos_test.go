package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/social"
	"jighub/internal/store"
)

// Un intento con GitHub sale en el registro solo si la identidad que verificó el proveedor está vinculada a la cuenta: el mismo
// correo no basta, y nadie más lo ve.
func TestRegistroIntentosFallidosConProveedor(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.srv.SetSocialForTest(proveedorFalso{}) // siempre la identidad 4242, correo nora@example.com
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	e.sql(t, `UPDATE users SET email = 'nora@example.com' WHERE id = $1`, ana.ID)

	n := 0
	enter := func() {
		t.Helper()
		n++
		ip := fmt.Sprintf("198.51.100.%d:4000", n)
		r := httptest.NewRequest(http.MethodPost, origin+"/entrar/github", strings.NewReader(""))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.RemoteAddr = ip
		start := httptest.NewRecorder()
		e.h.ServeHTTP(start, r)
		to, err := url.Parse(strings.TrimPrefix(start.Header().Get("Refresh"), "0;url="))
		if start.Code != 200 || err != nil {
			t.Fatalf("empezar: %d %v", start.Code, err)
		}
		r = httptest.NewRequest(http.MethodGet, origin+"/entrar/github/retorno?code=c&state="+url.QueryEscape(to.Query().Get("state")), nil)
		r.RemoteAddr = ip
		r.AddCookie(cookieOf(start, auth.CeremonyCookie))
		back := httptest.NewRecorder()
		e.h.ServeHTTP(back, r)
		if back.Code != http.StatusSeeOther || back.Header().Get("Location") != "/entrar" || cookieOf(back, auth.CookieName) != nil {
			t.Fatalf("debía rechazarse: %d %s", back.Code, back.Header().Get("Location"))
		}
		wait, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if !e.srv.Wait(wait) {
			t.Fatal("no terminó de anotar")
		}
	}
	lines := func() int {
		t.Helper()
		var c int
		if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = $1`, audit.AccountLoginFailed).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}

	enter() // sin vincular: coincide el correo y nada más
	if c := lines(); c != 0 {
		t.Fatalf("se atribuyó un intento por el correo: %d", c)
	}

	email := "nora@example.com"
	if _, err := e.q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: ana.ID, Provider: social.GitHub, Subject: "4242", Login: "nora",
		Email: &email, EmailVerified: true, DisplayName: "Nora"}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE users SET disabled_at = now() WHERE id = $1`, ana.ID)
	for range 5 {
		enter()
	}
	if c := lines(); c != 3 {
		t.Fatalf("el tope por hora: %d líneas", c)
	}
	e.sql(t, `UPDATE users SET disabled_at = NULL WHERE id = $1`, ana.ID)
	for _, path := range []string{"/ajustes/registro", "/ajustes/registro.csv", "/ajustes/registro?tipo=entradas"} {
		expect(t, e.get(t, path), 200, "Intento de entrada fallido", "sin identificar", "GitHub", "la cuenta está desactivada", "198.51.100.2")
	}

	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "beto")
	if b := expect(t, e.get(t, "/ajustes/registro"), 200); strings.Contains(b, "Intento de entrada fallido") {
		t.Error("Beto ve los intentos contra la cuenta de Ana")
	}
}
