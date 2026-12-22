package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/sso/samltest"
	"jighub/internal/store"
)

// Vincular el SSO de una organización da a quien administra su proveedor la entrada a la cuenta: ningún enlace puede hacerlo.

var cuentaRe = regexp.MustCompile(`name="cuenta" value="([0-9a-f-]{36})"`)

// pantalla abre start y comprueba que sale «Vincular» sin ir al proveedor; devuelve lo que manda su botón.
func (e *ssoEnv) pantalla(t *testing.T, start string, cookies ...*http.Cookie) url.Values {
	t.Helper()
	w := e.do(t, http.MethodGet, start, nil, cookies...)
	body := expect(t, w, http.StatusOK, "podrá entrar en tu cuenta", "Vincular y continuar", "Cancelar")
	if w.Header().Get("Location") != "" || w.Header().Get("Refresh") != "" || cookieOf(w, auth.CeremonyCookie) != nil {
		t.Fatalf("%s: la pantalla no empieza ninguna entrada", start)
	}
	m := cuentaRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("la pantalla no dice con qué cuenta está")
	}
	return url.Values{"cuenta": {m[1]}}
}

// hacia devuelve a qué proveedor manda una respuesta, sea la redirección de un GET o la página de salida de un POST.
func hacia(t *testing.T, w *httptest.ResponseRecorder) (string, *http.Cookie) {
	t.Helper()
	loc := w.Header().Get("Location")
	if loc == "" {
		loc = salida(t, w)
	}
	cer := cookieOf(w, auth.CeremonyCookie)
	if cer == nil {
		t.Fatalf("no empezó la entrada: %d %s", w.Code, loc)
	}
	return loc, cer
}

// vincular pulsa «Vincular» en la pantalla de la entrada OIDC y vuelve del proveedor.
func (e *ssoEnv) vincular(t *testing.T, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	form := e.pantalla(t, "/sso/"+ssoRef+"/entrar", cookies...)
	loc, cer := hacia(t, e.do(t, http.MethodPost, "/sso/"+ssoRef+"/vincular", form, cookies...))
	back, err := url.Parse(e.idp.Authorize(t, loc))
	if err != nil {
		t.Fatal(err)
	}
	return e.do(t, http.MethodGet, back.RequestURI(), nil, append(cookies, cer)...)
}

// contestar responde a la petición SAML de loc y la entrega al ACS.
func (e *samlEnv) contestar(t *testing.T, loc, quien string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := e.saml.ReadRequest(t, loc, nil)
	o := samltest.Options{ACS: samlACS, SPEntityID: samlSP, InResponseTo: req.ID, Sign: samltest.SignAssertion, NameID: quien, Email: quien}
	return e.deliver(t, e.saml.Response(t, o), req.RelayState, cookies...)
}

// vinculo es lo que cambia entre OIDC y SAML. `quien` es el correo con el que el proveedor identifica a la persona.
type vinculo struct {
	*ssoEnv
	entrar string
	volver func(t *testing.T, loc, quien string, cookies ...*http.Cookie) *httptest.ResponseRecorder
}

func TestSSOVincularPideConsentimiento(t *testing.T) {
	for nombre, armar := range map[string]func(t *testing.T) vinculo{
		"oidc": func(t *testing.T) vinculo {
			e := newSSOEnv(t)
			e.arm(t)
			return vinculo{ssoEnv: e, entrar: "/sso/" + ssoRef + "/entrar", volver: func(t *testing.T, loc, quien string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
				e.idp.Subject, e.idp.Claims["email"] = quien, quien
				back, err := url.Parse(e.idp.Authorize(t, loc))
				if err != nil {
					t.Fatal(err)
				}
				return e.do(t, http.MethodGet, back.RequestURI(), nil, cookies...)
			}}
		},
		"saml": func(t *testing.T) vinculo {
			e := newSAMLEnv(t)
			e.arm(t)
			return vinculo{ssoEnv: e.ssoEnv, entrar: "/sso/" + ssoRef + "/saml/entrar", volver: e.contestar}
		},
	} {
		t.Run(nombre, func(t *testing.T) {
			v := armar(t)
			provider := auth.SSOProvider(v.conn(t).ID)
			u := v.addUser(t, "beto", "reader", false)
			// Con algo con qué confirmar quién es (sin ningún factor no hay nada que confirmar).
			if _, err := v.q.CreateIdentity(context.Background(), store.CreateIdentityParams{UserID: u.ID, Provider: "github", Subject: "gh-beto", Login: "beto"}); err != nil {
				t.Fatal(err)
			}
			beto := v.loginAs(t, "beto")
			sacar := func() {
				if _, err := v.pl.Exec(context.Background(), `DELETE FROM org_members WHERE user_id = $1`, u.ID); err != nil {
					t.Fatal(err)
				}
			}
			ligadas := func() int {
				return v.count(t, `SELECT count(*) FROM identities WHERE user_id = $1 AND provider = $2`, u.ID, provider)
			}
			miembro := func() int { return v.count(t, `SELECT count(*) FROM org_members WHERE user_id = $1`, u.ID) }
			sacar()

			// Un enlace (GET) o buscar por dominio enseñan la pantalla: nada se liga ni se suma.
			form := v.pantalla(t, v.entrar, beto)
			v.pantalla(t, "/sso/"+ssoRef+"/vincular", beto)
			w := v.do(t, http.MethodPost, "/sso/entrar", url.Values{"correo": {"beto@empresa.test"}}, beto)
			expect(t, w, http.StatusOK, "podrá entrar en tu cuenta")
			if cookieOf(w, auth.CeremonyCookie) != nil || ligadas() != 0 || miembro() != 0 {
				t.Fatal("sin pulsar el botón no pasa nada")
			}

			// El botón desde otro sitio no vale, y aceptado con otra cuenta vuelve a preguntar.
			x := httptest.NewRequest(http.MethodPost, origin+"/sso/"+ssoRef+"/vincular", strings.NewReader(form.Encode()))
			x.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			x.Header.Set("Origin", "https://otro.example")
			x.AddCookie(beto)
			cross := httptest.NewRecorder()
			v.h.ServeHTTP(cross, x)
			if cross.Code != http.StatusForbidden || cookieOf(cross, auth.CeremonyCookie) != nil {
				t.Fatalf("desde otro origen: %d", cross.Code)
			}
			other := v.do(t, http.MethodPost, "/sso/"+ssoRef+"/vincular", url.Values{"cuenta": {"00000000-0000-0000-0000-000000000001"}}, beto)
			expect(t, other, http.StatusOK, "Vincular y continuar")

			// Con la sesión sin confirmar, ni aceptando.
			sin := v.sesionSinConfirmar(t, "beto")
			loc, cer := hacia(t, v.do(t, http.MethodPost, "/sso/"+ssoRef+"/vincular", form, sin))
			cb := v.volver(t, loc, "beto@empresa.test", sin, cer)
			if !strings.HasPrefix(cb.Header().Get("Location"), "/ajustes/confirmar") || ligadas() != 0 || miembro() != 0 {
				t.Fatalf("sin confirmar: %d %s", cb.Code, cb.Header().Get("Location"))
			}

			// Aceptando con la sesión confirmada: se liga y se suma.
			loc, cer = hacia(t, v.do(t, http.MethodPost, "/sso/"+ssoRef+"/vincular", form, beto))
			cb = v.volver(t, loc, "beto@empresa.test", beto, cer)
			if cb.Code != http.StatusSeeOther || ligadas() != 1 || miembro() != 1 {
				t.Fatalf("vincular: %d %s", cb.Code, cb.Header().Get("Location"))
			}

			// Ya ligada, el enlace renueva como antes; si el proveedor trae otra identidad, no se liga.
			loc, cer = hacia(t, v.do(t, http.MethodGet, v.entrar, nil, beto))
			cb = v.volver(t, loc, "otra@empresa.test", beto, cer)
			if cb.Header().Get("Location") != "/sso/"+ssoRef+"/vincular" || ligadas() != 1 {
				t.Fatalf("otra identidad sin consentimiento: %d %s", cb.Code, cb.Header().Get("Location"))
			}

			// Ligada pero fuera de la organización: volver a sumarse también se pregunta.
			sacar()
			v.pantalla(t, v.entrar, beto)
			if miembro() != 0 {
				t.Fatal("un enlace no suma a nadie")
			}

			// La prueba de la conexión no liga nada, ni siquiera a quien la hace.
			ana := v.cookie
			loc, cer = hacia(t, v.do(t, http.MethodGet, v.entrar+"?prueba=1", nil, ana))
			v.volver(t, loc, "ana@empresa.test", ana, cer)
			if n := v.count(t, `SELECT count(*) FROM identities WHERE user_id = $1 AND provider = $2`, mustUser(t, v.env, "ana").ID, provider); n != 0 {
				t.Fatalf("la prueba ligó %d identidades", n)
			}
		})
	}
}

// Lo que el proveedor manda por su cuenta no vincula ni suma a una cuenta que ya existe.
func TestSAMLIniciadaPorElProveedorNoVinculaNiSuma(t *testing.T) {
	e := newSAMLEnv(t)
	e.arm(t)
	if _, err := e.pl.Exec(context.Background(), `UPDATE sso_connections SET saml_idp_initiated = true`); err != nil {
		t.Fatal(err)
	}
	u := e.addUser(t, "beto", "reader", false)
	beto := e.loginAs(t, "beto")
	o := samltest.Options{ACS: samlACS, SPEntityID: samlSP, NameID: "idp@empresa.test", Email: "idp@empresa.test", Name: "Desde Panel"}

	// Con la sesión de otra persona abierta, su cuenta no se toca.
	e.deliver(t, e.saml.Response(t, o), "", beto)
	if n := e.count(t, `SELECT count(*) FROM identities WHERE user_id = $1`, u.ID); n != 0 {
		t.Fatalf("se vinculó a la sesión abierta: %d", n)
	}
	// Una identidad ya ligada a una cuenta que dejó de ser miembro no la vuelve a sumar.
	if _, err := e.pl.Exec(context.Background(), `DELETE FROM org_members WHERE user_id IN (SELECT user_id FROM identities WHERE subject = 'idp@empresa.test')`); err != nil {
		t.Fatal(err)
	}
	w := e.deliver(t, e.saml.Response(t, o), "")
	if cookieOf(w, auth.CookieName) != nil || e.count(t, `SELECT count(*) FROM org_members m JOIN identities i USING (user_id) WHERE i.subject = 'idp@empresa.test'`) != 0 {
		t.Fatalf("iniciada por el proveedor sumó una cuenta: %d %s", w.Code, w.Header().Get("Location"))
	}
}
