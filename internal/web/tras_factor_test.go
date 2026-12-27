package web_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/store"
	"jighub/internal/totp"
)

const (
	cookieTrasFactor = "jighub_tras_factor"
	seguirAdonde     = "Continuar adonde ibas"
	gastadoUno       = "Usaste un código de recuperación, que ya no sirve. Te quedan"
)

// sinFactor crea una cuenta de la organización sin passkey ni dos pasos y deja el navegador con su sesión.
func sinFactor(t *testing.T, p *puerta, handle string) store.User {
	t.Helper()
	ctx := context.Background()
	u, err := p.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: mustOrg(t, p.env).ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	p.sessionFor(t, u.ID)
	p.jar[auth.CookieName] = p.cookie
	return u
}

// activar da de alta los dos pasos con el navegador de la puerta y devuelve la página de los códigos.
func activar(t *testing.T, p *puerta) string {
	t.Helper()
	expect(t, p.send(t, "/ajustes/dos-pasos/iniciar", nil), http.StatusSeeOther)
	m := claveRe.FindStringSubmatch(expect(t, p.visit(t, "/ajustes/dos-pasos"), 200, "Configura tu app"))
	if m == nil {
		t.Fatal("no apareció la clave")
	}
	secret, err := totp.DecodeSecret(m[1])
	if err != nil {
		t.Fatal(err)
	}
	return expect(t, p.send(t, "/ajustes/dos-pasos/confirmar", url.Values{"codigo": {totp.Code(secret, totp.Step(time.Now()))}}), 200, "Tus códigos de recuperación")
}

func TestTrasElMuroDeDosPasosSeVuelveAdondeSeIba(t *testing.T) {
	p := newPuerta(t, "open", false, true)
	if err := p.q.SetOrgStrongAuth(context.Background(), store.SetOrgStrongAuthParams{ID: mustOrg(t, p.env).ID, RequireStrongAuth: true}); err != nil {
		t.Fatal(err)
	}
	const destino = "/orgs/equipo/proyectos"
	const enlace = `href="` + destino + `"`
	muro := func() {
		t.Helper()
		expect(t, p.visit(t, destino), http.StatusForbidden, "Esta organización exige verificación en dos pasos")
	}

	t.Run("con passkey", func(t *testing.T) {
		sinFactor(t, p, "beto")
		muro()
		if p.jar[cookieTrasFactor] == nil {
			t.Fatal("no se recordó adónde iba")
		}
		muro() // recordar no abre nada
		w := register(t, p, "/ajustes/seguridad/passkey/inicio", "/ajustes/seguridad/passkey/fin", nil)
		var out struct{ Redirect string }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != 200 || out.Redirect != destino {
			t.Fatalf("tras la passkey: %d %s", w.Code, w.Body.String())
		}
		if p.jar[cookieTrasFactor] != nil {
			t.Error("la dirección se usa una sola vez")
		}
		expect(t, p.visit(t, destino), 200)
		// Sin nada recordado, otra passkey se queda en Seguridad.
		w = register(t, p, "/ajustes/seguridad/passkey/inicio", "/ajustes/seguridad/passkey/fin", nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"/ajustes/seguridad"`) {
			t.Fatalf("sin muro antes: %d %s", w.Code, w.Body.String())
		}
	})
	t.Run("con la app de códigos", func(t *testing.T) {
		clear(p.jar)
		sinFactor(t, p, "carla")
		muro()
		page := activar(t, p)
		if !strings.Contains(page, seguirAdonde) || !strings.Contains(page, enlace) {
			t.Fatalf("falta el enlace para seguir: %.600s", page)
		}
		if p.jar[cookieTrasFactor] != nil {
			t.Error("la dirección se usa una sola vez")
		}
		expect(t, p.visit(t, destino), 200)
	})
	t.Run("lo de otra cuenta no vale", func(t *testing.T) {
		clear(p.jar)
		sinFactor(t, p, "dani")
		muro()
		sinFactor(t, p, "eva") // mismo navegador, otra cuenta
		if page := activar(t, p); strings.Contains(page, seguirAdonde) {
			t.Fatal("no se ofrece la dirección que pidió otra cuenta")
		}
		if p.jar[cookieTrasFactor] != nil {
			t.Error("y se borra")
		}
	})
	t.Run("nunca fuera de jighub", func(t *testing.T) {
		clear(p.jar)
		u := sinFactor(t, p, "fede")
		for _, fuera := range []string{"//otro.test/x", "https://otro.test/x", "/\\otro.test"} {
			p.jar[cookieTrasFactor] = &http.Cookie{Name: cookieTrasFactor, Value: base64.RawURLEncoding.EncodeToString([]byte(u.ID.String() + " " + fuera))}
			w := register(t, p, "/ajustes/seguridad/passkey/inicio", "/ajustes/seguridad/passkey/fin", nil)
			if w.Code != 200 || strings.Contains(w.Body.String(), "otro.test") || !strings.Contains(w.Body.String(), `"/ajustes/seguridad"`) {
				t.Fatalf("%q: %d %s", fuera, w.Code, w.Body.String())
			}
		}
	})
	t.Run("un trozo de página no se recuerda", func(t *testing.T) {
		clear(p.jar)
		sinFactor(t, p, "gabi")
		r := httptest.NewRequest(http.MethodGet, origin+destino, nil)
		r.Header.Set("HX-Request", "true")
		expect(t, p.do(t, r), http.StatusForbidden)
		if p.jar[cookieTrasFactor] != nil {
			t.Fatal("un fragmento no es adonde volver")
		}
	})
}

func TestAlGastarUnCodigoDeRecuperacionSeDicenLosQueQuedan(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	secret, codes := e.activarTOTP(t)

	reto := func() {
		t.Helper()
		e.cookie = nil
		link, err := e.service.RecoveryLink(context.Background(), origin)
		if err != nil {
			t.Fatal(err)
		}
		if e.cookie = cookieOf(e.useLink(t, link), "jighub_2fa"); e.cookie == nil {
			t.Fatal("falta el reto")
		}
	}
	// Con la app no se gasta ningún código: no hay aviso.
	reto()
	w := e.cpost(t, "/entrar/verificar", url.Values{"codigo": {totp.Code(secret, totp.Step(time.Now())+1)}})
	goesTo(t, w, "/")
	e.cookie = cookieOf(w, auth.CookieName)
	if b := expect(t, e.getAfter(t, "/", w), 200); strings.Contains(b, gastadoUno) {
		t.Fatal("con la app no se avisa de códigos")
	}

	reto()
	w = e.cpost(t, "/entrar/verificar", url.Values{"codigo": {codes[0]}})
	goesTo(t, w, "/")
	e.cookie = cookieOf(w, auth.CookieName)
	b := expect(t, e.getAfter(t, "/", w), 200, gastadoUno+" 9.", `href="/ajustes/dos-pasos"`, "Ir a la verificación en dos pasos")
	for _, c := range codes {
		if strings.Contains(b, c) {
			t.Fatal("el aviso no enseña códigos")
		}
	}

	// El código gastado no vale otra vez, y el rechazo no cuenta lo que queda.
	reto()
	w = e.cpost(t, "/entrar/verificar", url.Values{"codigo": {codes[0]}})
	if b := expect(t, w, http.StatusUnauthorized); strings.Contains(b, gastadoUno) || cookieOf(w, "jighub_aviso") != nil {
		t.Fatal("un código rechazado no avisa de cuántos quedan")
	}

	// También al confirmar que eres tú.
	e.cookie = e.sesionSinConfirmar(t, "ana")
	w = e.cpost(t, "/ajustes/confirmar", url.Values{"codigo": {codes[1]}, "volver": {"/ajustes/tokens"}})
	goesTo(t, w, "/ajustes/tokens")
	e.cookie = cookieOf(w, auth.CookieName)
	expect(t, e.getAfter(t, "/ajustes/tokens", w), 200, gastadoUno+" 8.")
}
