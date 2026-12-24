package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/social"
)

// proveedorLento es el falso, tardando lo que tarda uno de verdad y contando los códigos que se cambian.
type proveedorLento struct {
	proveedorFalso
	codes   *atomic.Int32
	release chan struct{}
}

func (p proveedorLento) Profile(ctx context.Context, redirect, code string, st social.State) (social.Profile, error) {
	p.codes.Add(1)
	<-p.release
	return p.proveedorFalso.Profile(ctx, redirect, code, st)
}

// Dos peticiones seguidas al retorno: una sola entrada, un solo canje del código y la misma respuesta para las dos.
func TestEntrarConGitHubDosVueltasSeguidas(t *testing.T) {
	p := newPuerta(t, "open", false, true)
	codes, release := &atomic.Int32{}, make(chan struct{})
	p.srv.SetSocialForTest(proveedorLento{codes: codes, release: release})

	start := p.send(t, "/entrar/github", url.Values{})
	to, err := url.Parse(strings.TrimPrefix(start.Header().Get("Refresh"), "0;url="))
	if start.Code != 200 || err != nil {
		t.Fatalf("empezar: %d %v", start.Code, err)
	}
	cer := cookieOf(start, auth.CeremonyCookie)
	back := "/entrar/github/retorno?code=c&state=" + url.QueryEscape(to.Query().Get("state"))
	get := func(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, origin+path, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		p.h.ServeHTTP(w, r)
		return w
	}

	var got [2]*httptest.ResponseRecorder
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = get(back, cer)
		}()
		time.Sleep(300 * time.Millisecond)
	}
	close(release)
	wg.Wait()
	got3 := get(back, cer) // la que llega justo después de terminar, todavía sin la sesión

	session := cookieOf(got[0], auth.CookieName)
	if session == nil || got[0].Code != 303 {
		t.Fatalf("la primera entra: %d %s", got[0].Code, got[0].Header().Get("Location"))
	}
	for _, w := range []*httptest.ResponseRecorder{got[1], got3} {
		c := cookieOf(w, auth.CookieName)
		if w.Code != 303 || w.Header().Get("Location") != got[0].Header().Get("Location") || c == nil || c.Value != session.Value {
			t.Fatalf("la repetida recibe lo mismo: %d %s", w.Code, w.Header().Get("Location"))
		}
	}
	if codes.Load() != 1 || p.cuenta(t, `SELECT count(*) FROM sessions WHERE user_id IN (SELECT user_id FROM identities WHERE subject = '4242')`) != 1 {
		t.Fatalf("un canje y una sesión: %d canjes", codes.Load())
	}

	// Con otro state no es la misma petición: se rechaza.
	if w := get("/entrar/github/retorno?code=c&state=otro", cer); w.Header().Get("Location") != "/entrar" || cookieOf(w, auth.CookieName) != nil {
		t.Fatalf("state ajeno: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Con la sesión ya guardada y la ceremonia gastada: a su destino, sin error ni sesión nueva.
	p.srv.ForgetReturnsForTest()
	if w := get(back, session); w.Header().Get("Location") != "/proyectos" || cookieOf(w, auth.CookieName) != nil {
		t.Fatalf("con sesión: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Pasados los segundos, la cookie de la ceremonia sola no entra.
	if w := get(back, cer); w.Header().Get("Location") != "/entrar" || cookieOf(w, auth.CookieName) != nil {
		t.Fatalf("ceremonia gastada: %d %s", w.Code, w.Header().Get("Location"))
	}
}
